package main

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	monplug "github.com/monbooru/registry/sdk/go"
)

//go:embed convert.html
var convertHTML string

var convertPageTemplate = template.Must(template.New("convert").Parse(convertHTML))

type formatOption struct {
	Value, Label string
}

// convertPageView is what the Convert popup shows. The form values are kept as
// strings so a refused conversion can show exactly what was typed.
type convertPageView struct {
	ID              int64
	Back            string
	Current         string
	Prompts         string
	Encoders        string
	Format          string
	Formats         []formatOption
	Quality         string
	Width           string
	Height          string
	LockRatio       bool
	AllowRecipeLoss bool
	QualityHint     string
	LosslessJPEG    bool
	Warning         string
	Error           string
	HasInfo         bool
	SrcWidth        int
	SrcHeight       int
}

func formatOptions() []formatOption {
	out := make([]formatOption, 0, 5)
	for _, f := range []Format{FormatWebP, FormatJPEG, FormatPNG, FormatJXL, FormatAVIF} {
		out = append(out, formatOption{Value: string(f), Label: formatName(f)})
	}
	return out
}

func newConvertPageView(id int64, back string, cfg Config) convertPageView {
	v := convertPageView{
		ID:              id,
		Back:            back,
		Formats:         formatOptions(),
		Format:          string(cfg.DefaultFormat),
		Quality:         strconv.Itoa(cfg.Quality),
		Width:           "0",
		Height:          "0",
		LockRatio:       true,
		AllowRecipeLoss: false,
		LosslessJPEG:    cfg.LosslessJPEG,
	}
	if cfg.LosslessJPEG {
		v.QualityHint = "Ignored for lossless JPEG ↔ JXL without resizing."
	}
	return v
}

// convertPage serves the Convert popup and handles its form. The page is
// mounted under /plugins/image-converter-go/, so a form with no action posts
// back here with its ?back= intact.
func (p *plugin) convertPage(w http.ResponseWriter, r *http.Request) {
	gallery := r.PathValue("gallery")
	id, err := strconv.ParseInt(r.PathValue("image_id"), 10, 64)
	if err != nil {
		http.Error(w, "bad image id", http.StatusBadRequest)
		return
	}
	back := safeBack(r, r.FormValue("back"))
	cfg := p.config()
	view := newConvertPageView(id, back, cfg)

	info, err := p.converter().ImageInfo(r.Context(), gallery, id)
	if err != nil {
		view.Error = "Could not read this image: " + err.Error()
		renderConvertPage(w, view)
		return
	}
	view.HasInfo = true
	view.Current = formatLabelFromFileType(info.FileType) + " · " + dimsLabel(info.Width, info.Height) + " · " + humanBytes(info.FileSize)
	view.Prompts = sourceTypeLabel(info.SourceType)
	view.Encoders = toolsSummary(p.tools(), cfg.JXLEncoder, cfg.JpegEncoder)
	view.SrcWidth, view.SrcHeight = info.Width, info.Height

	if r.Method != http.MethodPost {
		renderConvertPage(w, view)
		return
	}
	if err := r.ParseForm(); err != nil {
		view.Error = "Bad form data: " + err.Error()
		renderConvertPage(w, view)
		return
	}
	form, err := formFromPost(r)
	if err != nil {
		view.Error = err.Error()
		renderConvertPage(w, view)
		return
	}
	applyFormToView(&view, form)
	reply, err := p.convertImage(r.Context(), gallery, id, info, form, true)
	if err != nil {
		view.Error = err.Error()
		renderConvertPage(w, view)
		return
	}
	if reply.Warn {
		view.Warning = reply.Message
		renderConvertPage(w, view)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func renderConvertPage(w http.ResponseWriter, v convertPageView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := convertPageTemplate.Execute(w, v); err != nil {
		log.Printf("convert page: %v", err)
	}
}

// formFromPost turns the popup's form into the same typed settings a panel
// form would have sent, so ParseForm stays the single validator.
func formFromPost(r *http.Request) (monplug.Settings, error) {
	form := monplug.Settings{
		"format":            r.PostFormValue("format"),
		"ratio":             r.PostFormValue("ratio") != "",
		"allow_recipe_loss": r.PostFormValue("allow_recipe_loss") != "",
	}
	for _, key := range []string{"quality", "width", "height"} {
		raw := strings.TrimSpace(r.PostFormValue(key))
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("%s must be a whole number", key)
		}
		form[key] = float64(n)
	}
	return form, nil
}

// applyFormToView shows the submitted values again when a conversion is
// refused, instead of resetting the form to the defaults.
func applyFormToView(v *convertPageView, form monplug.Settings) {
	if f, ok := ParseFormat(form.Text("format")); ok {
		v.Format = string(f)
	}
	if _, ok := form["quality"]; ok {
		v.Quality = strconv.Itoa(form.Int("quality"))
	}
	if _, ok := form["width"]; ok {
		v.Width = strconv.Itoa(form.Int("width"))
	}
	if _, ok := form["height"]; ok {
		v.Height = strconv.Itoa(form.Int("height"))
	}
	v.LockRatio = form.Bool("ratio")
	v.AllowRecipeLoss = form.Bool("allow_recipe_loss")
}

// convertImage runs the one-image conversion shared by the popup form and the
// old relay form: preflight, then a synchronous conversion or a background task.
func (p *plugin) convertImage(ctx context.Context, gallery string, id int64, info ImageInfo, form monplug.Settings, extraPNGWarningInUI bool) (monplug.Reply, error) {
	cfg := p.config()
	req, err := ParseForm(form, cfg)
	if err != nil {
		return monplug.Reply{Warn: true, Message: truncateRunes(err.Error(), 200)}, nil
	}
	req.Gallery = gallery
	req.ImageID = id
	req.Info = &info
	req.ExtraPNGWarningInUI = extraPNGWarningInUI

	if reply, stop := preflightReply(info, req, cfg.MaxMegapixels); stop {
		return reply, nil
	}
	if ShouldRunSync(info, req) {
		res, err := p.converter().Convert(ctx, req)
		if err != nil {
			return monplug.Reply{}, err
		}
		return replyForResult(res), nil
	}

	label := formatName(req.Target)
	task, err := p.Task(ctx, truncateRunes("convert to "+label, 40), 1)
	if err != nil {
		return monplug.Reply{}, err
	}
	p.Go(func(ctx context.Context) { p.runTask(ctx, task, gallery, []ConvertRequest{req}) })
	return monplug.Reply{Message: truncateRunes("Converting to "+label+"...", 200)}, nil
}

// safeBack follows back only when it stays on monbooru's own host; back comes
// through the browser, so anything else returns to monbooru's front page.
func safeBack(r *http.Request, raw string) string {
	host := r.Header.Get("X-Forwarded-Host")
	if host == "" {
		host = r.Host
	}
	if u, err := url.Parse(raw); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host == host {
		return raw
	}
	proto := r.Header.Get("X-Forwarded-Proto")
	if proto == "" {
		proto = "http"
	}
	return proto + "://" + host + "/"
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

// toolsSummary is the encoder line of the Convert popup. It names the JXL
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
