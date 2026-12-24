package main

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	monplug "github.com/monbooru/registry/sdk/go"
)

func TestDefaultConfig(t *testing.T) {
	want := Config{
		DefaultFormat: FormatWebP,
		Quality:       90,
		SkipSame:      true,
		LosslessJPEG:  true,
		JXLEncoder:    JXLEncoderAuto,
		JpegEncoder:   JpegEncoderAuto,
		MaxMegapixels: 100,
	}
	if cfg := defaultConfig(); cfg != want {
		t.Fatalf("defaultConfig() = %+v, want %+v", cfg, want)
	}
}

func TestConfigFromSettingsDefaults(t *testing.T) {
	cfg := ConfigFromSettings(monplug.Settings{})
	if cfg.DefaultFormat != FormatWebP {
		t.Errorf("DefaultFormat = %q, want %q", cfg.DefaultFormat, FormatWebP)
	}
	if cfg.Quality != 90 {
		t.Errorf("Quality = %d, want 90", cfg.Quality)
	}
	if !cfg.SkipSame {
		t.Error("SkipSame = false, want true when key is absent")
	}
	if !cfg.LosslessJPEG {
		t.Error("LosslessJPEG = false, want true when key is absent")
	}
	if cfg.AllowRecipeLoss {
		t.Error("AllowRecipeLoss = true, want false")
	}
	if cfg.ToolsDir != "" {
		t.Errorf("ToolsDir = %q, want empty", cfg.ToolsDir)
	}
	if cfg.CJXLArgs != "" {
		t.Errorf("CJXLArgs = %q, want empty", cfg.CJXLArgs)
	}
	if cfg.JixelArgs != "" {
		t.Errorf("JixelArgs = %q, want empty", cfg.JixelArgs)
	}
	if cfg.AVIFEncArgs != "" {
		t.Errorf("AVIFEncArgs = %q, want empty", cfg.AVIFEncArgs)
	}
	if cfg.JPEGLIArgs != "" {
		t.Errorf("JPEGLIArgs = %q, want empty", cfg.JPEGLIArgs)
	}
	if cfg.JXLEncoder != JXLEncoderAuto {
		t.Errorf("JXLEncoder = %q, want auto", cfg.JXLEncoder)
	}
	if cfg.JpegEncoder != JpegEncoderAuto {
		t.Errorf("JpegEncoder = %q, want auto", cfg.JpegEncoder)
	}
	if cfg.MaxMegapixels != 100 {
		t.Errorf("MaxMegapixels = %d, want 100", cfg.MaxMegapixels)
	}
}

func TestConfigFromSettingsValid(t *testing.T) {
	cfg := ConfigFromSettings(monplug.Settings{
		"format":             "jpeg",
		"quality":            float64(80),
		"skip_same":          false,
		"lossless_jpeg":      false,
		"allow_recipe_loss":  true,
		"tools_dir":          "  C:/tools  ",
		"cjxl_extra_args":    "  --effort 9  ",
		"jixel_extra_args":   "  --effort 7  ",
		"avifenc_extra_args": "  --speed 10  ",
		"cjpegli_extra_args": "  --chroma_subsampling 4:4:4  ",
		"jxl_encoder":        "jixel",
		"jpeg_encoder":       "jpegli",
		"max_megapixels":     float64(250),
	})
	if cfg.DefaultFormat != FormatJPEG {
		t.Errorf("DefaultFormat = %q, want %q", cfg.DefaultFormat, FormatJPEG)
	}
	if cfg.Quality != 80 {
		t.Errorf("Quality = %d, want 80", cfg.Quality)
	}
	if cfg.SkipSame {
		t.Error("SkipSame = true, want false")
	}
	if cfg.LosslessJPEG {
		t.Error("LosslessJPEG = true, want false")
	}
	if !cfg.AllowRecipeLoss {
		t.Error("AllowRecipeLoss = false, want true")
	}
	if cfg.ToolsDir != "C:/tools" {
		t.Errorf("ToolsDir = %q, want trimmed value", cfg.ToolsDir)
	}
	if cfg.CJXLArgs != "--effort 9" {
		t.Errorf("CJXLArgs = %q, want trimmed value", cfg.CJXLArgs)
	}
	if cfg.JixelArgs != "--effort 7" {
		t.Errorf("JixelArgs = %q, want trimmed value", cfg.JixelArgs)
	}
	if cfg.AVIFEncArgs != "--speed 10" {
		t.Errorf("AVIFEncArgs = %q, want trimmed value", cfg.AVIFEncArgs)
	}
	if cfg.JPEGLIArgs != "--chroma_subsampling 4:4:4" {
		t.Errorf("JPEGLIArgs = %q, want trimmed value", cfg.JPEGLIArgs)
	}
	if cfg.JXLEncoder != JXLEncoderJixel {
		t.Errorf("JXLEncoder = %q, want jixel", cfg.JXLEncoder)
	}
	if cfg.JpegEncoder != JpegEncoderJPEGLI {
		t.Errorf("JpegEncoder = %q, want jpegli", cfg.JpegEncoder)
	}
	if cfg.MaxMegapixels != 250 {
		t.Errorf("MaxMegapixels = %d, want 250", cfg.MaxMegapixels)
	}
}

func TestParseExtraArgs(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"whitespace only", " \t\n ", nil},
		{"simple flags", "--effort 9 --speed 10", []string{"--effort", "9", "--speed", "10"}},
		{"single quoted value", "--label 'hello world' -x foo=bar", []string{"--label", "hello world", "-x", "foo=bar"}},
		{"double quoted value", `--label "hello world" --option="a=b c"`, []string{"--label", "hello world", "--option=a=b c"}},
		{"quoted empty values", `--empty "" ''`, []string{"--empty", "", ""}},
		{"escaped double quote", `--label "say \"hi\""`, []string{"--label", `say "hi"`}},
		{"escaped whitespace", `--label hello\ world`, []string{"--label", "hello world"}},
		{"windows paths stay intact", `--path C:\tools\libjxl --other "C:\Program Files\libjxl"`, []string{"--path", `C:\tools\libjxl`, "--other", `C:\Program Files\libjxl`}},
		{"escaped backslash", `--path a\\b`, []string{"--path", `a\b`}},
		{"adjacent quoted and unquoted text", `--label pre"mid dle"post`, []string{"--label", "premid dlepost"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseExtraArgs(tc.in)
			if err != nil {
				t.Fatalf("ParseExtraArgs(%q): %v", tc.in, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseExtraArgs(%q) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
	for _, raw := range []string{`--label "oops`, `--label 'oops`} {
		if _, err := ParseExtraArgs(raw); err == nil {
			t.Errorf("ParseExtraArgs(%q) succeeded, want an unterminated quote error", raw)
		}
	}
}

func TestConfigFromSettingsMaxMegapixels(t *testing.T) {
	cases := []struct {
		name string
		s    monplug.Settings
		want int
	}{
		{"absent keeps the default", monplug.Settings{}, 100},
		{"null keeps the default", monplug.Settings{"max_megapixels": nil}, 100},
		{"zero turns the limit off", monplug.Settings{"max_megapixels": float64(0)}, 0},
		{"one megapixel", monplug.Settings{"max_megapixels": float64(1)}, 1},
		{"setting range maximum", monplug.Settings{"max_megapixels": float64(100000)}, 100000},
		{"negative keeps the default", monplug.Settings{"max_megapixels": float64(-1)}, 100},
		{"above the honoured range keeps the default", monplug.Settings{"max_megapixels": float64(100001)}, 100},
		{"fraction keeps the default", monplug.Settings{"max_megapixels": 12.5}, 100},
		{"text keeps the default", monplug.Settings{"max_megapixels": "50"}, 100},
		{"bool keeps the default", monplug.Settings{"max_megapixels": true}, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if cfg := ConfigFromSettings(tc.s); cfg.MaxMegapixels != tc.want {
				t.Fatalf("MaxMegapixels = %d, want %d", cfg.MaxMegapixels, tc.want)
			}
		})
	}
}

func TestConfigFromSettingsInvalidValues(t *testing.T) {
	for _, raw := range []any{"bmp", "", "nope", 42} {
		cfg := ConfigFromSettings(monplug.Settings{"format": raw})
		if cfg.DefaultFormat != FormatWebP {
			t.Errorf("format %v: DefaultFormat = %q, want %q", raw, cfg.DefaultFormat, FormatWebP)
		}
	}
	for _, q := range []float64{0, -1, 101, 1000} {
		cfg := ConfigFromSettings(monplug.Settings{"quality": q})
		if cfg.Quality != 90 {
			t.Errorf("quality %v: Quality = %d, want 90", q, cfg.Quality)
		}
	}
	cfg := ConfigFromSettings(monplug.Settings{"skip_same": false})
	if cfg.SkipSame {
		t.Error("explicit skip_same=false was not honoured")
	}
	// A null value (unset setting) must not flip a default-true boolean.
	cfg = ConfigFromSettings(monplug.Settings{"skip_same": nil})
	if !cfg.SkipSame {
		t.Error("skip_same=null flipped SkipSame to false")
	}
	for _, raw := range []any{"nope", "", 42, nil} {
		if got := ConfigFromSettings(monplug.Settings{"jpeg_encoder": raw}).JpegEncoder; got != JpegEncoderAuto {
			t.Errorf("jpeg_encoder %v: JpegEncoder = %q, want auto", raw, got)
		}
	}
	cfg = ConfigFromSettings(monplug.Settings{"jpeg_encoder": "go"})
	if cfg.JpegEncoder != JpegEncoderGo {
		t.Errorf("jpeg_encoder=go: JpegEncoder = %q, want go", cfg.JpegEncoder)
	}
}

func TestJpegEncoderParse(t *testing.T) {
	cases := []struct {
		in   string
		want JpegEncoder
	}{
		{"", JpegEncoderAuto},
		{"auto", JpegEncoderAuto},
		{"AUTO", JpegEncoderAuto},
		{"jpegli", JpegEncoderJPEGLI},
		{"JPEGLI", JpegEncoderJPEGLI},
		{"jpegli-redux", JpegEncoderJPEGLI},
		{" jpegli-redux ", JpegEncoderJPEGLI},
		{"go", JpegEncoderGo},
		{"GO", JpegEncoderGo},
		{"builtin", JpegEncoderGo},
		{"built-in", JpegEncoderAuto},
		{"nope", JpegEncoderAuto},
		{"libjxl", JpegEncoderAuto},
	}
	for _, tc := range cases {
		if got := ParseJpegEncoder(tc.in); got != tc.want {
			t.Errorf("ParseJpegEncoder(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestJpegEncoderLabel(t *testing.T) {
	cases := []struct {
		enc  JpegEncoder
		want string
	}{
		{JpegEncoderAuto, "auto"},
		{JpegEncoderJPEGLI, "jpegli"},
		{JpegEncoderGo, "Go"},
	}
	for _, tc := range cases {
		if got := tc.enc.Label(); got != tc.want {
			t.Errorf("%q.Label() = %q, want %q", tc.enc, got, tc.want)
		}
	}
}

func TestConfigFromSettingsLosslessJPEG(t *testing.T) {
	cases := []struct {
		name string
		s    monplug.Settings
		want bool
	}{
		{"absent keeps the default", monplug.Settings{}, true},
		{"null keeps the default", monplug.Settings{"lossless_jpeg": nil}, true},
		{"explicit true", monplug.Settings{"lossless_jpeg": true}, true},
		{"explicit false", monplug.Settings{"lossless_jpeg": false}, false},
		{"text keeps the default", monplug.Settings{"lossless_jpeg": "false"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if cfg := ConfigFromSettings(tc.s); cfg.LosslessJPEG != tc.want {
				t.Fatalf("LosslessJPEG = %v, want %v", cfg.LosslessJPEG, tc.want)
			}
		})
	}
}

func TestParseFormDefaults(t *testing.T) {
	cfg := Config{DefaultFormat: FormatWebP, Quality: 90, SkipSame: true}
	req, err := ParseForm(monplug.Settings{}, cfg)
	if err != nil {
		t.Fatalf("ParseForm: %v", err)
	}
	if req.Target != FormatWebP {
		t.Errorf("Target = %q, want webp", req.Target)
	}
	if req.Quality != 90 {
		t.Errorf("Quality = %d, want 90", req.Quality)
	}
	if req.Width != 0 || req.Height != 0 {
		t.Errorf("Width/Height = %d/%d, want 0/0", req.Width, req.Height)
	}
	if !req.LockRatio {
		t.Error("LockRatio = false, want true by default")
	}
	if req.AllowRecipeLoss {
		t.Error("AllowRecipeLoss = true, want false")
	}
	if !req.SkipSame {
		t.Error("SkipSame = false, want cfg.SkipSame")
	}
	// A null ratio (unset field) must keep the default true.
	req, err = ParseForm(monplug.Settings{"ratio": nil}, cfg)
	if err != nil {
		t.Fatalf("ParseForm(ratio=null): %v", err)
	}
	if !req.LockRatio {
		t.Error("ratio=null flipped LockRatio to false")
	}
}

func TestParseFormValid(t *testing.T) {
	cfg := Config{DefaultFormat: FormatPNG, Quality: 90, SkipSame: false}
	req, err := ParseForm(monplug.Settings{
		"format":            "jxl",
		"quality":           float64(77),
		"width":             float64(640),
		"height":            float64(480),
		"ratio":             false,
		"allow_recipe_loss": true,
	}, cfg)
	if err != nil {
		t.Fatalf("ParseForm: %v", err)
	}
	if req.Target != FormatJXL {
		t.Errorf("Target = %q, want jxl", req.Target)
	}
	if req.Quality != 77 {
		t.Errorf("Quality = %d, want 77", req.Quality)
	}
	if req.Width != 640 || req.Height != 480 {
		t.Errorf("Width/Height = %d/%d, want 640/480", req.Width, req.Height)
	}
	if req.LockRatio {
		t.Error("LockRatio = true, want false")
	}
	if !req.AllowRecipeLoss {
		t.Error("AllowRecipeLoss = false, want true")
	}
	if req.SkipSame {
		t.Error("SkipSame = true, want cfg.SkipSame=false")
	}
}

func TestParseFormEmptyFormatUsesDefault(t *testing.T) {
	cfg := Config{DefaultFormat: FormatAVIF, Quality: 95, SkipSame: true}
	req, err := ParseForm(monplug.Settings{"format": ""}, cfg)
	if err != nil {
		t.Fatalf("ParseForm: %v", err)
	}
	if req.Target != FormatAVIF {
		t.Errorf("Target = %q, want avif", req.Target)
	}
	if req.Quality != 95 {
		t.Errorf("Quality = %d, want 95", req.Quality)
	}
}

func TestParseFormValidation(t *testing.T) {
	cfg := Config{DefaultFormat: FormatWebP, Quality: 90, SkipSame: true}
	cases := []struct {
		name string
		form monplug.Settings
		want string
	}{
		{"unknown format", monplug.Settings{"format": "bmp"}, "unknown format"},
		{"quality zero present", monplug.Settings{"quality": float64(0)}, "quality must be 1-100"},
		{"quality too high", monplug.Settings{"quality": float64(101)}, "quality must be 1-100"},
		{"width negative", monplug.Settings{"width": float64(-1)}, "width must be 0-65535"},
		{"width too big", monplug.Settings{"width": float64(65536)}, "width must be 0-65535"},
		{"height negative", monplug.Settings{"height": float64(-1)}, "height must be 0-65535"},
		{"height too big", monplug.Settings{"height": float64(65536)}, "height must be 0-65535"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseForm(tc.form, cfg)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}

	req, err := ParseForm(monplug.Settings{"quality": float64(100), "width": float64(65535), "height": float64(65535)}, cfg)
	if err != nil {
		t.Fatalf("boundary values rejected: %v", err)
	}
	if req.Quality != 100 || req.Width != 65535 || req.Height != 65535 {
		t.Errorf("boundary values = %+v", req)
	}
}

func TestRecipeLossFor(t *testing.T) {
	cases := []struct {
		source string
		target Format
		want   RecipeLoss
	}{
		{"a1111", FormatPNG, RecipeLoss{}},
		{"a1111", FormatJPEG, RecipeLoss{}},
		{"a1111", FormatWebP, RecipeLoss{}},
		{"a1111", FormatJXL, RecipeLoss{A1111: true}},
		{"a1111", FormatAVIF, RecipeLoss{A1111: true}},

		{"comfyui", FormatPNG, RecipeLoss{}},
		{"comfyui", FormatJPEG, RecipeLoss{ComfyUI: true}},
		{"comfyui", FormatWebP, RecipeLoss{}},
		{"comfyui", FormatJXL, RecipeLoss{ComfyUI: true}},
		{"comfyui", FormatAVIF, RecipeLoss{ComfyUI: true}},

		{"a1111,comfyui", FormatPNG, RecipeLoss{}},
		{"a1111,comfyui", FormatJPEG, RecipeLoss{ComfyUI: true}},
		{"a1111,comfyui", FormatWebP, RecipeLoss{}},
		{"a1111,comfyui", FormatJXL, RecipeLoss{A1111: true, ComfyUI: true}},
		{"a1111,comfyui", FormatAVIF, RecipeLoss{A1111: true, ComfyUI: true}},

		{"a1111, comfyui", FormatAVIF, RecipeLoss{A1111: true, ComfyUI: true}},
		{"none", FormatJXL, RecipeLoss{}},
		{"none", FormatAVIF, RecipeLoss{}},
		{"", FormatAVIF, RecipeLoss{}},
	}
	for _, tc := range cases {
		got := RecipeLossFor(tc.source, tc.target)
		if got != tc.want {
			t.Errorf("RecipeLossFor(%q, %q) = %+v, want %+v", tc.source, tc.target, got, tc.want)
		}
	}
}

func TestCheckRecipePolicy(t *testing.T) {
	ok, loss := CheckRecipePolicy("a1111,comfyui", FormatJXL, false)
	if ok {
		t.Error("CheckRecipePolicy allowed lossy conversion without override")
	}
	if !loss.A1111 || !loss.ComfyUI {
		t.Errorf("loss = %+v, want both families", loss)
	}

	ok, _ = CheckRecipePolicy("a1111,comfyui", FormatJXL, true)
	if !ok {
		t.Error("CheckRecipePolicy rejected lossy conversion with override")
	}

	ok, loss = CheckRecipePolicy("a1111,comfyui", FormatPNG, false)
	if !ok || loss.Any() {
		t.Errorf("PNG should keep all prompts: ok=%v loss=%+v", ok, loss)
	}

	ok, loss = CheckRecipePolicy("a1111", FormatJPEG, false)
	if !ok || loss.Any() {
		t.Errorf("JPEG keeps A1111: ok=%v loss=%+v", ok, loss)
	}

	ok, loss = CheckRecipePolicy("comfyui", FormatJPEG, false)
	if ok || !loss.ComfyUI || loss.A1111 {
		t.Errorf("JPEG should drop ComfyUI only: ok=%v loss=%+v", ok, loss)
	}
}

func TestPolicySkipMessage(t *testing.T) {
	cases := []struct {
		source string
		target Format
	}{
		{"a1111", FormatJXL},
		{"comfyui", FormatAVIF},
		{"a1111,comfyui", FormatJXL},
		{"a1111,comfyui", FormatAVIF},
		{"comfyui", FormatJPEG},
		{"none", FormatJXL},
	}
	for _, tc := range cases {
		msg := PolicySkipMessage(tc.source, tc.target)
		if msg == "" {
			t.Errorf("PolicySkipMessage(%q, %q) is empty", tc.source, tc.target)
		}
		if n := utf8.RuneCountInString(msg); n > 200 {
			t.Errorf("PolicySkipMessage(%q, %q) = %d runes, want <= 200", tc.source, tc.target, n)
		}
	}
	if msg := PolicySkipMessage("none", FormatJXL); msg != "recipe loss needs an override" {
		t.Errorf("no-loss message = %q", msg)
	}
}

func TestTargetSize(t *testing.T) {
	cases := []struct {
		name          string
		srcW, srcH    int
		width, height int
		lock          bool
		wantW, wantH  int
	}{
		{"both zero keeps source", 1024, 512, 0, 0, true, 1024, 512},
		{"both zero unlocked keeps source", 1024, 512, 0, 0, false, 1024, 512},
		{"width only locked", 1000, 500, 400, 0, true, 400, 200},
		{"width only unlocked", 1000, 500, 400, 0, false, 400, 500},
		{"height only locked", 1000, 500, 0, 250, true, 500, 250},
		{"height only unlocked", 1000, 500, 0, 250, false, 1000, 250},
		{"both locked uses width", 1000, 500, 800, 999, true, 800, 400},
		{"both unlocked", 1000, 500, 800, 300, false, 800, 300},
		{"rounds half up", 1000, 333, 500, 0, true, 500, 167},
		{"rounds down", 1000, 334, 500, 0, true, 500, 167},
		{"rounds height up", 333, 1000, 0, 500, true, 167, 500},
		{"clamps min from ratio", 10000, 1, 1, 0, true, 1, 1},
		{"clamps height min from ratio", 1, 10000, 0, 1, true, 1, 1},
		{"clamps width max", 1000, 1000, 70000, 0, false, 65535, 1000},
		{"clamps height max", 1000, 1000, 0, 70000, false, 1000, 65535},
		{"unknown source both zero", 0, 0, 0, 0, true, 1, 1},
		{"unknown source requested", 0, 0, 300, 200, true, 300, 200},
		{"unknown width only", 0, 500, 300, 0, true, 300, 500},
		{"no divide by zero", 0, 100, 0, 0, true, 1, 100},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, h := TargetSize(tc.srcW, tc.srcH, tc.width, tc.height, tc.lock)
			if w != tc.wantW || h != tc.wantH {
				t.Fatalf("TargetSize(%d,%d,%d,%d,%v) = %d×%d, want %d×%d",
					tc.srcW, tc.srcH, tc.width, tc.height, tc.lock, w, h, tc.wantW, tc.wantH)
			}
			if w < 1 || h < 1 || w > 65535 || h > 65535 {
				t.Fatalf("result %d×%d out of 1..65535", w, h)
			}
		})
	}
}

func TestShouldRunSync(t *testing.T) {
	small := ImageInfo{FileType: "png", Width: 1000, Height: 800}
	req := ConvertRequest{Target: FormatWebP}

	cases := []struct {
		name string
		info ImageInfo
		req  ConvertRequest
		want bool
	}{
		{"small in-process", small, req, true},
		{"png in-process", small, ConvertRequest{Target: FormatPNG}, true},
		{"jpeg in-process", small, ConvertRequest{Target: FormatJPEG}, true},
		{"jxl external", small, ConvertRequest{Target: FormatJXL}, false},
		{"avif external", small, ConvertRequest{Target: FormatAVIF}, false},
		{"jxl source background", ImageInfo{FileType: "jxl", Width: 100, Height: 100}, req, false},
		{"avif source background", ImageInfo{FileType: "avif", Width: 100, Height: 100}, req, false},
		{"unknown source type background", ImageInfo{Width: 100, Height: 100}, req, false},
		{"unsupported source type background", ImageInfo{FileType: "gif", Width: 100, Height: 100}, req, false},
		{"unknown format", small, ConvertRequest{Target: Format("bmp")}, false},
		{"large source", ImageInfo{FileType: "png", Width: 2000, Height: 2000}, req, false},
		{"large requested output", small, ConvertRequest{Target: FormatWebP, Width: 2000, Height: 2000, LockRatio: true}, false},
		{"shrink large source still background", ImageInfo{FileType: "png", Width: 4000, Height: 2000}, ConvertRequest{Target: FormatWebP, Width: 1000, Height: 500, LockRatio: true}, false},
		{"unknown width", ImageInfo{FileType: "png", Width: 0, Height: 800}, req, false},
		{"unknown height", ImageInfo{FileType: "png", Width: 800, Height: 0}, req, false},
		{"negative dims", ImageInfo{FileType: "png", Width: -10, Height: -10}, req, false},
		{"exactly two megapixels", ImageInfo{FileType: "png", Width: 2000, Height: 1000}, req, true},
		{"resize down small source", small, ConvertRequest{Target: FormatWebP, Width: 500, Height: 400, LockRatio: true}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldRunSync(tc.info, tc.req); got != tc.want {
				t.Fatalf("ShouldRunSync(%+v, %+v) = %v, want %v", tc.info, tc.req, got, tc.want)
			}
		})
	}
}

func TestTargetSizeOnlyPositive(t *testing.T) {
	// Guard against accidental zero/negative values in all combinations.
	for _, sw := range []int{-5, 0, 1, 100} {
		for _, sh := range []int{-5, 0, 1, 100} {
			for _, w := range []int{-1, 0, 1, 50} {
				for _, h := range []int{-1, 0, 1, 50} {
					for _, lock := range []bool{false, true} {
						ow, oh := TargetSize(sw, sh, w, h, lock)
						if ow < 1 || oh < 1 || ow > 65535 || oh > 65535 {
							t.Fatalf("TargetSize(%d,%d,%d,%d,%v) = %d×%d", sw, sh, w, h, lock, ow, oh)
						}
					}
				}
			}
		}
	}
}

func TestParseFormErrorMessage(t *testing.T) {
	_, err := ParseForm(monplug.Settings{"width": float64(70000)}, Config{DefaultFormat: FormatWebP, Quality: 90, SkipSame: true})
	if err == nil {
		t.Fatal("expected error")
	}
	if want := "width must be 0-65535"; !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want containing %q", err, want)
	}
}

func TestParseSourceType(t *testing.T) {
	cases := []struct {
		in        string
		wantA1111 bool
		wantComfy bool
	}{
		{"", false, false},
		{"none", false, false},
		{"a1111", true, false},
		{"comfyui", false, true},
		{"a1111,comfyui", true, true},
		{"comfyui,a1111", true, true},
		{" a1111 , ComfyUI ", true, true},
		{"A1111,COMFYUI", true, true},
		{"a1111,,", true, false},
		{"comfyui,comfyui", false, true},
		{"a1112,comfy", false, false},
	}
	for _, tc := range cases {
		hasA1111, hasComfy := ParseSourceType(tc.in)
		if hasA1111 != tc.wantA1111 || hasComfy != tc.wantComfy {
			t.Errorf("ParseSourceType(%q) = (%v, %v), want (%v, %v)", tc.in, hasA1111, hasComfy, tc.wantA1111, tc.wantComfy)
		}
	}
}

func TestCheckPixelLimit(t *testing.T) {
	cases := []struct {
		name        string
		w, h, maxMP int
		wantPixels  int64
		wantOK      bool
	}{
		{"no limit", 20000, 20000, 0, 400_000_000, true},
		{"negative limit is no limit", 20000, 20000, -5, 400_000_000, true},
		{"unknown width", 0, 800, 100, 0, true},
		{"unknown height", 800, 0, 100, 0, true},
		{"negative dimensions", -5, -5, 1, 0, true},
		{"exactly at the limit", 1000, 1000, 1, 1_000_000, true},
		{"one pixel over", 1001, 1000, 1, 1_001_000, false},
		{"small image", 1920, 1080, 100, 2_073_600, true},
		{"over the default limit", 12000, 12000, 100, 144_000_000, false},
		{"product beyond 32 bits", 100000, 100000, 10000, 10_000_000_000, true},
		{"product beyond 32 bits over", 100000, 100000, 9999, 10_000_000_000, false},
		{"limit beyond 32 bits", 65535, 65535, 4000, 4_294_836_225, false},
		{"overflowing product", 1 << 40, 1 << 30, 1, math.MaxInt64, false},
		{"overflowing product no limit", 1 << 40, 1 << 30, 0, math.MaxInt64, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			px, ok := CheckPixelLimit(tc.w, tc.h, tc.maxMP)
			if px != tc.wantPixels || ok != tc.wantOK {
				t.Fatalf("CheckPixelLimit(%d,%d,%d) = (%d,%v), want (%d,%v)", tc.w, tc.h, tc.maxMP, px, ok, tc.wantPixels, tc.wantOK)
			}
		})
	}
}

func TestPixelLimitMessage(t *testing.T) {
	cases := []struct {
		what  string
		w, h  int
		maxMP int
		want  string
	}{
		{"source", 12000, 12000, 100, "source is 144.0 MP, above the 100 MP limit"},
		{"output", 2000, 1500, 1, "output is 3.0 MP, above the 1 MP limit"},
		{"source", 100000, 100000, 10000, "source is 10000.0 MP, above the 10000 MP limit"},
	}
	for _, tc := range cases {
		if got := PixelLimitMessage(tc.what, tc.w, tc.h, tc.maxMP); got != tc.want {
			t.Errorf("PixelLimitMessage(%q,%d,%d,%d) = %q, want %q", tc.what, tc.w, tc.h, tc.maxMP, got, tc.want)
		}
	}
}

func TestPlanConversion(t *testing.T) {
	png := func(w, h int) ImageInfo { return ImageInfo{FileType: "png", Width: w, Height: h} }
	cases := []struct {
		name     string
		info     ImageInfo
		req      ConvertRequest
		maxMP    int
		wantSkip string
		wantErr  string
	}{
		{"unknown target", png(10, 10), ConvertRequest{Target: "bmp"}, 100, "", `unsupported target format "bmp"`},
		{"plain conversion", png(1000, 1000), ConvertRequest{Target: FormatJXL}, 100, "", ""},
		{"recipe loss is skipped", ImageInfo{FileType: "png", Width: 10, Height: 10, SourceType: "a1111"}, ConvertRequest{Target: FormatJXL}, 100, PolicySkipMessage("a1111", FormatJXL), ""},
		{"recipe loss allowed", ImageInfo{FileType: "png", Width: 10, Height: 10, SourceType: "a1111"}, ConvertRequest{Target: FormatJXL, AllowRecipeLoss: true}, 100, "", ""},
		{"same format is skipped", png(10, 10), ConvertRequest{Target: FormatPNG, SkipSame: true}, 100, "Already PNG.", ""},
		{"same format with resize", png(10, 10), ConvertRequest{Target: FormatPNG, SkipSame: true, Width: 5}, 100, "", ""},
		{"same format without skip_same", png(10, 10), ConvertRequest{Target: FormatPNG}, 100, "", ""},
		{"different format is not skipped", ImageInfo{FileType: "jpeg", Width: 10, Height: 10}, ConvertRequest{Target: FormatPNG, SkipSame: true}, 100, "", ""},
		{"unsupported source type", ImageInfo{FileType: "gif", Width: 10, Height: 10}, ConvertRequest{Target: FormatPNG}, 100, "", "unsupported image format"},
		{"unsupported source type with spaces", ImageInfo{FileType: " mp4 ", Width: 10, Height: 10}, ConvertRequest{Target: FormatPNG}, 100, "", "unsupported image format"},
		{"unknown source type waits for the bytes", ImageInfo{Width: 10, Height: 10}, ConvertRequest{Target: FormatPNG}, 100, "", ""},
		{"source over the limit", png(20000, 20000), ConvertRequest{Target: FormatWebP}, 100, "source is 400.0 MP, above the 100 MP limit", ""},
		{"output over the limit", png(1000, 1000), ConvertRequest{Target: FormatWebP, Width: 20000, Height: 20000}, 100, "output is 400.0 MP, above the 100 MP limit", ""},
		{"output over the limit with ratio lock", png(1000, 1000), ConvertRequest{Target: FormatWebP, Width: 20000, LockRatio: true}, 100, "output is 400.0 MP, above the 100 MP limit", ""},
		{"output within the limit", png(1000, 1000), ConvertRequest{Target: FormatWebP, Width: 500, LockRatio: true}, 100, "", ""},
		{"unknown dimensions pass", ImageInfo{FileType: "png"}, ConvertRequest{Target: FormatWebP}, 100, "", ""},
		{"unknown dimensions with a huge output", ImageInfo{FileType: "png"}, ConvertRequest{Target: FormatWebP, Width: 20000, Height: 20000}, 100, "output is 400.0 MP, above the 100 MP limit", ""},
		{"no limit", png(50000, 50000), ConvertRequest{Target: FormatWebP}, 0, "", ""},
		{"recipe loss comes before same format", ImageInfo{FileType: "jxl", Width: 10, Height: 10, SourceType: "a1111"}, ConvertRequest{Target: FormatJXL, SkipSame: true}, 100, PolicySkipMessage("a1111", FormatJXL), ""},
		{"unsupported source type comes before the pixel limit", ImageInfo{FileType: "gif", Width: 20000, Height: 20000}, ConvertRequest{Target: FormatPNG}, 100, "", "unsupported image format"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skip, err := PlanConversion(tc.info, tc.req, tc.maxMP)
			if skip != tc.wantSkip {
				t.Errorf("skipReason = %q, want %q", skip, tc.wantSkip)
			}
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			if gotErr != tc.wantErr {
				t.Errorf("err = %q, want %q", gotErr, tc.wantErr)
			}
		})
	}
}

func TestPreflightReply(t *testing.T) {
	info := ImageInfo{FileType: "png", Width: 10, Height: 10}
	if reply, stop := preflightReply(info, ConvertRequest{Target: FormatWebP}, 100); stop || reply != (monplug.Reply{}) {
		t.Errorf("allowed conversion: stop=%v reply=%+v, want no reply", stop, reply)
	}
	if reply, stop := preflightReply(info, ConvertRequest{Target: FormatPNG, SkipSame: true}, 100); !stop || !reply.Warn || reply.Message != "Already PNG." {
		t.Errorf("same format: stop=%v reply=%+v, want warn Already PNG.", stop, reply)
	}
	if reply, stop := preflightReply(ImageInfo{FileType: "gif"}, ConvertRequest{Target: FormatPNG}, 100); !stop || !reply.Warn || reply.Message != "unsupported image format" {
		t.Errorf("unsupported type: stop=%v reply=%+v", stop, reply)
	}
	if reply, stop := preflightReply(ImageInfo{FileType: "png", Width: 20000, Height: 20000}, ConvertRequest{Target: FormatWebP}, 100); !stop || !reply.Warn || reply.Message != "source is 400.0 MP, above the 100 MP limit" {
		t.Errorf("pixel limit: stop=%v reply=%+v", stop, reply)
	}
	if reply, stop := preflightReply(ImageInfo{FileType: "png", Width: 10, Height: 10, SourceType: "comfyui"}, ConvertRequest{Target: FormatJXL}, 100); !stop || !reply.Warn || !strings.Contains(reply.Message, "would drop") {
		t.Errorf("recipe loss: stop=%v reply=%+v", stop, reply)
	}
}

func TestTaskSummary(t *testing.T) {
	cases := []struct {
		name                           string
		converted, skipped, failed     int
		label                          string
		cancelled                      bool
		firstErr, firstSkip, firstWarn string
		want                           string
	}{
		{"counts only", 2, 0, 0, "WebP", false, "", "", "", "converted 2, skipped 0, failed 0 to WebP"},
		{"error wins", 1, 1, 1, "JPEG XL", false, "#3: boom", "#2: skipped", "#1: warn", "converted 1, skipped 1, failed 1 to JPEG XL; #3: boom"},
		{"skip fallback", 0, 2, 0, "AVIF", false, "", "#1: Already AVIF.", "#1: warn", "converted 0, skipped 2, failed 0 to AVIF; #1: Already AVIF."},
		{"warning fallback", 1, 0, 0, "PNG", false, "", "", "#1: extra PNG text chunks are kept only in PNG", "converted 1, skipped 0, failed 0 to PNG; #1: extra PNG text chunks are kept only in PNG"},
		{"cancelled", 1, 0, 0, "WebP", true, "", "", "", "cancelled: converted 1, skipped 0, failed 0 to WebP"},
		{"cancelled with error", 0, 0, 1, "WebP", true, "#1: boom", "", "", "cancelled: converted 0, skipped 0, failed 1 to WebP; #1: boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := taskSummary(tc.converted, tc.skipped, tc.failed, tc.label, tc.cancelled, tc.firstErr, tc.firstSkip, tc.firstWarn)
			if got != tc.want {
				t.Errorf("taskSummary = %q, want %q", got, tc.want)
			}
		})
	}
	long := taskSummary(0, 0, 1, "WebP", false, strings.Repeat("x", 300), "", "")
	if n := utf8.RuneCountInString(long); n > 200 {
		t.Errorf("long summary is %d runes, want <= 200", n)
	}
}

func TestToolsSummary(t *testing.T) {
	ref := Toolchain{CJXL: "cjxl", Jixel: "jixel", DJXL: "djxl", JXLInfo: "jxlinfo", AVIFEnc: "avifenc", AVIFDec: "avifdec"}
	refJPEGLI := ref
	refJPEGLI.JPEGLI = "cjpegli"
	cases := []struct {
		name    string
		tc      Toolchain
		enc     JXLEncoder
		jpegEnc JpegEncoder
		want    string
	}{
		{"both auto with cjpegli", refJPEGLI, JXLEncoderAuto, JpegEncoderAuto, "JXL (libjxl) ready, AVIF ready, JPEG (jpegli) ready"},
		{"both auto without cjpegli", ref, JXLEncoderAuto, JpegEncoderAuto, "JXL (libjxl) ready, AVIF ready, JPEG (Go)"},
		{"both libjxl", refJPEGLI, JXLEncoderLibJXL, JpegEncoderAuto, "JXL (libjxl) ready, AVIF ready, JPEG (jpegli) ready"},
		{"both jixel", ref, JXLEncoderJixel, JpegEncoderAuto, "JXL (jixel-cli) ready, AVIF ready, JPEG (Go)"},
		{"forced jpegli missing", ref, JXLEncoderAuto, JpegEncoderJPEGLI, "JXL (libjxl) ready, AVIF ready, JPEG (jpegli) missing"},
		{"go explicit ignores cjpegli", refJPEGLI, JXLEncoderAuto, JpegEncoderGo, "JXL (libjxl) ready, AVIF ready, JPEG (Go)"},
		{"jpegli explicit present", refJPEGLI, JXLEncoderAuto, JpegEncoderJPEGLI, "JXL (libjxl) ready, AVIF ready, JPEG (jpegli) ready"},
		{"jixel only auto", Toolchain{Jixel: "jixel", DJXL: "djxl", JXLInfo: "jxlinfo"}, JXLEncoderAuto, JpegEncoderAuto, "JXL (jixel-cli) ready, AVIF missing, JPEG (Go)"},
		{"jixel only libjxl", Toolchain{Jixel: "jixel", DJXL: "djxl", JXLInfo: "jxlinfo"}, JXLEncoderLibJXL, JpegEncoderAuto, "JXL (libjxl) missing, AVIF missing, JPEG (Go)"},
		{"encoder without djxl", Toolchain{CJXL: "cjxl", AVIFEnc: "avifenc", AVIFDec: "avifdec"}, JXLEncoderAuto, JpegEncoderAuto, "JXL (libjxl) encoder ready, djxl missing, AVIF ready, JPEG (Go)"},
		{"encoder without jxlinfo", Toolchain{CJXL: "cjxl", DJXL: "djxl", AVIFEnc: "avifenc", AVIFDec: "avifdec"}, JXLEncoderAuto, JpegEncoderAuto, "JXL (libjxl) encoder ready, jxlinfo missing, AVIF ready, JPEG (Go)"},
		{"nothing auto", Toolchain{}, JXLEncoderAuto, JpegEncoderAuto, "JXL missing, AVIF missing, JPEG (Go)"},
		{"nothing auto with cjpegli", Toolchain{JPEGLI: "cjpegli"}, JXLEncoderAuto, JpegEncoderAuto, "JXL missing, AVIF missing, JPEG (jpegli) ready"},
		{"nothing libjxl", Toolchain{}, JXLEncoderLibJXL, JpegEncoderAuto, "JXL (libjxl) missing, AVIF missing, JPEG (Go)"},
		{"nothing forced jpegli", Toolchain{}, JXLEncoderAuto, JpegEncoderJPEGLI, "JXL missing, AVIF missing, JPEG (jpegli) missing"},
		{"avif only auto", Toolchain{AVIFEnc: "avifenc", AVIFDec: "avifdec"}, JXLEncoderAuto, JpegEncoderAuto, "JXL missing, AVIF ready, JPEG (Go)"},
		{"JXL ready, AVIF and forced jpegli missing", Toolchain{CJXL: "cjxl", DJXL: "djxl", JXLInfo: "jxlinfo"}, JXLEncoderAuto, JpegEncoderJPEGLI, "JXL (libjxl) ready, AVIF missing, JPEG (jpegli) missing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolsSummary(tc.tc, tc.enc, tc.jpegEnc); got != tc.want {
				t.Errorf("toolsSummary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStatusJPEGLIWarnings(t *testing.T) {
	complete := Toolchain{CJXL: "cjxl", DJXL: "djxl", JXLInfo: "jxlinfo", AVIFEnc: "avifenc", AVIFDec: "avifdec"}
	withJPEGLI := complete
	withJPEGLI.JPEGLI = "cjpegli"

	cases := []struct {
		name     string
		tc       Toolchain
		jxlEnc   JXLEncoder
		jpegEnc  JpegEncoder
		wantOpen bool
		wantMsg  string
	}{
		{"ready with auto and no cjpegli", complete, JXLEncoderAuto, JpegEncoderAuto, true, "encoders ready"},
		{"ready with go and no cjpegli", complete, JXLEncoderAuto, JpegEncoderGo, true, "encoders ready"},
		{"ready with forced jpegli present", withJPEGLI, JXLEncoderAuto, JpegEncoderJPEGLI, true, "encoders ready"},
		{"forced jpegli missing alone", complete, JXLEncoderAuto, JpegEncoderJPEGLI, false, "JPEG encoder missing (jpegli)"},
		{"forced jpegli missing with AVIF missing", Toolchain{CJXL: "cjxl", DJXL: "djxl", JXLInfo: "jxlinfo"}, JXLEncoderAuto, JpegEncoderJPEGLI, false, "AVIF tools missing; JPEG encoder missing (jpegli)"},
		{"forced jpegli missing with JXL missing", Toolchain{AVIFEnc: "avifenc", AVIFDec: "avifdec"}, JXLEncoderAuto, JpegEncoderJPEGLI, false, "JXL tools missing; JPEG encoder missing (jpegli)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &plugin{Plugin: &monplug.Plugin{}}
			p.state.Store(&runtimeState{
				cfg: Config{JXLEncoder: tc.jxlEnc, JpegEncoder: tc.jpegEnc},
				tc:  tc.tc,
			})
			level, msg := p.status()
			if (level == monplug.OK) != tc.wantOpen || msg != tc.wantMsg {
				t.Fatalf("status() = (%q, %q), want (OK=%v, %q)", level, msg, tc.wantOpen, tc.wantMsg)
			}
		})
	}
}

func TestPluginConverterPassesJPEGEncoder(t *testing.T) {
	for _, enc := range []JpegEncoder{JpegEncoderAuto, JpegEncoderJPEGLI, JpegEncoderGo} {
		p := &plugin{Plugin: &monplug.Plugin{}}
		p.state.Store(&runtimeState{cfg: Config{JpegEncoder: enc}})
		if got := p.converter().JPEGEncoder; got != enc {
			t.Errorf("converter().JPEGEncoder = %q, want %q", got, enc)
		}
	}
}

func TestPluginConverterPassesEncoderArgs(t *testing.T) {
	p := &plugin{Plugin: &monplug.Plugin{}}
	p.state.Store(&runtimeState{cfg: Config{
		CJXLArgs:    "--effort 9",
		JixelArgs:   "--effort 7",
		AVIFEncArgs: "--speed 10",
		JPEGLIArgs:  "--chroma_subsampling 4:4:4",
	}})
	c := p.converter()
	if c.CJXLArgs != "--effort 9" || c.JixelArgs != "--effort 7" ||
		c.AVIFEncArgs != "--speed 10" || c.JPEGLIArgs != "--chroma_subsampling 4:4:4" {
		t.Errorf("converter encoder args = %+v, want all configured values", c)
	}
}
