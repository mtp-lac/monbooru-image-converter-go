package main

import (
	"bytes"
	"context"
	"image/color"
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
	if !tools.HasJXLFor(JXLEncoderAuto) {
		t.Fatalf("DiscoverTools did not find a usable JXL toolchain: %+v", tools)
	}
	if !tools.HasAVIF() {
		t.Fatalf("DiscoverTools did not find a usable AVIF toolchain: %+v", tools)
	}
	if tools.JXLInfo == "" {
		t.Errorf("DiscoverTools did not find jxlinfo: %+v", tools)
	}
	if tools.Jixel == "" {
		t.Errorf("DiscoverTools did not find jixel-cli: %+v", tools)
	}

	// cjxl must be the reference libjxl build, never jixel-cli.
	jixelPath := filepath.Join(base, "libjxl", "cjxl.exe")
	if strings.EqualFold(filepath.Clean(tools.CJXL), filepath.Clean(jixelPath)) {
		t.Fatalf("DiscoverTools picked libjxl\\cjxl.exe as reference cjxl: %s", tools.CJXL)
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

	if tools.Jixel != "" {
		out, err = RunTool(context.Background(), tools.Jixel, "-V")
		if err != nil {
			t.Fatalf("RunTool(jixel -V): %v", err)
		}
		if !strings.Contains(strings.ToLower(string(out)), "jixel") {
			t.Fatalf("jixel at %s did not identify as jixel-cli: %q", tools.Jixel, out)
		}
	}

	if path, kind := tools.JXLEncoderPath(JXLEncoderAuto); path != tools.CJXL || kind != JXLEncoderLibJXL {
		t.Errorf("auto encoder = %q (%s), want reference cjxl", path, kind)
	}
	if path, kind := tools.JXLEncoderPath(JXLEncoderLibJXL); path != tools.CJXL || kind != JXLEncoderLibJXL {
		t.Errorf("libjxl encoder = %q (%s), want %q", path, kind, tools.CJXL)
	}
	if path, kind := tools.JXLEncoderPath(JXLEncoderJixel); path != tools.Jixel || kind != JXLEncoderJixel {
		t.Errorf("jixel encoder = %q (%s), want %q", path, kind, tools.Jixel)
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

func TestToolOutputMatches(t *testing.T) {
	cases := []struct {
		name string
		kind toolKind
		out  string
		want bool
	}{
		{"reference cjxl", toolCJXL, "cjxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project", true},
		{"jixel as cjxl", toolCJXL, "jixel-cli 0.5.16", false},
		{"reference djxl", toolDJXL, "djxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project", true},
		{"jixel as djxl", toolDJXL, "jixel-cli 0.5.16", false},
		{"jixel", toolJixel, "jixel-cli 0.5.16", true},
		{"reference as jixel", toolJixel, "cjxl v0.12.0 a7a9c78\nCopyright (c) the JPEG XL Project", false},
		{"avifenc", toolAVIFEnc, "Version: 1.4.2 (aom [enc/dec]:3.14.1)", true},
		{"avifdec", toolAVIFDec, "Version: 1.4.2 (aom [enc/dec]:3.14.1)", true},
		{"jxlinfo", toolJXLInfo, "Usage: jxlinfo.exe [-v] [-h] INPUT", true},
		{"empty", toolJixel, "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolOutputMatches(tc.kind, []byte(tc.out)); got != tc.want {
				t.Fatalf("toolOutputMatches(%v, %q) = %v, want %v", tc.kind, tc.out, got, tc.want)
			}
		})
	}
}

func TestJXLEncoderPathResolution(t *testing.T) {
	onlyRef := Toolchain{CJXL: "ref-cjxl", DJXL: "djxl"}
	if path, kind := onlyRef.JXLEncoderPath(JXLEncoderAuto); path != "ref-cjxl" || kind != JXLEncoderLibJXL {
		t.Errorf("onlyRef auto = %q (%s), want ref-cjxl (libjxl)", path, kind)
	}
	if path, kind := onlyRef.JXLEncoderPath(JXLEncoderJixel); path != "" || kind != "" {
		t.Errorf("onlyRef jixel = %q (%s), want unavailable", path, kind)
	}
	if onlyRef.HasJXLFor(JXLEncoderJixel) {
		t.Error("onlyRef.HasJXLFor(jixel) = true, want false")
	}

	onlyJixel := Toolchain{Jixel: "jixel-cli", DJXL: "djxl"}
	if path, kind := onlyJixel.JXLEncoderPath(JXLEncoderAuto); path != "jixel-cli" || kind != JXLEncoderJixel {
		t.Errorf("onlyJixel auto = %q (%s), want jixel-cli (jixel)", path, kind)
	}
	if path, kind := onlyJixel.JXLEncoderPath(JXLEncoderLibJXL); path != "" || kind != "" {
		t.Errorf("onlyJixel libjxl = %q (%s), want unavailable", path, kind)
	}
	if !onlyJixel.HasJXLFor(JXLEncoderJixel) || !onlyJixel.HasJXLFor(JXLEncoderAuto) {
		t.Error("onlyJixel should be ready for auto and jixel")
	}

	both := Toolchain{CJXL: "ref-cjxl", Jixel: "jixel-cli", DJXL: "djxl"}
	if path, kind := both.JXLEncoderPath(JXLEncoderAuto); path != "ref-cjxl" || kind != JXLEncoderLibJXL {
		t.Errorf("both auto = %q (%s), want reference cjxl", path, kind)
	}
	if path, kind := both.JXLEncoderPath(JXLEncoderJixel); path != "jixel-cli" || kind != JXLEncoderJixel {
		t.Errorf("both jixel = %q (%s), want jixel-cli", path, kind)
	}
	if path, kind := both.JXLEncoderPath(JXLEncoderLibJXL); path != "ref-cjxl" || kind != JXLEncoderLibJXL {
		t.Errorf("both libjxl = %q (%s), want ref-cjxl", path, kind)
	}

	noDec := Toolchain{Jixel: "jixel-cli"}
	if noDec.HasJXL() || noDec.HasJXLFor(JXLEncoderJixel) {
		t.Error("encoder without djxl must not report HasJXL")
	}
	if path, kind := noDec.JXLEncoderPath(JXLEncoderJixel); path != "jixel-cli" || kind != JXLEncoderJixel {
		t.Errorf("noDec jixel encoder path = %q (%s), want jixel-cli", path, kind)
	}
}

func TestJXLEncoderParse(t *testing.T) {
	cases := []struct {
		in   string
		want JXLEncoder
	}{
		{"", JXLEncoderAuto},
		{"auto", JXLEncoderAuto},
		{"libjxl", JXLEncoderLibJXL},
		{"LIBJXL", JXLEncoderLibJXL},
		{"jixel", JXLEncoderJixel},
		{"jixel-cli", JXLEncoderJixel},
		{" jixel ", JXLEncoderJixel},
		{"nope", JXLEncoderAuto},
	}
	for _, tc := range cases {
		if got := ParseJXLEncoder(tc.in); got != tc.want {
			t.Errorf("ParseJXLEncoder(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestExternalJXLEncodeRoundTrip exercises every installed JPEG XL encoder
// against djxl, checking metadata and lossless pixels at quality 100.
func TestExternalJXLEncodeRoundTrip(t *testing.T) {
	tools := DiscoverTools("", "")
	if tools.DJXL == "" {
		t.Skip("djxl is not installed")
	}
	var encoders []JXLEncoder
	if tools.CJXL != "" {
		encoders = append(encoders, JXLEncoderLibJXL)
	}
	if tools.Jixel != "" {
		encoders = append(encoders, JXLEncoderJixel)
	}
	if len(encoders) == 0 {
		t.Skip("no JPEG XL encoder is installed")
	}

	exif := SetEXIFUserComment(nil, "masterpiece\nNegative prompt: lowres\nSteps: 20")
	exif = SetEXIFASCII(exif, exifTagMake, "TestCam")
	icc, err := os.ReadFile(filepath.Join("testdata", "srgb.icc"))
	if err != nil {
		t.Fatalf("read testdata/srgb.icc: %v", err)
	}
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/">jxl test 日本語</x:xmpmeta>`)
	img := metaTestImage()

	for _, enc := range encoders {
		t.Run(enc.Label(), func(t *testing.T) {
			c := &Converter{Tools: tools, JXLEncoder: enc, TempDir: t.TempDir()}
			meta := &Metadata{EXIF: exif, ICC: icc, XMP: xmp}
			out, err := c.encodeExternal(context.Background(), FormatJXL, img, 100, meta)
			if err != nil {
				t.Fatalf("encodeExternal: %v", err)
			}
			if got, ok := DetectFormat(out); !ok || got != FormatJXL {
				t.Fatalf("DetectFormat = %q, %v, want jxl", got, ok)
			}
			back := ReadJXLMetadata(out)
			if !bytes.Equal(back.EXIF, exif) {
				t.Errorf("EXIF round-trip mismatch: got %d bytes, want %d", len(back.EXIF), len(exif))
			}
			if !bytes.Equal(back.XMP, xmp) {
				t.Errorf("XMP round-trip mismatch: got %q, want %q", back.XMP, xmp)
			}

			decoded, gotICC, err := c.decodeExternal(context.Background(), FormatJXL, out)
			if err != nil {
				t.Fatalf("decodeExternal: %v", err)
			}
			if !bytes.Equal(gotICC, icc) {
				t.Errorf("ICC round-trip mismatch: got %d bytes, want %d", len(gotICC), len(icc))
			}
			b := img.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					want := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
					got := color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA)
					if want != got {
						t.Fatalf("pixel (%d,%d) = %+v, want %+v (quality 100 should be lossless)", x, y, got, want)
					}
				}
			}
		})
	}
}
