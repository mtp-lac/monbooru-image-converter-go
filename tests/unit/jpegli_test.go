package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func jpegliTestImage() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 9, 7))
	for y := 0; y < 7; y++ {
		for x := 0; x < 9; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 20), G: uint8(y * 30), B: 160, A: uint8(40 + x*20)})
		}
	}
	return img
}

func TestJPEGLIArgs(t *testing.T) {
	c := Converter{Tuning: EncoderTuning{CJXLEffort: 4, AVIFSpeed: "0"}}
	for _, tc := range []struct {
		chroma, level string
		want          []string
	}{
		{"444", "0", []string{"in", "out", "-q", "1", "--yuv", "--quiet", "--chroma_subsampling", "444", "-p", "0"}},
		{"440", "1", []string{"in", "out", "-q", "1", "--yuv", "--quiet", "--chroma_subsampling", "440", "-p", "1"}},
		{"422", "2", []string{"in", "out", "-q", "1", "--yuv", "--quiet", "--chroma_subsampling", "422", "-p", "2"}},
		{"420", "auto", []string{"in", "out", "-q", "1", "--yuv", "--quiet", "--chroma_subsampling", "420"}},
		{"auto", "0", []string{"in", "out", "-q", "1", "--yuv", "--quiet", "-p", "0"}},
	} {
		tuned := Converter{Tuning: ConfigFromSettings(map[string]any{"jpegli_chroma_subsampling": tc.chroma, "jpegli_progressive_level": tc.level}).Tuning}
		if got := tuned.jpegliArgs("in", "out", -1); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
	got := c.jpegliArgs("in.png", "out.jpg", 82)
	want := []string{"in.png", "out.jpg", "-q", "82", "--yuv", "--quiet"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("jpegliArgs = %#v, want %#v", got, want)
	}
	if got := c.jpegliArgs("in.png", "out.jpg", 120); got[3] != "100" {
		t.Fatalf("clamped quality arg = %q, want 100", got[3])
	}
}

func TestEncodeJPEGDefaultsToGo(t *testing.T) {
	img := jpegliTestImage()
	c := &Converter{TempDir: t.TempDir(), Tuning: EncoderTuning{JPEGliChromaSubsampling: "444", JPEGliProgressiveLevel: "2"}}
	got, warnings, err := c.encodeJPEG(context.Background(), img, 77, nil)
	if err != nil {
		t.Fatalf("encodeJPEG: %v", err)
	}
	want, err := EncodeJPEG(img, 77)
	if err != nil {
		t.Fatalf("EncodeJPEG: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("Go-selected output differs from EncodeJPEG")
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if format, ok := DetectFormat(got); !ok || format != FormatJPEG {
		t.Fatalf("output format = %q, %v; want JPEG", format, ok)
	}
}

func TestEncodeJPEGAutoFallsBackWhenJPEGLIFails(t *testing.T) {
	img := jpegliTestImage()
	c := &Converter{
		Tools:   Toolchain{JPEGLI: filepath.Join(t.TempDir(), "missing-cjpegli")},
		TempDir: t.TempDir(),
	}
	got, warnings, err := c.encodeJPEG(context.Background(), img, 77, nil)
	if err != nil {
		t.Fatalf("encodeJPEG: %v", err)
	}
	if len(warnings) == 0 || warnings[0] != jpegliFallbackWarning {
		t.Fatalf("warnings = %v, want fallback warning first", warnings)
	}
	if format, ok := DetectFormat(got); !ok || format != FormatJPEG {
		t.Fatalf("output format = %q, %v; want JPEG", format, ok)
	}
	if _, err := jpeg.Decode(bytes.NewReader(got)); err != nil {
		t.Fatalf("fallback output does not decode: %v", err)
	}
}

func TestEncodeJPEGForcedJPEGLIMissing(t *testing.T) {
	c := &Converter{JPEGEncoder: JpegEncoderJPEGLI, TempDir: t.TempDir()}
	_, _, err := c.encodeJPEG(context.Background(), jpegliTestImage(), 80, nil)
	if err == nil {
		t.Fatal("encodeJPEG succeeded without cjpegli")
	}
	for _, hint := range []string{"needs cjpegli", "plugin folder", "PATH", "MONBOORU_CONVERTER_TOOLS (standalone)"} {
		if !strings.Contains(err.Error(), hint) {
			t.Errorf("missing %q in %v", hint, err)
		}
	}
}

func TestEncodeJPEGDoesNotFallbackAfterCancellation(t *testing.T) {
	c := &Converter{
		Tools:   Toolchain{JPEGLI: filepath.Join(t.TempDir(), "missing-cjpegli")},
		TempDir: t.TempDir(),
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, warnings, err := c.encodeJPEG(ctx, jpegliTestImage(), 80, nil)
	if err == nil {
		t.Fatal("encodeJPEG succeeded with canceled context")
	}
	if len(warnings) != 0 {
		t.Fatalf("cancellation unexpectedly fell back: %v", warnings)
	}
}

func TestEncodeJPEGMetadataRoundTrip(t *testing.T) {
	img := jpegliTestImage()
	exif := SetEXIFUserComment(nil, "jpegli round trip\nSteps: 20")
	exif = SetEXIFASCII(exif, exifTagModel, "prompt:jpegli-test")
	icc := append([]byte("jpegli-test-icc\x00"), bytes.Repeat([]byte{0x31, 0x72, 0xa4}, 100)...)
	xmp := []byte(`<x:xmpmeta>jpegli test</x:xmpmeta>`)
	iptc := []byte("8BIM\x04\x04\x00\x00\x00\x00\x00\x00jpegli iptc")
	meta := &Metadata{EXIF: exif, ICC: icc, XMP: xmp, IPTC: iptc}
	c := &Converter{JPEGEncoder: JpegEncoderGo, TempDir: t.TempDir()}

	out, warnings, err := c.encodeJPEG(context.Background(), img, 80, meta)
	if err != nil {
		t.Fatalf("encodeJPEG: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	got := ExtractMetadata(FormatJPEG, out)
	if !bytes.Equal(got.EXIF, exif) {
		t.Errorf("EXIF mismatch")
	}
	if !bytes.Equal(got.XMP, xmp) {
		t.Errorf("XMP = %q, want %q", got.XMP, xmp)
	}
	if !bytes.Equal(got.ICC, icc) {
		t.Errorf("ICC mismatch: got %d bytes, want %d", len(got.ICC), len(icc))
	}
	if !bytes.Equal(got.IPTC, iptc) {
		t.Errorf("IPTC = %q, want %q", got.IPTC, iptc)
	}
}

func TestEncodeJPEGliWritesUnderTempDir(t *testing.T) {
	// A non-executable path is enough to verify temporary input creation gets
	// far enough for RunTool to be the reported failure source.
	tempDir := t.TempDir()
	toolPath := filepath.Join(tempDir, "missing-cjpegli")
	c := &Converter{Tools: Toolchain{JPEGLI: toolPath}, TempDir: tempDir}
	_, err := c.encodeJPEGli(context.Background(), jpegliTestImage(), 80)
	if err == nil {
		t.Fatal("encodeJPEGli succeeded without an executable")
	}
	entries, readErr := os.ReadDir(tempDir)
	if readErr != nil {
		t.Fatalf("ReadDir: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("temporary directory was not cleaned up: %v", entries)
	}
}

func TestForcedGoJPEGIgnoresTuning(t *testing.T) {
	c := Converter{JPEGEncoder: JpegEncoderGo, Tools: Toolchain{JPEGLI: "unused"}, Tuning: EncoderTuning{JPEGliChromaSubsampling: "444", JPEGliProgressiveLevel: "2"}, Options: EncoderOptions{JPEGliAQMode: "1"}}
	img := jpegliTestImage()
	want, err := EncodeJPEG(img, 90)
	if err != nil {
		t.Fatal(err)
	}
	got, warnings, err := c.encodeJPEG(t.Context(), img, 90, nil)
	if err != nil || len(warnings) != 0 || !bytes.Equal(got, want) {
		t.Fatalf("Go JPEG changed with tuning: %v %v", err, warnings)
	}
}
