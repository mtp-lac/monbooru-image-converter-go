package main

import (
	"errors"
	"fmt"
	"math"
	"strings"

	monplug "github.com/monbooru/registry/sdk/go"
)

// ConfigFromSettings resolves the plugin settings sent by monbooru into a
// Config, falling back to the plugin defaults when a value is missing or
// outside its allowed range.
func ConfigFromSettings(s monplug.Settings) Config {
	cfg := Config{
		DefaultFormat: FormatWebP,
		Quality:       90,
		SkipSame:      true,
		ToolsDir:      strings.TrimSpace(s.Text("tools_dir")),
		JXLEncoder:    ParseJXLEncoder(s.Text("jxl_encoder")),
	}
	if f, ok := ParseFormat(s.Text("format")); ok {
		cfg.DefaultFormat = f
	}
	if q := s.Int("quality"); q >= 1 && q <= 100 {
		cfg.Quality = q
	}
	if _, ok := s["skip_same"]; ok {
		cfg.SkipSame = s.Bool("skip_same")
	}
	cfg.AllowRecipeLoss = s.Bool("allow_recipe_loss")
	return cfg
}

// ParseForm validates the values of the Convert box form. Missing int fields
// are omitted by monbooru and mean 0 (keep the source dimension).
func ParseForm(form monplug.Settings, cfg Config) (ConvertRequest, error) {
	target := cfg.DefaultFormat
	if f := strings.TrimSpace(form.Text("format")); f != "" {
		parsed, ok := ParseFormat(f)
		if !ok {
			return ConvertRequest{}, errors.New("unknown format")
		}
		target = parsed
	}

	quality := cfg.Quality
	if _, ok := form["quality"]; ok {
		quality = form.Int("quality")
	}
	if quality < 1 || quality > 100 {
		return ConvertRequest{}, errors.New("quality must be 1-100")
	}

	width := form.Int("width")
	if width < 0 || width > 65535 {
		return ConvertRequest{}, errors.New("width must be 0-65535")
	}
	height := form.Int("height")
	if height < 0 || height > 65535 {
		return ConvertRequest{}, errors.New("height must be 0-65535")
	}

	lockRatio := true
	if _, ok := form["ratio"]; ok {
		lockRatio = form.Bool("ratio")
	}

	return ConvertRequest{
		Target:          target,
		Quality:         quality,
		Width:           width,
		Height:          height,
		LockRatio:       lockRatio,
		AllowRecipeLoss: form.Bool("allow_recipe_loss"),
		SkipSame:        cfg.SkipSame,
	}, nil
}

// RecipeLossFor reports which prompt families Monbooru would stop seeing if an
// image with sourceType were converted to target.
func RecipeLossFor(sourceType string, target Format) RecipeLoss {
	hasA1111, hasComfy := false, false
	for _, tok := range strings.Split(sourceType, ",") {
		switch strings.ToLower(strings.TrimSpace(tok)) {
		case "a1111":
			hasA1111 = true
		case "comfyui":
			hasComfy = true
		}
	}
	spec, _ := LookupFormat(target)
	return RecipeLoss{
		A1111:   hasA1111 && !spec.KeepsA1111,
		ComfyUI: hasComfy && !spec.KeepsComfy,
	}
}

// CheckRecipePolicy applies the recipe-loss gate: a conversion that drops
// stored prompts is only allowed when allow is true.
func CheckRecipePolicy(sourceType string, target Format, allow bool) (bool, RecipeLoss) {
	loss := RecipeLossFor(sourceType, target)
	if loss.Any() && !allow {
		return false, loss
	}
	return true, loss
}

// PolicySkipMessage explains why a conversion was turned down for recipe loss.
func PolicySkipMessage(sourceType string, target Format) string {
	loss := RecipeLossFor(sourceType, target)
	if !loss.Any() {
		return "recipe loss needs an override"
	}
	label := string(target)
	if spec, ok := LookupFormat(target); ok && spec.Label != "" {
		label = spec.Label
	}
	msg := fmt.Sprintf("%s would drop %s from Monbooru; allow recipe loss to convert.", label, loss.String())
	return truncateRunes(msg, 200)
}

// TargetSize resolves the requested output size from the source dimensions and
// the requested width/height (0 means keep). With lockRatio the missing
// dimension follows the source aspect ratio. The result is clamped to 1..65535;
// extreme ratios hitting that cap may clamp one side.
func TargetSize(srcW, srcH, width, height int, lockRatio bool) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		if width <= 0 && height <= 0 {
			return clampDim(srcW), clampDim(srcH)
		}
		w, h := width, height
		if w <= 0 {
			w = srcW
		}
		if h <= 0 {
			h = srcH
		}
		return clampDim(w), clampDim(h)
	}

	var w, h int
	if lockRatio {
		switch {
		case width > 0:
			w = width
			h = int(math.Round(float64(width) * float64(srcH) / float64(srcW)))
		case height > 0:
			h = height
			w = int(math.Round(float64(height) * float64(srcW) / float64(srcH)))
		default:
			w, h = srcW, srcH
		}
	} else {
		w, h = srcW, srcH
		if width > 0 {
			w = width
		}
		if height > 0 {
			h = height
		}
	}
	return clampDim(w), clampDim(h)
}

func clampDim(v int) int {
	if v < 1 {
		return 1
	}
	if v > 65535 {
		return 65535
	}
	return v
}

// ShouldRunSync reports whether a conversion is small enough and local enough
// to finish inside the 10 s relay window instead of using a background Task.
func ShouldRunSync(info ImageInfo, req ConvertRequest) bool {
	spec, ok := LookupFormat(req.Target)
	if !ok || spec.External {
		return false
	}
	if info.Width <= 0 || info.Height <= 0 {
		return false
	}
	const limit = int64(2_000_000)
	tw, th := TargetSize(info.Width, info.Height, req.Width, req.Height, req.LockRatio)
	if int64(tw)*int64(th) > limit {
		return false
	}
	return int64(info.Width)*int64(info.Height) <= limit
}
