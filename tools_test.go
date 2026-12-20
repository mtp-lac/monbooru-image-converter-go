package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestToolsRunToolNonexistent(t *testing.T) {
	_, err := RunTool(context.Background(), "definitely-not-a-real-tool-monbooru-xyz")
	if err == nil {
		t.Fatal("RunTool with a nonexistent executable returned nil error")
	}
	if !strings.Contains(err.Error(), "definitely-not-a-real-tool-monbooru-xyz") {
		t.Errorf("error does not name the tool: %v", err)
	}
}

func TestToolsDiscoverXLConverter(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("XL Converter paths are Windows-only")
	}
	base := ""
	for _, candidate := range []string{
		`C:\Program Files (x86)\XL Converter\_internal\bin\win`,
		`C:\Program Files\XL Converter\_internal\bin\win`,
	} {
		if st, err := os.Stat(candidate); err == nil && st.IsDir() {
			base = candidate
			break
		}
	}
	if base == "" {
		t.Skip("XL Converter is not installed on this machine")
	}

	tools := DiscoverTools("", base)
	if !tools.HasJXL() {
		t.Fatalf("DiscoverTools did not find a usable JXL toolchain: %+v", tools)
	}
	if !tools.HasAVIF() {
		t.Fatalf("DiscoverTools did not find a usable AVIF toolchain: %+v", tools)
	}
	if tools.JXLInfo == "" {
		t.Errorf("DiscoverTools did not find jxlinfo: %+v", tools)
	}

	// cjxl must be the reference libjxl build, never jixel-cli.
	jixelPath := filepath.Join(base, "libjxl", "cjxl.exe")
	if strings.EqualFold(filepath.Clean(tools.CJXL), filepath.Clean(jixelPath)) {
		t.Fatalf("DiscoverTools picked libjxl\\cjxl.exe (possibly jixel-cli): %s", tools.CJXL)
	}
	out, err := RunTool(context.Background(), tools.CJXL, "-V")
	if err != nil {
		t.Fatalf("RunTool(cjxl -V): %v", err)
	}
	text := string(out)
	if !strings.Contains(strings.ToLower(text), "jpeg xl") {
		t.Fatalf("cjxl at %s did not identify as JPEG XL: %q", tools.CJXL, text)
	}
	if strings.Contains(strings.ToLower(text), "jixel") {
		t.Fatalf("cjxl at %s is jixel-cli: %q", tools.CJXL, text)
	}

	out, err = RunTool(context.Background(), tools.DJXL, "-V")
	if err != nil {
		t.Fatalf("RunTool(djxl -V): %v", err)
	}
	if !strings.Contains(strings.ToLower(string(out)), "jpeg xl") {
		t.Fatalf("djxl at %s did not identify as JPEG XL: %q", tools.DJXL, out)
	}

	if tools.JXLInfo != "" {
		out, err = RunTool(context.Background(), tools.JXLInfo, "-h")
		if err != nil && len(out) == 0 {
			t.Fatalf("RunTool(jxlinfo -h): %v", err)
		}
		if !strings.Contains(strings.ToLower(string(out)), "jxlinfo") {
			t.Fatalf("jxlinfo at %s did not print usage: %q", tools.JXLInfo, out)
		}
	}

	out, err = RunTool(context.Background(), tools.AVIFEnc, "-V")
	if err != nil {
		t.Fatalf("RunTool(avifenc -V): %v", err)
	}
	if !strings.Contains(string(out), "Version:") {
		t.Fatalf("avifenc at %s did not print a version: %q", tools.AVIFEnc, out)
	}

	out, err = RunTool(context.Background(), tools.AVIFDec, "-V")
	if err != nil {
		t.Fatalf("RunTool(avifdec -V): %v", err)
	}
	if !strings.Contains(string(out), "Version:") {
		t.Fatalf("avifdec at %s did not print a version: %q", tools.AVIFDec, out)
	}
}
