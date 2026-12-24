package main

import (
	"bytes"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	monplug "github.com/monbooru/registry/sdk/go"
)

func TestSafeBackKeepsSameHost(t *testing.T) {
	r := httptest.NewRequest("GET", "/convert/default/3", nil)
	r.Header.Set("X-Forwarded-Host", "localhost:8455")
	r.Header.Set("X-Forwarded-Proto", "http")
	raw := "http://localhost:8455/images/3?gallery=default"
	if got := safeBack(r, raw); got != raw {
		t.Fatalf("safeBack = %q, want %q", got, raw)
	}
}

func TestSafeBackRefusesAnotherHost(t *testing.T) {
	r := httptest.NewRequest("GET", "/convert/default/3", nil)
	r.Header.Set("X-Forwarded-Host", "localhost:8455")
	r.Header.Set("X-Forwarded-Proto", "http")
	for _, raw := range []string{
		"https://evil.example/",
		"javascript:alert(1)",
		"//evil.example/path",
		"",
	} {
		if got := safeBack(r, raw); got != "http://localhost:8455/" {
			t.Errorf("safeBack(%q) = %q, want front page", raw, got)
		}
	}
}

func TestFormFromPost(t *testing.T) {
	body := url.Values{
		"format":            {"jpeg"},
		"quality":           {"85"},
		"width":             {"320"},
		"height":            {"0"},
		"ratio":             {"1"},
		"allow_recipe_loss": {"1"},
	}.Encode()
	r := httptest.NewRequest("POST", "/convert/default/3", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	form, err := formFromPost(r)
	if err != nil {
		t.Fatalf("formFromPost: %v", err)
	}
	if form.Text("format") != "jpeg" || form.Int("quality") != 85 || form.Int("width") != 320 || form.Int("height") != 0 {
		t.Fatalf("formFromPost = %#v", form)
	}
	if !form.Bool("ratio") || !form.Bool("allow_recipe_loss") {
		t.Fatalf("checkboxes not read: %#v", form)
	}
}

func TestFormFromPostUncheckedCheckboxesAreFalse(t *testing.T) {
	body := url.Values{"format": {"png"}, "quality": {"90"}}.Encode()
	r := httptest.NewRequest("POST", "/convert/default/3", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	form, err := formFromPost(r)
	if err != nil {
		t.Fatalf("formFromPost: %v", err)
	}
	if form.Bool("ratio") || form.Bool("allow_recipe_loss") {
		t.Fatalf("unchecked checkboxes read as true: %#v", form)
	}
}

func TestFormFromPostRejectsNonNumber(t *testing.T) {
	body := url.Values{"format": {"png"}, "width": {"wide"}}.Encode()
	r := httptest.NewRequest("POST", "/convert/default/3", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if _, err := formFromPost(r); err == nil {
		t.Fatal("formFromPost accepted a non-numeric width")
	}
}

func TestConvertPageViewDefaultsAndForm(t *testing.T) {
	cfg := defaultConfig()
	v := newConvertPageView(7, "http://localhost:8455/images/7", cfg)
	if v.Format != "webp" || v.Quality != "90" || v.Width != "0" || v.Height != "0" || !v.LockRatio || v.AllowRecipeLoss {
		t.Fatalf("defaults = %+v", v)
	}
	if len(v.Formats) != 5 || v.QualityHint == "" {
		t.Fatalf("form metadata = %+v", v)
	}
	applyFormToView(&v, monplug.Settings{
		"format": "avif", "quality": float64(70), "width": float64(320), "height": float64(0),
		"ratio": false, "allow_recipe_loss": true,
	})
	if v.Format != "avif" || v.Quality != "70" || v.Width != "320" || v.Height != "0" || v.LockRatio || !v.AllowRecipeLoss {
		t.Fatalf("applied form = %+v", v)
	}
}

func TestConvertPageTemplate(t *testing.T) {
	cfg := defaultConfig()
	v := newConvertPageView(7, "http://localhost:8455/images/7", cfg)
	v.HasInfo = true
	v.Current = "PNG · 32×24 · 1.0 KB"
	v.Prompts = "A1111 + ComfyUI"
	v.Encoders = "JXL missing, AVIF missing, JPEG (Go)"
	v.SrcWidth, v.SrcHeight = 32, 24
	var buf bytes.Buffer
	if err := convertPageTemplate.Execute(&buf, v); err != nil {
		t.Fatalf("execute: %v", err)
	}
	out := buf.String()
	for _, want := range []string{
		"Convert image #7",
		`<form method="post">`,
		`name="format"`,
		`name="quality"`,
		`name="width"`,
		`name="height"`,
		`name="ratio"`,
		`name="allow_recipe_loss"`,
		`value="webp" selected`,
		"PNG · 32×24 · 1.0 KB",
		"<dt>Arguments</dt><dd>A1111 &#43; ComfyUI</dd>",
		"A1111 &#43; ComfyUI",
		"JXL missing, AVIF missing, JPEG (Go)",
		"http://localhost:8455/images/7",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("template output missing %q", want)
		}
	}
	if strings.Contains(out, "Stored prompts") || strings.Contains(strings.ToLower(out), "stored prompt") {
		t.Error("template still shows the old Stored prompts label")
	}
	note := strings.Index(out, "Extra PNG text chunks are kept only in PNG.")
	form := strings.Index(out, `<form method="post">`)
	formEnd := strings.Index(out, `</form>`)
	if note < 0 || form < 0 || note < form || note > formEnd {
		t.Error("PNG text-chunk note should be inside the Convert form")
	}
	if !strings.Contains(out, "dlg.style.width = 'min(660px, 94vw)'") || !strings.Contains(out, "frame.style.height") {
		t.Error("template should fit the popup dialog to the compact content")
	}
}

func TestConvertPageTemplateShowsRefusal(t *testing.T) {
	cfg := defaultConfig()
	v := newConvertPageView(7, "http://localhost:8455/images/7", cfg)
	v.HasInfo = true
	v.Warning = "converting to JPEG XL would drop stored prompts"
	var buf bytes.Buffer
	if err := convertPageTemplate.Execute(&buf, v); err != nil {
		t.Fatalf("execute: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, v.Warning) {
		t.Error("template did not show the refusal warning")
	}
	if !strings.Contains(out, `<form method="post">`) {
		t.Error("template hid the form after a refusal")
	}
}
