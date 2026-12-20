package main

import (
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
		JXLEncoder:    JXLEncoderAuto,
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
	if cfg.AllowRecipeLoss {
		t.Error("AllowRecipeLoss = true, want false")
	}
	if cfg.ToolsDir != "" {
		t.Errorf("ToolsDir = %q, want empty", cfg.ToolsDir)
	}
	if cfg.JXLEncoder != JXLEncoderAuto {
		t.Errorf("JXLEncoder = %q, want auto", cfg.JXLEncoder)
	}
	if cfg.MaxMegapixels != 100 {
		t.Errorf("MaxMegapixels = %d, want 100", cfg.MaxMegapixels)
	}
}

func TestConfigFromSettingsValid(t *testing.T) {
	cfg := ConfigFromSettings(monplug.Settings{
		"format":            "jpeg",
		"quality":           float64(80),
		"skip_same":         false,
		"allow_recipe_loss": true,
		"tools_dir":         "  C:/tools  ",
		"jxl_encoder":       "jixel",
		"max_megapixels":    float64(250),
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
	if !cfg.AllowRecipeLoss {
		t.Error("AllowRecipeLoss = false, want true")
	}
	if cfg.ToolsDir != "C:/tools" {
		t.Errorf("ToolsDir = %q, want trimmed value", cfg.ToolsDir)
	}
	if cfg.JXLEncoder != JXLEncoderJixel {
		t.Errorf("JXLEncoder = %q, want jixel", cfg.JXLEncoder)
	}
	if cfg.MaxMegapixels != 250 {
		t.Errorf("MaxMegapixels = %d, want 250", cfg.MaxMegapixels)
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
		{"largest honoured value", monplug.Settings{"max_megapixels": float64(1000000)}, 1000000},
		{"negative keeps the default", monplug.Settings{"max_megapixels": float64(-1)}, 100},
		{"above the honoured range keeps the default", monplug.Settings{"max_megapixels": float64(1000001)}, 100},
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
	small := ImageInfo{Width: 1000, Height: 800}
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
		{"unknown format", small, ConvertRequest{Target: Format("bmp")}, false},
		{"large source", ImageInfo{Width: 2000, Height: 2000}, req, false},
		{"large requested output", small, ConvertRequest{Target: FormatWebP, Width: 2000, Height: 2000, LockRatio: true}, false},
		{"shrink large source still background", ImageInfo{Width: 4000, Height: 2000}, ConvertRequest{Target: FormatWebP, Width: 1000, Height: 500, LockRatio: true}, false},
		{"unknown width", ImageInfo{Width: 0, Height: 800}, req, false},
		{"unknown height", ImageInfo{Width: 800, Height: 0}, req, false},
		{"negative dims", ImageInfo{Width: -10, Height: -10}, req, false},
		{"exactly two megapixels", ImageInfo{Width: 2000, Height: 1000}, req, true},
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
