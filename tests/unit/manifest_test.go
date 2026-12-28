package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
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
	if !regexp.MustCompile(`(?m)^version\s*=\s*"1\.7\.0"\s*$`).Match(data) {
		t.Error("expected plugin version 1.7.0")
	}
	for _, key := range []string{"tools_dir", "_extra_args"} {
		if strings.Contains(string(data), key) {
			t.Errorf("manifest contains %s", key)
		}
	}
}
