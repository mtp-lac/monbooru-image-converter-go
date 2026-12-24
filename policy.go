package main

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"

	monplug "github.com/monbooru/registry/sdk/go"
)

const (
	defaultMaxMegapixels = 100    // Config.MaxMegapixels unless the setting says otherwise
	maxMegapixelsSetting = 100000 // the largest max_megapixels value that is honoured (manifest max)
)

// defaultConfig is the plugin's configuration before monbooru sends settings.
func defaultConfig() Config {
	return Config{
		DefaultFormat: FormatWebP,
		Quality:       90,
		SkipSame:      true,
		LosslessJPEG:  true,
		JXLEncoder:    JXLEncoderAuto,
		JpegEncoder:   JpegEncoderAuto,
		MaxMegapixels: defaultMaxMegapixels,
	}
}

// ConfigFromSettings resolves the plugin settings sent by monbooru into a
// Config, falling back to the plugin defaults when a value is missing or
// outside its allowed range.
func ConfigFromSettings(s monplug.Settings) Config {
	cfg := defaultConfig()
	cfg.ToolsDir = strings.TrimSpace(s.Text("tools_dir"))
	cfg.CJXLArgs = strings.TrimSpace(s.Text("cjxl_extra_args"))
	cfg.JixelArgs = strings.TrimSpace(s.Text("jixel_extra_args"))
	cfg.AVIFEncArgs = strings.TrimSpace(s.Text("avifenc_extra_args"))
	cfg.JPEGLIArgs = strings.TrimSpace(s.Text("cjpegli_extra_args"))
	cfg.JXLEncoder = ParseJXLEncoder(s.Text("jxl_encoder"))
	cfg.JpegEncoder = ParseJpegEncoder(s.Text("jpeg_encoder"))
	if f, ok := ParseFormat(s.Text("format")); ok {
		cfg.DefaultFormat = f
	}
	if q := s.Int("quality"); q >= 1 && q <= 100 {
		cfg.Quality = q
	}
	if v, ok := s["skip_same"].(bool); ok {
		cfg.SkipSame = v
	}
	if v, ok := s["lossless_jpeg"].(bool); ok {
		cfg.LosslessJPEG = v
	}
	// 0 turns the pixel limit off. A value that is missing (monbooru sends
	// null for an int nobody set), not a whole number or out of range keeps
	// the default instead of turning the limit off by accident.
	if n, ok := settingInt(s, "max_megapixels"); ok && n >= 0 && n <= maxMegapixelsSetting {
		cfg.MaxMegapixels = n
	}
	cfg.AllowRecipeLoss = s.Bool("allow_recipe_loss")
	return cfg
}

// ParseExtraArgs splits an extra-arguments setting into command-line arguments.
// Whitespace separates arguments. Single quotes preserve text literally, and
// double quotes preserve text while allowing \" and \\ escapes. A backslash
// outside quotes is kept unless it escapes whitespace, a quote, or another
// backslash, so Windows paths do not need doubling.
func ParseExtraArgs(raw string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	quote := rune(0)
	flush := func() {
		if inToken {
			args = append(args, cur.String())
			cur.Reset()
			inToken = false
		}
	}

	runes := []rune(raw)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if quote == '\'' {
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
				inToken = true
			}
			continue
		}
		if quote == '"' {
			switch r {
			case '"':
				quote = 0
			case '\\':
				if i+1 < len(runes) && (runes[i+1] == '"' || runes[i+1] == '\\') {
					cur.WriteRune(runes[i+1])
					i++
					inToken = true
				} else {
					cur.WriteRune(r)
					inToken = true
				}
			default:
				cur.WriteRune(r)
				inToken = true
			}
			continue
		}

		switch {
		case r == '\'' || r == '"':
			quote = r
			inToken = true
		case unicode.IsSpace(r):
			flush()
		case r == '\\':
			if i+1 < len(runes) {
				next := runes[i+1]
				if unicode.IsSpace(next) || next == '\'' || next == '"' || next == '\\' {
					cur.WriteRune(next)
					i++
					inToken = true
					continue
				}
			}
			cur.WriteRune(r)
			inToken = true
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	flush()
	return args, nil
}

// settingInt reads a whole-number setting; ok is false when the value is
// absent or not a number.
func settingInt(s monplug.Settings, key string) (int, bool) {
	v, ok := s[key].(float64)
	if !ok || v != math.Trunc(v) || v < math.MinInt32 || v > math.MaxInt32 {
		return 0, false
	}
	return int(v), true
}

// ParseForm validates the values of the Convert popup form. Missing int fields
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
	if v, ok := form["ratio"].(bool); ok {
		lockRatio = v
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

// ParseSourceType reports which stored prompt families an image's source_type
// lists, e.g. "a1111,comfyui" or "none".
func ParseSourceType(sourceType string) (hasA1111, hasComfy bool) {
	for _, tok := range strings.Split(sourceType, ",") {
		switch strings.ToLower(strings.TrimSpace(tok)) {
		case "a1111":
			hasA1111 = true
		case "comfyui":
			hasComfy = true
		}
	}
	return hasA1111, hasComfy
}

// RecipeLossFor reports which prompt families Monbooru would stop seeing if an
// image with sourceType were converted to target.
func RecipeLossFor(sourceType string, target Format) RecipeLoss {
	hasA1111, hasComfy := ParseSourceType(sourceType)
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

// CheckPixelLimit reports the number of pixels of a w×h image and whether it
// stays within maxMP megapixels. A limit of 0 or less turns the check off, and
// unknown dimensions (0 or less) pass with 0 pixels: the real size is checked
// again once the image is decoded.
func CheckPixelLimit(w, h, maxMP int) (pixels int64, ok bool) {
	if w <= 0 || h <= 0 {
		return 0, true
	}
	if int64(w) > math.MaxInt64/int64(h) {
		return math.MaxInt64, maxMP <= 0
	}
	pixels = int64(w) * int64(h)
	if maxMP <= 0 {
		return pixels, true
	}
	return pixels, pixels <= int64(maxMP)*1_000_000
}

// PixelLimitMessage says that what ("source" or "output") is over the limit.
func PixelLimitMessage(what string, w, h, maxMP int) string {
	return fmt.Sprintf("%s is %.1f MP, above the %d MP limit", what, float64(w)*float64(h)/1e6, maxMP)
}

// PlanConversion decides what a conversion would do before anything is
// downloaded. It returns the reason the image is skipped, or an error when the
// request cannot be carried out at all; "" and nil mean it may go on. The
// checks run in the order the user can act on them: recipe loss, an image
// already in the target format, a source type the plugin cannot read, then the
// pixel limit on the source and on the requested output.
func PlanConversion(info ImageInfo, req ConvertRequest, maxMegapixels int) (skipReason string, err error) {
	spec, ok := LookupFormat(req.Target)
	if !ok {
		return "", fmt.Errorf("unsupported target format %q", req.Target)
	}
	if allowed, _ := CheckRecipePolicy(info.SourceType, req.Target, req.AllowRecipeLoss); !allowed {
		return PolicySkipMessage(info.SourceType, req.Target), nil
	}
	if req.SkipSame && req.Width == 0 && req.Height == 0 {
		if src, ok := FormatFromFileType(info.FileType); ok && src == req.Target {
			return "Already " + spec.Label + ".", nil
		}
	}
	if ft := strings.TrimSpace(info.FileType); ft != "" {
		if _, ok := FormatFromFileType(ft); !ok {
			return "", errors.New("unsupported image format")
		}
	}
	if _, ok := CheckPixelLimit(info.Width, info.Height, maxMegapixels); !ok {
		return PixelLimitMessage("source", info.Width, info.Height, maxMegapixels), nil
	}
	tw, th := TargetSize(info.Width, info.Height, req.Width, req.Height, req.LockRatio)
	if _, ok := CheckPixelLimit(tw, th, maxMegapixels); !ok {
		return PixelLimitMessage("output", tw, th, maxMegapixels), nil
	}
	return "", nil
}

// ShouldRunSync reports whether a conversion is small enough and local enough
// to finish inside the 10 s relay window instead of using a background Task.
// Both source and target must be in-process formats: decoding a JXL/AVIF
// source runs an external tool and belongs in a task.
func ShouldRunSync(info ImageInfo, req ConvertRequest) bool {
	spec, ok := LookupFormat(req.Target)
	if !ok || spec.External {
		return false
	}
	src, ok := FormatFromFileType(info.FileType)
	if !ok {
		return false
	}
	if srcSpec, ok := LookupFormat(src); !ok || srcSpec.External {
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
