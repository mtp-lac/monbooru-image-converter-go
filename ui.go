package main

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	monplug "github.com/monbooru/registry/sdk/go"
)

// panel renders the Convert box for one image. monbooru waits 2 s for it.
func (p *plugin) panel(r *http.Request) (*monplug.Panel, error) {
	gallery := r.PathValue("gallery")
	id, err := strconv.ParseInt(r.PathValue("image_id"), 10, 64)
	if err != nil {
		return nil, err
	}
	info, err := p.converter().ImageInfo(r.Context(), gallery, id)
	if err != nil {
		notText := truncateRunes("Could not read this image: "+err.Error(), 200)
		return monplug.Blocks(monplug.Notice(monplug.Warn, notText)), nil
	}
	cfg := p.config()
	blocks := []monplug.Block{
		monplug.Text(fmt.Sprintf("Convert image #%d to another format. Tags, sources, collections, relations and annotations stay in Monbooru.", id)),
		monplug.Pair("Current", formatLabelFromFileType(info.FileType)+" · "+dimsLabel(info.Width, info.Height)+" · "+humanBytes(info.FileSize)),
		monplug.Pair("Stored prompts", sourceTypeLabel(info.SourceType)),
		monplug.Pair("Encoders", toolsSummary(p.tools(), cfg.JXLEncoder, cfg.JpegEncoder)),
		monplug.Notice(monplug.Info, "PNG and WebP keep SD + ComfyUI prompts; JPEG keeps SD only; JPEG XL and AVIF keep neither in Monbooru."),
	}
	qualityHint := ""
	if cfg.LosslessJPEG {
		blocks = append(blocks, monplug.Notice(monplug.Info, "JPEG → JPEG XL is lossless by default when no resize is requested; the original JPEG (and its metadata) is preserved and restored when converting back to JPEG."))
		qualityHint = "Ignored for lossless JPEG ↔ JXL without resizing."
	}
	blocks = append(blocks, monplug.Form("Convert", "/convert",
		monplug.Field{Key: "format", Type: "choice", Label: "Format", Choices: []string{"webp", "jpeg", "png", "jxl", "avif"}, Value: string(cfg.DefaultFormat)},
		monplug.Field{Key: "quality", Type: "int", Label: "Quality (1-100)", Hint: qualityHint, Value: cfg.Quality},
		monplug.Field{Key: "width", Type: "int", Label: "Width (0 = keep)"},
		monplug.Field{Key: "height", Type: "int", Label: "Height (0 = keep)"},
		monplug.Field{Key: "ratio", Type: "bool", Label: "Lock aspect ratio", Value: true},
		monplug.Field{Key: "allow_recipe_loss", Type: "bool", Label: "Allow recipe loss", Hint: "Needed when the target format drops stored SD/ComfyUI prompts."},
	))
	return &monplug.Panel{Blocks: blocks}, nil
}

// status reports whether the external JPEG XL and AVIF tools are available,
// and warns when an explicitly selected jpegli JPEG encoder is missing.
func (p *plugin) status() (string, string) {
	tc := p.tools()
	cfg := p.config()
	jxl := tc.HasJXLFor(cfg.JXLEncoder)
	avif := tc.HasAVIF()
	jpegMissing := cfg.JpegEncoder == JpegEncoderJPEGLI && !tc.HasJPEGLI()

	level := monplug.OK
	msg := "encoders ready"
	switch {
	case jxl && avif:
	case jxl:
		level, msg = monplug.Warn, "AVIF tools missing"
	case avif:
		level, msg = monplug.Warn, jxlMissingStatus(tc, cfg.JXLEncoder)
	default:
		level, msg = monplug.Warn, "JXL/AVIF tools missing"
	}
	if jpegMissing {
		if level == monplug.OK {
			msg = "JPEG encoder missing (jpegli)"
		} else {
			msg += "; JPEG encoder missing (jpegli)"
		}
		level = monplug.Warn
	}
	return level, msg
}

func jxlMissingStatus(tc Toolchain, enc JXLEncoder) string {
	if path, _ := tc.JXLEncoderPath(enc); path != "" {
		if tc.DJXL == "" {
			return "JXL decoder (djxl) missing"
		}
		return "JXL inspector (jxlinfo) missing"
	}
	if enc == JXLEncoderAuto {
		return "JXL tools missing"
	}
	return "JXL encoder missing (" + enc.Label() + ")"
}

// formatLabelFromFileType maps Monbooru's file_type to a display label.
func formatLabelFromFileType(fileType string) string {
	if f, ok := FormatFromFileType(fileType); ok {
		if spec, ok := LookupFormat(f); ok && spec.Label != "" {
			return spec.Label
		}
	}
	return strings.ToUpper(fileType)
}

func dimsLabel(w, h int) string {
	if w <= 0 || h <= 0 {
		return "?"
	}
	return fmt.Sprintf("%d×%d", w, h)
}

func humanBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v := float64(n)
	units := []string{"KB", "MB", "GB"}
	unit := "KB"
	for _, u := range units {
		v /= 1024
		unit = u
		if v < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}

func sourceTypeLabel(sourceType string) string {
	hasA1111, hasComfy := ParseSourceType(sourceType)
	switch {
	case hasA1111 && hasComfy:
		return "A1111 + ComfyUI"
	case hasA1111:
		return "A1111"
	case hasComfy:
		return "ComfyUI"
	default:
		return "none"
	}
}

// toolsSummary is the encoder line of the Convert box. It names the JXL
// encoder and says whether its decoder is there, then AVIF, then the JPEG
// backend: jpegli when selected and available, otherwise Go.
func toolsSummary(tc Toolchain, enc JXLEncoder, jpegEnc JpegEncoder) string {
	path, kind := tc.JXLEncoderPath(enc)
	hasEncoder := path != ""
	jxlReady := hasEncoder && tc.DJXL != "" && tc.JXLInfo != ""
	avifReady := tc.HasAVIF()

	var jxl string
	switch {
	case jxlReady:
		jxl = "JXL (" + kind.Label() + ") ready"
	case hasEncoder && tc.DJXL == "":
		jxl = "JXL (" + kind.Label() + ") encoder ready, djxl missing"
	case hasEncoder:
		jxl = "JXL (" + kind.Label() + ") encoder ready, jxlinfo missing"
	case enc != JXLEncoderAuto:
		jxl = "JXL (" + enc.Label() + ") missing"
	default:
		jxl = "JXL missing"
	}
	avif := "AVIF missing"
	if avifReady {
		avif = "AVIF ready"
	}
	return jxl + ", " + avif + ", " + jpegSummary(tc, jpegEnc)
}

// jpegSummary names the JPEG encoder that conversions will use.
func jpegSummary(tc Toolchain, enc JpegEncoder) string {
	switch enc {
	case JpegEncoderJPEGLI:
		if tc.HasJPEGLI() {
			return "JPEG (jpegli) ready"
		}
		return "JPEG (jpegli) missing"
	case JpegEncoderGo:
		return "JPEG (Go)"
	default:
		if tc.HasJPEGLI() {
			return "JPEG (jpegli) ready"
		}
		return "JPEG (Go)"
	}
}

func truncateRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
