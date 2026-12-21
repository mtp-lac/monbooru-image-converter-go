package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	monplug "github.com/monbooru/registry/sdk/go"
)

func losslessBox(typ string, content []byte) []byte {
	out := make([]byte, 0, 8+len(content))
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], uint32(8+len(content)))
	out = append(out, sz[:]...)
	out = append(out, typ...)
	out = append(out, content...)
	return out
}

func losslessBox64(typ string, content []byte) []byte {
	out := make([]byte, 0, 16+len(content))
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], 1)
	out = append(out, sz[:]...)
	out = append(out, typ...)
	var large [8]byte
	binary.BigEndian.PutUint64(large[:], uint64(16+len(content)))
	out = append(out, large[:]...)
	out = append(out, content...)
	return out
}

func TestJXLHasJPEGReconstruction(t *testing.T) {
	sig := losslessBox("JXL ", []byte{0x0D, 0x0A, 0x87, 0x0A})
	ftyp := losslessBox("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))
	jxlc := losslessBox("jxlc", []byte{0xFF, 0x0A, 0x00, 0x00})
	jbrd := losslessBox("jbrd", []byte{1, 2, 3, 4})

	withJbrd := append(append(append(append([]byte{}, sig...), ftyp...), jbrd...), jxlc...)
	withoutJbrd := append(append(append([]byte{}, sig...), ftyp...), jxlc...)
	extended := append(append(append(append([]byte{}, sig...), ftyp...), losslessBox64("jbrd", []byte{1, 2, 3, 4})...), jxlc...)
	// jbrd as the first box is not a valid container (first must be JXL ).
	wrongFirst := append(append(append([]byte{}, jbrd...), sig...), ftyp...)
	// A jbrd box cut off before its declared end.
	truncated := append(append(append([]byte{}, sig...), ftyp...), jbrd[:len(jbrd)-2]...)
	// A box whose extended-size header is cut off.
	truncatedHeader := append(append([]byte{}, sig...), 0, 0, 0, 1, 'j', 'b', 'r', 'd')
	// A jbrd box with size 0 runs to the end of the file.
	toEOF := append(append(append([]byte{}, sig...), ftyp...), 0, 0, 0, 0, 'j', 'b', 'r', 'd')

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{"bare codestream", []byte{0xFF, 0x0A, 0x01, 0x02, 0x03}, false},
		{"container with jbrd", withJbrd, true},
		{"container without jbrd", withoutJbrd, false},
		{"extended size jbrd", extended, true},
		{"jbrd not first box", wrongFirst, false},
		{"truncated jbrd", truncated, false},
		{"truncated extended header", truncatedHeader, false},
		{"empty", nil, false},
		{"short", []byte("JXL "), false},
		{"signature only", sig, false},
		{"jbrd box size 0 to EOF", toEOF, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := jxlHasJPEGReconstruction(tc.data); got != tc.want {
				t.Fatalf("jxlHasJPEGReconstruction = %v, want %v", got, tc.want)
			}
		})
	}

	// Malformed and arbitrary inputs never panic.
	for i := 0; i < 200; i++ {
		b := make([]byte, i)
		for j := range b {
			b[j] = byte((i*31 + j*17) & 0xff)
		}
		_ = jxlHasJPEGReconstruction(b)
	}
}

func TestReplyForResultLossless(t *testing.T) {
	reply := replyForResult(ConvertResult{
		From:     FormatJPEG,
		To:       FormatJXL,
		Width:    640,
		Height:   480,
		Lossless: true,
	})
	if reply.Message != "Losslessly converted to JPEG XL (640×480)." {
		t.Errorf("lossless message = %q", reply.Message)
	}
	if !reply.Refresh || reply.Warn {
		t.Errorf("lossless reply = %+v, want refresh without warn", reply)
	}

	reply = replyForResult(ConvertResult{
		From:     FormatJXL,
		To:       FormatJPEG,
		Width:    10,
		Height:   20,
		Lossless: true,
		Warnings: []string{"a", "b"},
	})
	if reply.Message != "Losslessly converted to JPEG (10×20). a; b" {
		t.Errorf("lossless warning message = %q", reply.Message)
	}

	reply = replyForResult(ConvertResult{
		From:     FormatPNG,
		To:       FormatWebP,
		Width:    10,
		Height:   20,
		Lossless: false,
	})
	if reply.Message != "Converted to WebP (10×20)." {
		t.Errorf("non-lossless message = %q", reply.Message)
	}
}

func losslessTestJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 100, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 40}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

// TestConvertLosslessPixelLimitSkip checks that the JPEG->JXL lossless path
// enforces the pixel limit from the JPEG's own header before any transcode is
// attempted, even when the record carried no dimensions.
func TestConvertLosslessPixelLimitSkip(t *testing.T) {
	big := losslessTestJPEG(t, 2000, 1000)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/images/1/file" {
			_, _ = w.Write(big)
			return
		}
		http.Error(w, "unexpected", http.StatusNotFound)
	}))
	defer srv.Close()

	p := monplug.New()
	p.URL = srv.URL
	c := &Converter{
		P:             p,
		TempDir:       t.TempDir(),
		MaxMegapixels: 1,
	}
	req := ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJXL,
		Info:    &ImageInfo{ID: 1, FileType: "jpeg"},
	}
	res, err := c.Convert(context.Background(), req)
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !res.Skipped {
		t.Fatalf("res = %+v, want skipped", res)
	}
	if want := PixelLimitMessage("source", 2000, 1000, 1); res.Reason != want {
		t.Errorf("Reason = %q, want %q", res.Reason, want)
	}
}

// fakeMonbooru serves one image file and captures the replaced bytes.
type fakeMonbooru struct {
	mu       sync.Mutex
	file     []byte
	posted   []byte
	replaced bool
}

func (f *fakeMonbooru) handler(t *testing.T) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/images/{id}/file", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		data := f.file
		f.mu.Unlock()
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/v1/images/{id}/file", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, err := io.ReadAll(file)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		f.mu.Lock()
		f.posted = data
		f.replaced = true
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"replaced":true}`))
	})
	return mux
}

func (f *fakeMonbooru) uploaded() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posted
}

func losslessRoundTripJPEG(t *testing.T) []byte {
	t.Helper()
	exif := SetEXIFUserComment(nil, "masterpiece\nNegative prompt: lowres\nSteps: 20")
	exif = SetEXIFASCII(exif, exifTagMake, "TestCam")
	icc, err := os.ReadFile(filepath.Join("tests", "unit", "testdata", "srgb.icc"))
	if err != nil {
		t.Fatalf("read testdata/srgb.icc: %v", err)
	}
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/">round trip 日本語</x:xmpmeta>`)
	raw, err := EncodeJPEG(metaTestImage(), 85)
	if err != nil {
		t.Fatalf("EncodeJPEG: %v", err)
	}
	out, _, err := WriteJPEGMetadata(raw, &Metadata{EXIF: exif, ICC: icc, XMP: xmp})
	if err != nil {
		t.Fatalf("WriteJPEGMetadata: %v", err)
	}
	return out
}

func newTestConverter(t *testing.T, tools Toolchain, disableLossless bool) (*Converter, *fakeMonbooru) {
	t.Helper()
	f := &fakeMonbooru{}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	p := monplug.New()
	p.URL = srv.URL
	return &Converter{
		P:                   p,
		Tools:               tools,
		TempDir:             t.TempDir(),
		MaxMegapixels:       100,
		DisableLosslessJPEG: disableLossless,
	}, f
}

// TestConvertLosslessJPEGRoundTrip drives Convert end to end through a fake
// Monbooru server: JPEG -> JXL losslessly, then JXL -> JPEG restores the exact
// original bytes.
func TestConvertLosslessJPEGRoundTrip(t *testing.T) {
	tools := localTools(t)
	if tools.DJXL == "" || (tools.CJXL == "" && tools.Jixel == "") {
		t.Skip("no JXL encoder or djxl")
	}
	original := losslessRoundTripJPEG(t)

	c, f := newTestConverter(t, tools, false)
	f.mu.Lock()
	f.file = original
	f.mu.Unlock()
	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJXL,
		Info:    &ImageInfo{ID: 1, FileType: "jpeg"},
	})
	if err != nil {
		t.Fatalf("Convert JPEG->JXL: %v", err)
	}
	if !res.Lossless || res.From != FormatJPEG || res.To != FormatJXL || res.Width != 8 || res.Height != 6 {
		t.Fatalf("JPEG->JXL result = %+v", res)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("JPEG->JXL warnings = %v, want none", res.Warnings)
	}
	jxl := f.uploaded()
	if got, ok := DetectFormat(jxl); !ok || got != FormatJXL {
		t.Fatalf("uploaded format = %q, %v, want jxl", got, ok)
	}
	if !jxlHasJPEGReconstruction(jxl) {
		t.Fatal("uploaded JXL has no jbrd box")
	}
	if reply := replyForResult(res); !strings.HasPrefix(reply.Message, "Losslessly converted to JPEG XL (8×6).") {
		t.Errorf("lossless reply = %q", reply.Message)
	}

	f.mu.Lock()
	f.file = jxl
	f.mu.Unlock()
	res, err = c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJPEG,
		Info:    &ImageInfo{ID: 1, FileType: "jxl"},
	})
	if err != nil {
		t.Fatalf("Convert JXL->JPEG: %v", err)
	}
	if !res.Lossless || res.From != FormatJXL || res.To != FormatJPEG || res.Width != 8 || res.Height != 6 {
		t.Fatalf("JXL->JPEG result = %+v", res)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("JXL->JPEG warnings = %v, want none", res.Warnings)
	}
	back := f.uploaded()
	if got, ok := DetectFormat(back); !ok || got != FormatJPEG {
		t.Fatalf("reconstructed format = %q, %v, want jpeg", got, ok)
	}
	if !bytes.Equal(original, back) {
		t.Fatalf("reconstructed JPEG differs from original: %d vs %d bytes", len(back), len(original))
	}
}

// TestConvertLosslessDisabled checks that disabling lossless JPEG re-encodes
// pixels (quality applies, no jbrd box on JPEG -> JXL).
func TestConvertLosslessDisabled(t *testing.T) {
	tools := localTools(t)
	if tools.DJXL == "" || (tools.CJXL == "" && tools.Jixel == "") {
		t.Skip("no JXL encoder or djxl")
	}
	original := losslessRoundTripJPEG(t)

	c, f := newTestConverter(t, tools, true)
	f.mu.Lock()
	f.file = original
	f.mu.Unlock()
	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJXL,
		Quality: 50,
		Info:    &ImageInfo{ID: 1, FileType: "jpeg"},
	})
	if err != nil {
		t.Fatalf("Convert JPEG->JXL: %v", err)
	}
	if res.Lossless {
		t.Fatalf("res.Lossless = true with DisableLosslessJPEG")
	}
	if got, ok := DetectFormat(f.uploaded()); !ok || got != FormatJXL {
		t.Fatalf("uploaded format = %q, %v", got, ok)
	}
	if jxlHasJPEGReconstruction(f.uploaded()) {
		t.Fatal("pixel re-encode unexpectedly has jbrd box")
	}

	// JXL without reconstruction data also runs the pixel path with no warning.
	plain, err := (&Converter{Tools: tools, TempDir: t.TempDir()}).encodeExternal(context.Background(), FormatJXL, metaTestImage(), 90, &Metadata{})
	if err != nil {
		t.Fatalf("encodeExternal: %v", err)
	}
	f.mu.Lock()
	f.file = plain
	f.mu.Unlock()
	res, err = c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJPEG,
		Quality: 80,
		Info:    &ImageInfo{ID: 1, FileType: "jxl"},
	})
	if err != nil {
		t.Fatalf("Convert JXL->JPEG: %v", err)
	}
	if res.Lossless {
		t.Fatalf("res.Lossless = true for JXL without jbrd")
	}
	if len(res.Warnings) != 0 {
		t.Errorf("JXL without jbrd warnings = %v, want none", res.Warnings)
	}
	if got, ok := DetectFormat(f.uploaded()); !ok || got != FormatJPEG {
		t.Fatalf("uploaded format = %q, %v", got, ok)
	}

	// A JXL that does carry reconstruction data is still re-encoded when
	// lossless is disabled.
	enabled, ef := newTestConverter(t, tools, false)
	ef.mu.Lock()
	ef.file = original
	ef.mu.Unlock()
	if _, err := enabled.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJXL,
		Info:    &ImageInfo{ID: 1, FileType: "jpeg"},
	}); err != nil {
		t.Fatalf("Convert JPEG->JXL (enabled): %v", err)
	}
	jxlWithJBRD := ef.uploaded()
	if !jxlHasJPEGReconstruction(jxlWithJBRD) {
		t.Fatal("enabled transcode produced no jbrd box")
	}
	f.mu.Lock()
	f.file = jxlWithJBRD
	f.mu.Unlock()
	res, err = c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJPEG,
		Quality: 80,
		Info:    &ImageInfo{ID: 1, FileType: "jxl"},
	})
	if err != nil {
		t.Fatalf("Convert JXL->JPEG (disabled): %v", err)
	}
	if res.Lossless {
		t.Fatal("disabled lossless still reconstructed the original JPEG")
	}
	if bytes.Equal(f.uploaded(), original) {
		t.Error("disabled lossless uploaded the original JPEG bytes")
	}
}

// TestConvertLosslessJPEGFallback checks that a JPEG the encoder cannot
// transcode (CMYK) falls back to the pixel path with the fallback warning.
func TestConvertLosslessJPEGFallback(t *testing.T) {
	tools := localTools(t)
	if tools.DJXL == "" || (tools.CJXL == "" && tools.Jixel == "") {
		t.Skip("no JXL encoder or djxl")
	}
	cmyk := losslessCMYKJPEG(t)
	// A CMYK ICC profile makes the pixel path add its own drop warning, so the
	// lossless fallback warning must still come first for task summaries.
	cmykICC := make([]byte, 128)
	copy(cmykICC[16:20], "CMYK")
	copy(cmykICC[36:40], "acsp")
	cmyk, _, err := WriteJPEGMetadata(cmyk, &Metadata{ICC: cmykICC})
	if err != nil {
		t.Fatalf("WriteJPEGMetadata CMYK: %v", err)
	}

	c, f := newTestConverter(t, tools, false)
	f.mu.Lock()
	f.file = cmyk
	f.mu.Unlock()
	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJXL,
		Quality: 90,
		Info:    &ImageInfo{ID: 1, FileType: "jpeg"},
	})
	if err != nil {
		t.Fatalf("Convert CMYK JPEG->JXL: %v", err)
	}
	if res.Lossless {
		t.Fatalf("CMYK JPEG transcoded losslessly, want fallback")
	}
	if len(res.Warnings) == 0 || res.Warnings[0] != losslessJPEGFallbackWarning {
		t.Errorf("warnings = %v, want first %q", res.Warnings, losslessJPEGFallbackWarning)
	}
	foundICCWarn := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "CMYK ICC profile dropped") {
			foundICCWarn = true
		}
	}
	if !foundICCWarn {
		t.Errorf("warnings = %v, want the CMYK ICC drop warning too", res.Warnings)
	}
	if got, ok := DetectFormat(f.uploaded()); !ok || got != FormatJXL {
		t.Fatalf("uploaded format = %q, %v", got, ok)
	}
}

// TestConvertLosslessReconstructionFallback checks that a JXL with a corrupt
// jbrd box falls back to the pixel path with the reconstruction warning.
func TestConvertLosslessReconstructionFallback(t *testing.T) {
	tools := localTools(t)
	if tools.DJXL == "" || (tools.CJXL == "" && tools.Jixel == "") {
		t.Skip("no JXL encoder or djxl")
	}
	original := losslessRoundTripJPEG(t)
	c, f := newTestConverter(t, tools, false)
	jxl, err := c.transcodeJPEGToJXL(context.Background(), original)
	if err != nil {
		t.Fatalf("transcodeJPEGToJXL: %v", err)
	}
	corrupt := corruptJBRD(t, jxl)
	if !jxlHasJPEGReconstruction(corrupt) {
		t.Fatal("corrupted JXL should still have a jbrd box")
	}

	f.mu.Lock()
	f.file = corrupt
	f.mu.Unlock()
	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJPEG,
		Quality: 80,
		Info:    &ImageInfo{ID: 1, FileType: "jxl"},
	})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if res.Lossless {
		t.Fatalf("corrupt jbrd reconstructed losslessly")
	}
	if len(res.Warnings) == 0 || res.Warnings[0] != losslessReconstructFallbackWarning {
		t.Errorf("warnings = %v, want first %q", res.Warnings, losslessReconstructFallbackWarning)
	}
	if got, ok := DetectFormat(f.uploaded()); !ok || got != FormatJPEG {
		t.Fatalf("uploaded format = %q, %v", got, ok)
	}
}

func corruptJBRD(t *testing.T, jxl []byte) []byte {
	t.Helper()
	out := append([]byte(nil), jxl...)
	pos := 0
	for pos+8 <= len(out) {
		size32 := binary.BigEndian.Uint32(out[pos : pos+4])
		typ := string(out[pos+4 : pos+8])
		if size32 == 1 {
			if pos+16 > len(out) {
				break
			}
			size := int(binary.BigEndian.Uint64(out[pos+8 : pos+16]))
			if typ == "jbrd" && size > 24 {
				out[pos+20] ^= 0xFF
				return out
			}
			pos += size
			continue
		}
		if size32 == 0 {
			break
		}
		size := int(size32)
		if size < 8 || pos+size > len(out) {
			break
		}
		if typ == "jbrd" && size > 12 {
			out[pos+10] ^= 0xFF
			return out
		}
		pos += size
	}
	t.Fatal("no jbrd box found to corrupt")
	return jxl
}

// losslessCMYKJPEG builds a minimal valid 8x8 baseline CMYK JPEG by hand.
// Go's encoder only writes RGB/gray JPEGs, and the reference encoders refuse
// CMYK input, which is exactly the fallback case.
func losslessCMYKJPEG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	seg := func(marker byte, payload []byte) {
		out.Write([]byte{0xFF, marker})
		var l [2]byte
		binary.BigEndian.PutUint16(l[:], uint16(len(payload)+2))
		out.Write(l[:])
		out.Write(payload)
	}
	out.Write([]byte{0xFF, 0xD8}) // SOI

	// APP14 Adobe marker: Go's JPEG decoder requires it for 4-component
	// (CMYK) JPEGs; transform 0 means no colour transform.
	adobe := []byte("Adobe")
	adobe = append(adobe, 0, 100, 0, 0, 0, 0, 0)
	seg(0xEE, adobe)

	// DQT: one 8-bit quantization table, all ones.
	dqt := make([]byte, 1+64)
	dqt[0] = 0
	for i := 1; i < len(dqt); i++ {
		dqt[i] = 1
	}
	seg(0xDB, dqt)

	// SOF0: 8-bit, 8x8, 4 components (CMYK), 1x1 sampling, table 0.
	sof := []byte{8, 0, 8, 0, 8, 4}
	for id := byte(1); id <= 4; id++ {
		sof = append(sof, id, 0x11, 0)
	}
	seg(0xC0, sof)

	// DHT: one DC code (length 2, symbol 0) and one AC code (length 2, EOB).
	counts := make([]byte, 16)
	counts[1] = 1
	seg(0xC4, append(append([]byte{0x00}, counts...), 0x00))
	seg(0xC4, append(append([]byte{0x10}, counts...), 0x00))

	// SOS: 4 components, table 0, spectral selection 0..63.
	sos := []byte{4}
	for id := byte(1); id <= 4; id++ {
		sos = append(sos, id, 0x00)
	}
	sos = append(sos, 0, 63, 0)
	seg(0xDA, sos)

	// Four all-zero blocks: DC diff 0 (bits 00) + EOB (bits 00) = 0x00 per two
	// blocks; no 0xFF bytes so no stuffing is needed.
	out.Write([]byte{0x00, 0x00})
	out.Write([]byte{0xFF, 0xD9}) // EOI
	return out.Bytes()
}

func TestPluginConverterLosslessWiring(t *testing.T) {
	for _, lossless := range []bool{true, false} {
		p := &plugin{Plugin: monplug.New()}
		p.state.Store(&runtimeState{cfg: Config{LosslessJPEG: lossless}})
		if got := p.converter().DisableLosslessJPEG; got == lossless {
			t.Errorf("LosslessJPEG=%v -> DisableLosslessJPEG=%v, want %v", lossless, got, !lossless)
		}
	}
}

// TestConvertLosslessResizeUsesPixelPath checks that a resize request bypasses
// both lossless directions and re-encodes pixels at the requested size.
func TestConvertLosslessResizeUsesPixelPath(t *testing.T) {
	tools := localTools(t)
	if tools.DJXL == "" || (tools.CJXL == "" && tools.Jixel == "") {
		t.Skip("no JXL encoder or djxl")
	}
	original := losslessRoundTripJPEG(t)
	c, f := newTestConverter(t, tools, false)
	f.mu.Lock()
	f.file = original
	f.mu.Unlock()

	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery:   "g",
		ImageID:   1,
		Target:    FormatJXL,
		Quality:   90,
		Width:     4,
		LockRatio: true,
		Info:      &ImageInfo{ID: 1, FileType: "jpeg"},
	})
	if err != nil {
		t.Fatalf("Convert resized JPEG->JXL: %v", err)
	}
	if res.Lossless || res.Width != 4 || res.Height != 3 {
		t.Fatalf("resized JPEG->JXL result = %+v, want 4x3 non-lossless", res)
	}
	jxl := f.uploaded()
	if jxlHasJPEGReconstruction(jxl) {
		t.Fatal("resized JPEG->JXL unexpectedly has jbrd box")
	}

	f.mu.Lock()
	f.file = jxl
	f.mu.Unlock()
	res, err = c.Convert(context.Background(), ConvertRequest{
		Gallery:   "g",
		ImageID:   1,
		Target:    FormatJPEG,
		Quality:   80,
		Width:     4,
		LockRatio: true,
		Info:      &ImageInfo{ID: 1, FileType: "jxl"},
	})
	if err != nil {
		t.Fatalf("Convert resized JXL->JPEG: %v", err)
	}
	if res.Lossless || res.Width != 4 || res.Height != 3 {
		t.Fatalf("resized JXL->JPEG result = %+v, want 4x3 non-lossless", res)
	}
	if bytes.Equal(f.uploaded(), original) {
		t.Fatal("resized JXL->JPEG restored the original bytes")
	}
}

// TestConvertLosslessReconstructionPixelLimitSkip checks that the JXL->JPEG
// lossless path enforces the pixel limit on the reconstructed dimensions.
func TestConvertLosslessReconstructionPixelLimitSkip(t *testing.T) {
	tools := localTools(t)
	if tools.DJXL == "" || (tools.CJXL == "" && tools.Jixel == "") {
		t.Skip("no JXL encoder or djxl")
	}
	original := losslessTestJPEG(t, 1200, 1000)
	c, f := newTestConverter(t, tools, false)
	jxl, err := c.transcodeJPEGToJXL(context.Background(), original)
	if err != nil {
		t.Fatalf("transcodeJPEGToJXL: %v", err)
	}
	f.mu.Lock()
	f.file = jxl
	f.mu.Unlock()
	c.MaxMegapixels = 1

	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery: "g",
		ImageID: 1,
		Target:  FormatJPEG,
		Quality: 80,
		Info:    &ImageInfo{ID: 1, FileType: "jxl"},
	})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if !res.Skipped || res.Reason != PixelLimitMessage("source", 1200, 1000, 1) {
		t.Fatalf("res = %+v, want source pixel-limit skip", res)
	}
	if f.uploaded() != nil {
		t.Fatal("oversized reconstruction uploaded a file")
	}
}
