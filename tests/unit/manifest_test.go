package main

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// The image gallery's viewer bar is where an image is viewed from the start
// screen, so the quick convert buttons must be declared there as relays.
func TestManifestOffersQuickConvertButtonsInTheGalleryViewer(t *testing.T) {
	data, err := os.ReadFile("plugin.toml")
	if err != nil {
		t.Fatalf("read plugin.toml: %v", err)
	}
	want := map[string]string{
		"viewer-webp": "/convert/webp",
		"viewer-jpeg": "/convert/jpeg",
		"viewer-png":  "/convert/png",
		"viewer-jxl":  "/convert/jxl",
		"viewer-avif": "/convert/avif",
	}
	field := regexp.MustCompile(`(?m)^\s*([a-z_]+)\s*=\s*"([^"]*)"\s*$`)
	seen := map[string]bool{}
	for _, block := range strings.Split(string(data), "[[slot]]")[1:] {
		if i := strings.Index(block, "\n["); i >= 0 {
			block = block[:i]
		}
		values := map[string]string{}
		for _, m := range field.FindAllStringSubmatch(block, -1) {
			values[m[1]] = m[2]
		}
		path, ok := want[values["id"]]
		if !ok {
			continue
		}
		seen[values["id"]] = true
		if values["slot"] != "viewer-actions" || values["mode"] != "relay" || values["media"] != "image" || values["path"] != path {
			t.Errorf("slot %s = %v, want slot=viewer-actions mode=relay media=image path=%s", values["id"], values, path)
		}
	}
	for id := range want {
		if !seen[id] {
			t.Errorf("plugin.toml has no %s slot", id)
		}
	}
}

func TestManifestRetiresEncoderSettings(t *testing.T) {
	data, err := os.ReadFile("plugin.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"tools_dir", "_extra_args"} {
		if strings.Contains(string(data), key) {
			t.Errorf("manifest contains %s", key)
		}
	}
}

func TestManifestRelease(t *testing.T) {
	type setting struct {
		Type     string
		Default  any
		Min, Max int
		Choices  []string
	}
	var m struct {
		Version  string
		Contract int
		Grants   []string
		Slot     []struct{ ID, Slot, Label, Mode, Media, Path string }
		Settings map[string]setting
	}
	if _, err := toml.DecodeFile("plugin.toml", &m); err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.8.1" || m.Contract != 2 || !reflect.DeepEqual(m.Grants, []string{"read", "write"}) {
		t.Errorf("version, contract or grants: %s %d %v", m.Version, m.Contract, m.Grants)
	}
	ids := []string{"convert", "batch-convert", "status"}
	for _, prefix := range []string{"to-", "viewer-", "batch-"} {
		for _, suffix := range []string{"webp", "jpeg", "png", "jxl", "avif"} {
			ids = append(ids, prefix+suffix)
		}
	}
	seen := map[string]bool{}
	for _, slot := range m.Slot {
		if slot.ID == "batch-convert" && (slot.Slot != "batch-bar" || slot.Label != "Convert" || slot.Mode != "relay" || slot.Media != "image" || slot.Path != "/selection" || seen["batch-webp"]) {
			t.Errorf("wrong selection Convert button or order: %+v", slot)
		}
		seen[slot.ID] = true
	}
	if len(m.Slot) != len(ids) {
		t.Errorf("got %d slots", len(m.Slot))
	}
	for _, id := range ids {
		if !seen[id] {
			t.Errorf("missing slot %s", id)
		}
	}
	want := map[string]setting{
		"monbooru_url":              {Type: "text", Default: ""},
		"format":                    {"choice", "webp", 0, 0, []string{"webp", "jpeg", "png", "jxl", "avif"}},
		"quality":                   {"int", int64(90), 1, 100, nil},
		"skip_same":                 {Type: "bool", Default: true},
		"lossless_jpeg":             {Type: "bool", Default: true},
		"allow_recipe_loss":         {Type: "bool", Default: false},
		"max_megapixels":            {"int", int64(100), 0, 100000, nil},
		"jxl_encoder":               {"choice", "auto", 0, 0, []string{"auto", "libjxl", "jixel"}},
		"jpeg_encoder":              {"choice", "auto", 0, 0, []string{"auto", "jpegli", "go"}},
		"cjxl_effort":               {"int", int64(7), 1, 10, nil},
		"jixel_effort":              {"int", int64(7), 1, 10, nil},
		"avif_speed":                {"choice", "auto", 0, 0, []string{"auto", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}},
		"jpegli_chroma_subsampling": {"choice", "auto", 0, 0, []string{"auto", "444", "440", "422", "420"}},
		"jpegli_progressive_level":  {"choice", "auto", 0, 0, []string{"auto", "0", "1", "2"}},
	}
	if len(m.Settings) != len(want) {
		t.Errorf("got %d settings, want %d", len(m.Settings), len(want))
	}
	for key, w := range want {
		if got := m.Settings[key]; !reflect.DeepEqual(got, w) {
			t.Errorf("%s = %+v, want %+v", key, got, w)
		}
	}
}
