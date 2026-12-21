package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/gen2brain/webp"
)

func metaTestImage() image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 6))
	for y := 0; y < 6; y++ {
		for x := 0; x < 8; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 30), G: uint8(y * 40), B: 100, A: 255})
		}
	}
	return img
}

func metaTestPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, metaTestImage()); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func metaTestJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, metaTestImage(), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func metaTestWebP(t *testing.T, lossless bool) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := webp.Encode(&buf, metaTestImage(), webp.Options{Lossless: lossless, Quality: 80}); err != nil {
		t.Fatalf("webp.Encode: %v", err)
	}
	return buf.Bytes()
}

func metaTestConcat(parts ...[]byte) []byte {
	total := 0
	for _, p := range parts {
		total += len(p)
	}
	out := make([]byte, 0, total)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func metaTestBox(typ string, content []byte) []byte {
	out := make([]byte, 0, 8+len(content))
	var sz [4]byte
	binary.BigEndian.PutUint32(sz[:], uint32(8+len(content)))
	out = append(out, sz[:]...)
	out = append(out, typ...)
	out = append(out, content...)
	return out
}

func metaTestU16(v uint16) []byte {
	var b [2]byte
	binary.BigEndian.PutUint16(b[:], v)
	return b[:]
}

func metaTestU32(v uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return b[:]
}

func metaTestHasWarning(warnings []string, want string) bool {
	for _, w := range warnings {
		if w == want {
			return true
		}
	}
	return false
}

func metaTestCountPNGChunks(t *testing.T, data []byte, typ string) int {
	t.Helper()
	chunks, err := parsePNGChunks(data)
	if err != nil {
		t.Fatalf("parsePNGChunks: %v", err)
	}
	n := 0
	for _, c := range chunks {
		if c.typ == typ {
			n++
		}
	}
	return n
}

func TestPNGMetadataRoundTrip(t *testing.T) {
	pngData := metaTestPNG(t)
	exif := SetEXIFUserComment(nil, "masterpiece, 日本語\nNegative prompt: lowres\nSteps: 20")
	exif = SetEXIFASCII(exif, exifTagModel, `prompt:{"1":{"class_type":"CLIPTextEncode"}}`)
	exif = SetEXIFASCII(exif, exifTagMake, `workflow:{"nodes":[]}`)
	icc := append([]byte("fake-icc-profile-\x00\x01\x02\x03"), bytes.Repeat([]byte("i"), 300)...)
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/">café 日本語</x:xmpmeta>`)
	meta := &Metadata{
		EXIF: exif,
		ICC:  icc,
		XMP:  xmp,
		Texts: map[string]string{
			metaKeyParameters: "masterpiece, 日本語\nNegative prompt: lowres\nSteps: 20",
			metaKeyPrompt:     `{"1": {"class_type": "CLIPTextEncode"}}`,
			metaKeyWorkflow:   `{"nodes": [], "日本語": true}`,
			"unicode":         "こんにちは 🎨",
			"latin1":          "café",
			"Comment":         "hello",
			"":                "invalid keyword ignored",
			metaKeyXMP:        "must not become a regular text chunk",
		},
	}

	out, warns, err := WriteMetadata(FormatPNG, pngData, meta)
	if err != nil {
		t.Fatalf("WriteMetadata(PNG): %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	if _, err := png.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("output PNG does not decode: %v", err)
	}
	if metaTestCountPNGChunks(t, out, "iCCP") != 1 || metaTestCountPNGChunks(t, out, "eXIf") != 1 {
		t.Fatalf("expected exactly one iCCP and one eXIf chunk")
	}

	got := ExtractMetadata(FormatPNG, out)
	if !bytes.Equal(got.EXIF, exif) {
		t.Fatalf("EXIF mismatch (%d vs %d bytes)", len(got.EXIF), len(exif))
	}
	if !bytes.Equal(got.ICC, icc) {
		t.Fatalf("ICC mismatch (%d vs %d bytes)", len(got.ICC), len(icc))
	}
	if !bytes.Equal(got.XMP, xmp) {
		t.Fatalf("XMP mismatch: got %q want %q", got.XMP, xmp)
	}
	for k, want := range meta.Texts {
		if k == "" || k == metaKeyXMP {
			continue
		}
		if got.Texts[k] != want {
			t.Fatalf("Texts[%q] = %q, want %q", k, got.Texts[k], want)
		}
	}
	if _, exists := got.Texts[""]; exists {
		t.Fatalf("empty keyword should have been skipped")
	}
	if _, exists := got.Texts[metaKeyXMP]; exists {
		t.Fatalf("XMP keyword leaked into Texts")
	}

	// Rewriting a PNG that already has metadata replaces rather than duplicates.
	meta2 := &Metadata{
		ICC:   []byte("second icc"),
		XMP:   []byte("<xmp>second</xmp>"),
		Texts: map[string]string{metaKeyParameters: "second params"},
	}
	out2, _, err := WriteMetadata(FormatPNG, out, meta2)
	if err != nil {
		t.Fatalf("second WriteMetadata(PNG): %v", err)
	}
	if metaTestCountPNGChunks(t, out2, "iCCP") != 1 {
		t.Fatalf("iCCP duplicated")
	}
	if metaTestCountPNGChunks(t, out2, "eXIf") != 0 {
		t.Fatalf("old eXIf not removed")
	}
	if metaTestCountPNGChunks(t, out2, "tEXt") != 1 {
		t.Fatalf("expected one tEXt chunk, got %d", metaTestCountPNGChunks(t, out2, "tEXt"))
	}
	got2 := ReadPNGMetadata(out2)
	if !bytes.Equal(got2.ICC, meta2.ICC) || !bytes.Equal(got2.XMP, meta2.XMP) || got2.Texts[metaKeyParameters] != "second params" {
		t.Fatalf("second round-trip mismatch: %+v", got2)
	}

	if _, _, err := WritePNGMetadata([]byte("not a png"), meta); err == nil {
		t.Fatalf("expected error for invalid PNG data")
	}
}

func TestJPEGMetadataRoundTrip(t *testing.T) {
	jpgData := metaTestJPEG(t)
	exif := SetEXIFUserComment(nil, "jpeg recipe\nSteps: 30, Sampler: Euler")
	exif = SetEXIFASCII(exif, exifTagModel, "prompt:jpeg-comfy")
	exif = SetEXIFASCII(exif, exifTagMake, "workflow:jpeg-wf")
	icc := make([]byte, 70000)
	for i := range icc {
		icc[i] = byte(i * 7)
	}
	xmp := []byte(`<x:xmpmeta>jpeg xmp</x:xmpmeta>`)
	iptc := []byte("8BIM\x04\x04\x00\x00\x00\x00\x00\x00jpeg iptc payload")
	meta := &Metadata{EXIF: exif, ICC: icc, XMP: xmp, IPTC: iptc}

	out, warns, err := WriteMetadata(FormatJPEG, jpgData, meta)
	if err != nil {
		t.Fatalf("WriteMetadata(JPEG): %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings: %v", warns)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("output JPEG does not decode: %v", err)
	}

	got := ExtractMetadata(FormatJPEG, out)
	if !bytes.Equal(got.EXIF, exif) {
		t.Fatalf("EXIF mismatch: got %d bytes want %d", len(got.EXIF), len(exif))
	}
	if !bytes.Equal(got.ICC, icc) {
		t.Fatalf("ICC mismatch: got %d bytes want %d", len(got.ICC), len(icc))
	}
	if !bytes.Equal(got.XMP, xmp) {
		t.Fatalf("XMP mismatch: %q", got.XMP)
	}
	if !bytes.Equal(got.IPTC, iptc) {
		t.Fatalf("IPTC mismatch: %q", got.IPTC)
	}
	if got.A1111Text() != "jpeg recipe\nSteps: 30, Sampler: Euler" {
		t.Fatalf("A1111Text = %q", got.A1111Text())
	}
	if got.ComfyPromptText() != "jpeg-comfy" {
		t.Fatalf("ComfyPromptText = %q", got.ComfyPromptText())
	}
	if got.ComfyWorkflowText() != "jpeg-wf" {
		t.Fatalf("ComfyWorkflowText = %q", got.ComfyWorkflowText())
	}
	if got.Texts == nil {
		t.Fatalf("Texts map nil")
	}

	if _, _, err := WriteJPEGMetadata([]byte("not a jpeg"), meta); err == nil {
		t.Fatalf("expected error for invalid JPEG data")
	}
}

func TestJPEGMetadataSizeLimits(t *testing.T) {
	jpgData := metaTestJPEG(t)

	// Oversized Make/Model are stripped so the rest of the EXIF still fits.
	exif := SetEXIFASCII(nil, exifTagMake, "workflow:"+strings.Repeat("w", 70000))
	exif = SetEXIFASCII(exif, exifTagModel, "prompt:"+strings.Repeat("p", 70000))
	exif = SetEXIFUserComment(exif, "keep me\nSteps: 10")
	out, warns, err := WriteMetadata(FormatJPEG, jpgData, &Metadata{EXIF: exif})
	if err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if len(warns) != 0 {
		t.Fatalf("unexpected warnings when stripping fits: %v", warns)
	}
	got := ReadJPEGMetadata(out)
	if len(got.EXIF) == 0 {
		t.Fatalf("EXIF dropped even though stripping Make/Model should fit")
	}
	if EXIFASCII(got.EXIF, exifTagMake) != "" || EXIFASCII(got.EXIF, exifTagModel) != "" {
		t.Fatalf("Make/Model should be stripped")
	}
	if EXIFUserComment(got.EXIF) != "keep me\nSteps: 10" {
		t.Fatalf("UserComment lost: %q", EXIFUserComment(got.EXIF))
	}
	// Decoding still works.
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("output JPEG does not decode: %v", err)
	}

	// Oversized XMP and IPTC are dropped with warnings.
	_, warns, err = WriteMetadata(FormatJPEG, jpgData, &Metadata{
		XMP:  bytes.Repeat([]byte("x"), 70000),
		IPTC: bytes.Repeat([]byte("i"), 70000),
	})
	if err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if !metaTestHasWarning(warns, "XMP too large for JPEG; dropped") {
		t.Fatalf("missing XMP warning: %v", warns)
	}
	if !metaTestHasWarning(warns, "IPTC too large for JPEG; dropped") {
		t.Fatalf("missing IPTC warning: %v", warns)
	}

	// Oversized ICC (>255 chunks) is dropped with a warning.
	_, warns, err = WriteMetadata(FormatJPEG, jpgData, &Metadata{ICC: make([]byte, 255*65519+1)})
	if err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if !metaTestHasWarning(warns, "ICC profile too large for JPEG; dropped") {
		t.Fatalf("missing ICC warning: %v", warns)
	}

	// Oversized un-strippable EXIF is dropped with a warning.
	hugeExif := SetEXIFUserComment(nil, strings.Repeat("a", 70000))
	out, warns, err = WriteMetadata(FormatJPEG, jpgData, &Metadata{EXIF: hugeExif})
	if err != nil {
		t.Fatalf("WriteMetadata: %v", err)
	}
	if !metaTestHasWarning(warns, "EXIF too large for JPEG; dropped") {
		t.Fatalf("missing EXIF warning: %v", warns)
	}
	if got := ReadJPEGMetadata(out); len(got.EXIF) != 0 {
		t.Fatalf("oversized EXIF should have been dropped, got %d bytes", len(got.EXIF))
	}
}

func TestWebPMetadataRoundTrip(t *testing.T) {
	exif := SetEXIFUserComment(nil, "webp recipe")
	exif = SetEXIFASCII(exif, exifTagModel, "prompt:webp-prompt")
	exif = SetEXIFASCII(exif, exifTagMake, "workflow:webp-workflow")
	icc := []byte("webp-icc-profile-payload-1234567890")
	xmp := []byte("<x:xmpmeta>webp</x:xmpmeta>")
	meta := &Metadata{EXIF: exif, ICC: icc, XMP: xmp}

	for _, lossless := range []bool{false, true} {
		webpData := metaTestWebP(t, lossless)
		out, warns, err := WriteMetadata(FormatWebP, webpData, meta)
		if err != nil {
			t.Fatalf("WriteMetadata(WebP lossless=%v): %v", lossless, err)
		}
		if len(warns) != 0 {
			t.Fatalf("unexpected warnings: %v", warns)
		}
		got := ExtractMetadata(FormatWebP, out)
		if !bytes.Equal(got.EXIF, exif) {
			t.Fatalf("EXIF mismatch (lossless=%v)", lossless)
		}
		if !bytes.Equal(got.ICC, icc) {
			t.Fatalf("ICC mismatch (lossless=%v)", lossless)
		}
		if !bytes.Equal(got.XMP, xmp) {
			t.Fatalf("XMP mismatch (lossless=%v)", lossless)
		}
		// VP8X flags: ICC|EXIF|XMP.
		if flags := metaTestWebPVP8XFlags(t, out); flags != 0x2C {
			t.Fatalf("VP8X flags = %#x, want 0x2C", flags)
		}
		img, err := webp.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("output WebP does not decode: %v", err)
		}
		if img.Bounds().Dx() != 8 || img.Bounds().Dy() != 6 {
			t.Fatalf("decoded bounds = %v", img.Bounds())
		}
		// Re-embedding into an extended WebP keeps working.
		out2, warns2, err := WriteMetadata(FormatWebP, out, meta)
		if err != nil || len(warns2) != 0 {
			t.Fatalf("second WriteMetadata(WebP): %v %v", err, warns2)
		}
		got2 := ReadWebPMetadata(out2)
		if !bytes.Equal(got2.EXIF, exif) || !bytes.Equal(got2.ICC, icc) || !bytes.Equal(got2.XMP, xmp) {
			t.Fatalf("second WebP round-trip mismatch")
		}
	}

	// No metadata: input returned unchanged.
	webpData := metaTestWebP(t, true)
	same, warns, err := WriteMetadata(FormatWebP, webpData, &Metadata{})
	if err != nil || len(warns) != 0 || !bytes.Equal(same, webpData) {
		t.Fatalf("empty metadata should return WebP unchanged")
	}
	same, warns, err = WriteMetadata(FormatWebP, webpData, nil)
	if err != nil || len(warns) != 0 || !bytes.Equal(same, webpData) {
		t.Fatalf("nil metadata should return WebP unchanged")
	}
	if _, _, err := WriteWebPMetadata([]byte("not a webp"), meta); err == nil {
		t.Fatalf("expected error for invalid WebP data")
	}
}

func metaTestWebPVP8XFlags(t *testing.T, data []byte) byte {
	t.Helper()
	pos := 12
	for pos+8 <= len(data) {
		fourcc := string(data[pos : pos+4])
		size := int(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		if pos+8+size > len(data) {
			break
		}
		payload := data[pos+8 : pos+8+size]
		if fourcc == "VP8X" && len(payload) >= 1 {
			return payload[0]
		}
		pos += 8 + size
		if size%2 == 1 {
			pos++
		}
	}
	t.Fatalf("VP8X chunk not found")
	return 0
}

func TestJXLMetadataReader(t *testing.T) {
	exifRaw := SetEXIFUserComment(nil, "jxl exif comment")
	exifRaw = SetEXIFASCII(exifRaw, exifTagModel, "prompt:jxl")
	xmp := []byte(`<x:xmpmeta>jxl</x:xmpmeta>`)
	sig := metaTestBox("JXL ", []byte{0x0D, 0x0A, 0x87, 0x0A})
	ftyp := metaTestBox("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))
	jxlc := metaTestBox("jxlc", []byte{0xFF, 0x0A, 0x00, 0x00})

	// Exif box with a 4-byte offset followed by padding.
	padding := []byte{0xAA, 0xBB, 0xCC, 0xDD}
	exifContent := metaTestConcat(metaTestU32(uint32(len(padding))), padding, exifRaw)
	container := metaTestConcat(sig, ftyp, metaTestBox("Exif", exifContent), metaTestBox("xml ", xmp), jxlc)
	got := ReadJXLMetadata(container)
	if !bytes.Equal(got.EXIF, exifRaw) {
		t.Fatalf("JXL EXIF mismatch: %q", got.EXIF)
	}
	if !bytes.Equal(got.XMP, xmp) {
		t.Fatalf("JXL XMP mismatch: %q", got.XMP)
	}

	// Offset zero, with an Exif\0\0 prefix to strip.
	exifContent = metaTestConcat(metaTestU32(0), []byte("Exif\x00\x00"), exifRaw)
	container = metaTestConcat(sig, ftyp, metaTestBox("Exif", exifContent), metaTestBox("xml ", xmp))
	got = ReadJXLMetadata(container)
	if !bytes.Equal(got.EXIF, exifRaw) {
		t.Fatalf("JXL EXIF (prefix strip) mismatch: %q", got.EXIF)
	}

	// Out-of-bounds offset falls back to payload at offset 4.
	exifContent = metaTestConcat(metaTestU32(99999), exifRaw)
	container = metaTestConcat(sig, ftyp, metaTestBox("Exif", exifContent))
	got = ReadJXLMetadata(container)
	if !bytes.Equal(got.EXIF, exifRaw) {
		t.Fatalf("JXL EXIF (offset fallback) mismatch: %q", got.EXIF)
	}

	// 64-bit box size (size==1) with largesize.
	large := make([]byte, 0, 16+len(xmp))
	large = append(large, metaTestU32(1)...)
	large = append(large, "xml "...)
	large = append(large, metaTestU32(0)...)
	large = append(large, metaTestU32(uint32(16+len(xmp)))...)
	large = append(large, xmp...)
	container = metaTestConcat(sig, ftyp, large)
	got = ReadJXLMetadata(container)
	if !bytes.Equal(got.XMP, xmp) {
		t.Fatalf("JXL 64-bit box XMP mismatch: %q", got.XMP)
	}

	// Bare codestream yields empty metadata.
	got = ReadJXLMetadata([]byte{0xFF, 0x0A, 0x01, 0x02, 0x03})
	if len(got.EXIF) != 0 || len(got.XMP) != 0 || got.Texts == nil {
		t.Fatalf("bare codestream metadata = %+v", got)
	}

	// Malformed inputs never panic.
	inputs := [][]byte{
		nil,
		[]byte("JXL "),
		container[:len(container)-3],
		metaTestConcat(metaTestU32(12), []byte("JXL "), []byte{0x0D, 0x0A, 0x87, 0x0A}, metaTestU32(1000), []byte("xml "), []byte("short")),
	}
	rng := rand.New(rand.NewSource(7))
	for i := 0; i < 100; i++ {
		b := make([]byte, rng.Intn(80))
		rng.Read(b)
		inputs = append(inputs, b)
	}
	for _, in := range inputs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("ReadJXLMetadata panicked on %d bytes: %v", len(in), r)
				}
			}()
			m := ReadJXLMetadata(in)
			if m == nil || m.Texts == nil {
				t.Fatalf("ReadJXLMetadata returned nil or nil Texts")
			}
		}()
	}
}

func metaTestBrotli(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := brotli.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatalf("brotli write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("brotli close: %v", err)
	}
	return buf.Bytes()
}

func metaTestBrobBox(t *testing.T, inner string, payload []byte) []byte {
	t.Helper()
	return metaTestBox("brob", metaTestConcat([]byte(inner), metaTestBrotli(t, payload)))
}

func TestJXLMetadataBrotli(t *testing.T) {
	exifRaw := SetEXIFUserComment(nil, "jxl brotli exif comment")
	exifRaw = SetEXIFASCII(exifRaw, exifTagModel, "prompt:jxl-brotli")
	xmp := []byte(`<x:xmpmeta>jxl brotli xmp</x:xmpmeta>`)
	sig := metaTestBox("JXL ", []byte{0x0D, 0x0A, 0x87, 0x0A})
	ftyp := metaTestBox("ftyp", []byte("jxl \x00\x00\x00\x00jxl "))
	jxlc := metaTestBox("jxlc", []byte{0xFF, 0x0A, 0x00, 0x00})

	// brob-wrapped Exif with a 4-byte offset and an Exif\0\0 prefix.
	exifContent := metaTestConcat(metaTestU32(0), []byte("Exif\x00\x00"), exifRaw)
	container := metaTestConcat(
		sig, ftyp,
		metaTestBrobBox(t, "Exif", exifContent),
		metaTestBrobBox(t, "xml ", xmp),
		jxlc,
	)
	got := ReadJXLMetadata(container)
	if !bytes.Equal(got.EXIF, exifRaw) {
		t.Fatalf("JXL brob EXIF mismatch: %q", got.EXIF)
	}
	if !bytes.Equal(got.XMP, xmp) {
		t.Fatalf("JXL brob XMP mismatch: %q", got.XMP)
	}

	// brob-wrapped Exif with padding and a nonzero offset.
	padding := []byte{0xAA, 0xBB}
	exifContent = metaTestConcat(metaTestU32(uint32(len(padding))), padding, exifRaw)
	container = metaTestConcat(sig, ftyp, metaTestBrobBox(t, "Exif", exifContent))
	got = ReadJXLMetadata(container)
	if !bytes.Equal(got.EXIF, exifRaw) {
		t.Fatalf("JXL brob EXIF (offset) mismatch: %q", got.EXIF)
	}

	// Malformed brob boxes, unknown inner types and truncated streams are
	// ignored silently.
	compressedXMP := metaTestBrotli(t, xmp)
	badBoxes := [][]byte{
		metaTestBox("brob", []byte{0x01, 0x02}),
		metaTestBox("brob", []byte("xml ")),
		metaTestBox("brob", append([]byte("xml "), 0xFF, 0xFF, 0xFF, 0xFF)),
		metaTestBox("brob", append([]byte("xml "), compressedXMP[:len(compressedXMP)/2]...)),
		metaTestBox("brob", append([]byte("junk"), compressedXMP...)),
		metaTestBox("brob", append([]byte("Exif"), 0xFF, 0xFF, 0xFF, 0xFF)),
	}
	for i, bad := range badBoxes {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("ReadJXLMetadata panicked on bad brob %d: %v", i, r)
				}
			}()
			m := ReadJXLMetadata(metaTestConcat(sig, ftyp, bad, jxlc))
			if len(m.EXIF) != 0 || len(m.XMP) != 0 {
				t.Fatalf("bad brob %d should be ignored, got EXIF=%d XMP=%d", i, len(m.EXIF), len(m.XMP))
			}
		}()
	}
}

func metaTestInfeV2(id uint16, typ, name, contentType string) []byte {
	var c []byte
	c = append(c, 2, 0, 0, 0) // version 2, flags
	c = append(c, metaTestU16(id)...)
	c = append(c, metaTestU16(0)...) // item_protection_index
	c = append(c, typ...)
	c = append(c, name...)
	c = append(c, 0)
	if typ == "mime" {
		c = append(c, contentType...)
		c = append(c, 0, 0) // content_type NUL, empty content_encoding
	}
	return metaTestBox("infe", c)
}

func metaTestIlocV0(exifOff, xmpOff uint32, exifLen, xmpLen int) []byte {
	var c []byte
	c = append(c, 0, 0, 0, 0) // version 0, flags
	c = append(c, 0x44, 0x00) // offset/length sizes 4, base 0
	c = append(c, 0, 2)       // item_count
	// item 1: Exif
	c = append(c, metaTestU16(1)...)
	c = append(c, metaTestU16(0)...) // data_reference_index
	c = append(c, metaTestU16(1)...) // extent_count
	c = append(c, metaTestU32(exifOff)...)
	c = append(c, metaTestU32(uint32(exifLen))...)
	// item 2: XMP
	c = append(c, metaTestU16(2)...)
	c = append(c, metaTestU16(0)...)
	c = append(c, metaTestU16(1)...)
	c = append(c, metaTestU32(xmpOff)...)
	c = append(c, metaTestU32(uint32(xmpLen))...)
	return metaTestBox("iloc", c)
}

func metaTestIlocV1Idat(exifOff, xmpOff uint32, exifLen, xmpLen int) []byte {
	var c []byte
	c = append(c, 1, 0, 0, 0) // version 1, flags
	c = append(c, 0x44, 0x00) // offset/length sizes 4, base 0, index 0
	c = append(c, 0, 2)       // item_count
	// item 1: Exif, construction_method 1 (idat)
	c = append(c, metaTestU16(1)...)
	c = append(c, metaTestU16(1)...) // construction_method
	c = append(c, metaTestU16(0)...) // data_reference_index
	c = append(c, metaTestU16(1)...) // extent_count
	c = append(c, metaTestU32(exifOff)...)
	c = append(c, metaTestU32(uint32(exifLen))...)
	// item 2: XMP, construction_method 1 (idat)
	c = append(c, metaTestU16(2)...)
	c = append(c, metaTestU16(1)...)
	c = append(c, metaTestU16(0)...)
	c = append(c, metaTestU16(1)...)
	c = append(c, metaTestU32(xmpOff)...)
	c = append(c, metaTestU32(uint32(xmpLen))...)
	return metaTestBox("iloc", c)
}

func TestAVIFMetadataSynthetic(t *testing.T) {
	exifRaw := SetEXIFUserComment(nil, "avif exif comment")
	exifRaw = SetEXIFASCII(exifRaw, exifTagModel, "prompt:avif")
	xmp := []byte(`<x:xmpmeta>avif</x:xmpmeta>`)
	icc := []byte("avif-icc-profile-payload-xyz")
	exifPayload := metaTestConcat(metaTestU32(0), exifRaw)
	xmpPayload := xmp

	ftyp := metaTestBox("ftyp", []byte("avif\x00\x00\x00\x00mif1"))
	hdlr := metaTestBox("hdlr", []byte{0, 0, 0, 0, 0, 0, 0, 0, 'p', 'i', 'c', 't', 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	iinf := metaTestBox("iinf", metaTestConcat(
		[]byte{0, 0, 0, 0, 0, 2},
		metaTestInfeV2(1, "Exif", "Exif", ""),
		metaTestInfeV2(2, "mime", "XMP", "application/rdf+xml"),
	))
	iprp := metaTestBox("iprp", metaTestBox("ipco", metaTestBox("colr", metaTestConcat([]byte("prof"), icc))))

	buildMeta := func(exifOff, xmpOff uint32) []byte {
		children := metaTestConcat(
			hdlr,
			iinf,
			metaTestIlocV0(exifOff, xmpOff, len(exifPayload), len(xmpPayload)),
			iprp,
		)
		return metaTestBox("meta", metaTestConcat([]byte{0, 0, 0, 0}, children))
	}
	mdat := metaTestBox("mdat", metaTestConcat(exifPayload, xmpPayload))
	dummyMeta := buildMeta(0, 0)
	absExif := len(ftyp) + len(dummyMeta) + 8
	absXMP := absExif + len(exifPayload)
	metaBox := buildMeta(uint32(absExif), uint32(absXMP))
	if len(metaBox) != len(dummyMeta) {
		t.Fatalf("meta box size depends on offsets (%d vs %d)", len(metaBox), len(dummyMeta))
	}
	file := metaTestConcat(ftyp, metaBox, mdat)
	got := ReadAVIFMetadata(file)
	if !bytes.Equal(got.EXIF, exifRaw) {
		t.Fatalf("AVIF EXIF mismatch: got %q (%d bytes) want %d bytes", got.EXIF, len(got.EXIF), len(exifRaw))
	}
	if !bytes.Equal(got.XMP, xmp) {
		t.Fatalf("AVIF XMP mismatch: %q", got.XMP)
	}
	if !bytes.Equal(got.ICC, icc) {
		t.Fatalf("AVIF ICC mismatch: %q", got.ICC)
	}
	if got.Texts == nil {
		t.Fatalf("Texts map nil")
	}

	// Variant using construction_method 1 (idat inside meta).
	buildMetaIdat := func(exifOff, xmpOff uint32) []byte {
		children := metaTestConcat(
			hdlr,
			iinf,
			metaTestIlocV1Idat(exifOff, xmpOff, len(exifPayload), len(xmpPayload)),
			metaTestBox("idat", metaTestConcat(exifPayload, xmpPayload)),
			iprp,
		)
		return metaTestBox("meta", metaTestConcat([]byte{0, 0, 0, 0}, children))
	}
	// Extent offsets in construction_method 1 are relative to idat's content.
	fileIdat := metaTestConcat(ftyp, buildMetaIdat(0, uint32(len(exifPayload))))
	gotIdat := ReadAVIFMetadata(fileIdat)
	if !bytes.Equal(gotIdat.EXIF, exifRaw) {
		t.Fatalf("AVIF idat EXIF mismatch: %q", gotIdat.EXIF)
	}
	if !bytes.Equal(gotIdat.XMP, xmp) {
		t.Fatalf("AVIF idat XMP mismatch: %q", gotIdat.XMP)
	}

	// Malformed AVIF inputs never panic and return non-nil metadata.
	inputs := [][]byte{
		nil,
		[]byte("avif"),
		file[:len(file)/2],
		metaTestBox("meta", []byte{0, 0, 0, 0}),
		metaTestBox("meta", []byte{0, 0, 0, 0, 0, 0, 0, 1, 'i', 'l', 'o', 'c'}),
		metaTestBox("meta", []byte{0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF, 'i', 'l', 'o', 'c'}),
	}
	rng := rand.New(rand.NewSource(11))
	for i := 0; i < 100; i++ {
		n := rng.Intn(120)
		b := make([]byte, n)
		rng.Read(b)
		inputs = append(inputs, b)
	}
	for _, in := range inputs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("ReadAVIFMetadata panicked on %d bytes: %v", len(in), r)
				}
			}()
			m := ReadAVIFMetadata(in)
			if m == nil || m.Texts == nil {
				t.Fatalf("ReadAVIFMetadata returned nil or nil Texts")
			}
		}()
	}
}

func TestAVIFMetadataNclx(t *testing.T) {
	ftyp := metaTestBox("ftyp", []byte("avif\x00\x00\x00\x00mif1"))
	nclx := metaTestConcat(
		[]byte("nclx"),
		metaTestU16(9),  // BT.2020 primaries
		metaTestU16(16), // PQ transfer
		metaTestU16(9),  // BT.2020 matrix
		[]byte{0x80},    // full range
	)
	iprp := metaTestBox("iprp", metaTestBox("ipco", metaTestBox("colr", nclx)))
	metaBox := metaTestBox("meta", metaTestConcat([]byte{0, 0, 0, 0}, iprp))
	got := ReadAVIFMetadata(metaTestConcat(ftyp, metaBox))
	if got.CICP == nil {
		t.Fatalf("CICP not parsed")
	}
	want := CICP{Primaries: 9, Transfer: 16, Matrix: 9, FullRange: true}
	if *got.CICP != want {
		t.Fatalf("CICP = %+v, want %+v", *got.CICP, want)
	}

	// Limited range and sRGB values.
	nclx = metaTestConcat(
		[]byte("nclx"),
		metaTestU16(1),
		metaTestU16(13),
		metaTestU16(1),
		[]byte{0x00},
	)
	iprp = metaTestBox("iprp", metaTestBox("ipco", metaTestBox("colr", nclx)))
	metaBox = metaTestBox("meta", metaTestConcat([]byte{0, 0, 0, 0}, iprp))
	got = ReadAVIFMetadata(metaTestConcat(ftyp, metaBox))
	if got.CICP == nil {
		t.Fatalf("sRGB CICP not parsed")
	}
	want = CICP{Primaries: 1, Transfer: 13, Matrix: 1, FullRange: false}
	if *got.CICP != want {
		t.Fatalf("CICP = %+v, want %+v", *got.CICP, want)
	}

	// A truncated nclx box is ignored.
	iprp = metaTestBox("iprp", metaTestBox("ipco", metaTestBox("colr", []byte("nclx\x00\x01\x00\x02"))))
	metaBox = metaTestBox("meta", metaTestConcat([]byte{0, 0, 0, 0}, iprp))
	got = ReadAVIFMetadata(metaTestConcat(ftyp, metaBox))
	if got.CICP != nil {
		t.Fatalf("truncated nclx produced CICP: %+v", *got.CICP)
	}
}

func TestCheckColorPolicy(t *testing.T) {
	icc := []byte("some-icc")
	rgbICC := metaTestICC("RGB ")
	cmykICC := metaTestICC("CMYK")
	cases := []struct {
		name       string
		format     Format
		meta       *Metadata
		wantOK     bool
		wantReason string
	}{
		{
			name:       "AVIF non-sRGB without ICC rejected",
			format:     FormatAVIF,
			meta:       &Metadata{CICP: &CICP{Primaries: 9, Transfer: 16, Matrix: 9}},
			wantOK:     false,
			wantReason: "AVIF color tags (primaries 9, transfer 16) are not sRGB and no ICC profile is embedded",
		},
		{
			name:   "AVIF sRGB accepted",
			format: FormatAVIF,
			meta:   &Metadata{CICP: &CICP{Primaries: 1, Transfer: 13, Matrix: 1}},
			wantOK: true,
		},
		{
			name:   "AVIF unspecified accepted",
			format: FormatAVIF,
			meta:   &Metadata{CICP: &CICP{Primaries: 2, Transfer: 2, Matrix: 2}},
			wantOK: true,
		},
		{
			name:   "AVIF BT.601 transfer accepted",
			format: FormatAVIF,
			meta:   &Metadata{CICP: &CICP{Primaries: 1, Transfer: 6}},
			wantOK: true,
		},
		{
			name:   "AVIF non-sRGB with RGB ICC accepted",
			format: FormatAVIF,
			meta:   &Metadata{ICC: rgbICC, CICP: &CICP{Primaries: 9, Transfer: 16}},
			wantOK: true,
		},
		{
			name:       "AVIF non-sRGB with CMYK ICC rejected",
			format:     FormatAVIF,
			meta:       &Metadata{ICC: cmykICC, CICP: &CICP{Primaries: 9, Transfer: 16}},
			wantOK:     false,
			wantReason: "AVIF color tags (primaries 9, transfer 16) are not sRGB and no ICC profile is embedded",
		},
		{
			name:       "AVIF non-sRGB with malformed ICC rejected",
			format:     FormatAVIF,
			meta:       &Metadata{ICC: icc, CICP: &CICP{Primaries: 9, Transfer: 16}},
			wantOK:     false,
			wantReason: "AVIF color tags (primaries 9, transfer 16) are not sRGB and no ICC profile is embedded",
		},
		{
			name:   "non-AVIF accepted",
			format: FormatPNG,
			meta:   &Metadata{CICP: &CICP{Primaries: 9, Transfer: 16}},
			wantOK: true,
		},
		{
			name:   "nil metadata accepted",
			format: FormatAVIF,
			meta:   nil,
			wantOK: true,
		},
		{
			name:   "AVIF without CICP accepted",
			format: FormatAVIF,
			meta:   &Metadata{},
			wantOK: true,
		},
		{
			name:       "AVIF PQ with BT.709 primaries rejected",
			format:     FormatAVIF,
			meta:       &Metadata{CICP: &CICP{Primaries: 1, Transfer: 16}},
			wantOK:     false,
			wantReason: "AVIF color tags (primaries 1, transfer 16) are not sRGB and no ICC profile is embedded",
		},
	}
	for _, tc := range cases {
		ok, reason := CheckColorPolicy(tc.format, tc.meta)
		if ok != tc.wantOK || reason != tc.wantReason {
			t.Errorf("%s: CheckColorPolicy = (%v, %q), want (%v, %q)", tc.name, ok, reason, tc.wantOK, tc.wantReason)
		}
	}
}

func metaTestICC(space string) []byte {
	b := make([]byte, 132)
	copy(b[16:20], space)
	copy(b[36:40], "acsp")
	return b
}

func TestPrepareMetadataICCDrop(t *testing.T) {
	// CMYK profile is dropped with a warning.
	cmyk := &Metadata{ICC: metaTestICC("CMYK")}
	warnings := PrepareMetadata(cmyk, FormatJPEG, 16, 12)
	if cmyk.ICC != nil {
		t.Fatalf("CMYK ICC should be dropped, got %d bytes", len(cmyk.ICC))
	}
	if len(warnings) != 1 || warnings[0] != "CMYK ICC profile dropped (output is RGB)" {
		t.Fatalf("warnings = %v, want CMYK drop warning", warnings)
	}

	// GRAY profile uses its trimmed colour space in the warning.
	gray := &Metadata{ICC: metaTestICC("GRAY")}
	warnings = PrepareMetadata(gray, FormatPNG, 16, 12)
	if gray.ICC != nil {
		t.Fatalf("GRAY ICC should be dropped")
	}
	if len(warnings) != 1 || warnings[0] != "GRAY ICC profile dropped (output is RGB)" {
		t.Fatalf("warnings = %v, want GRAY drop warning", warnings)
	}

	// RGB profile is kept.
	rgbICC := metaTestICC("RGB ")
	rgb := &Metadata{ICC: rgbICC}
	warnings = PrepareMetadata(rgb, FormatJPEG, 16, 12)
	if !bytes.Equal(rgb.ICC, rgbICC) {
		t.Fatalf("RGB ICC should be kept")
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings for RGB ICC: %v", warnings)
	}

	// Short/fake and signature-less payloads are kept untouched.
	fake := []byte("fake-icc-profile")
	m := &Metadata{ICC: fake}
	warnings = PrepareMetadata(m, FormatJPEG, 16, 12)
	if !bytes.Equal(m.ICC, fake) || len(warnings) != 0 {
		t.Fatalf("fake ICC should be kept: ICC=%q warnings=%v", m.ICC, warnings)
	}
	noSig := metaTestICC("CMYK")
	copy(noSig[36:40], "xxxxxxxx")
	m = &Metadata{ICC: noSig}
	warnings = PrepareMetadata(m, FormatJPEG, 16, 12)
	if !bytes.Equal(m.ICC, noSig) || len(warnings) != 0 {
		t.Fatalf("invalid-signature ICC should be kept: warnings=%v", warnings)
	}
}

func TestWebPMetadataVP8Dimensions(t *testing.T) {
	le32 := func(v uint32) []byte {
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], v)
		return b[:]
	}
	buildVP8 := func(data []byte) []byte {
		body := metaTestConcat([]byte("VP8 "), le32(uint32(len(data))), data)
		return metaTestConcat([]byte("RIFF"), le32(uint32(4+len(body))), []byte("WEBP"), body)
	}
	le16 := func(v uint16) []byte {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], v)
		return b[:]
	}

	// Spec layout: 3-byte frame tag, key frame start code at offset 3,
	// then 14-bit width and height starting at offset 6.
	vp8 := metaTestConcat([]byte{0x00, 0x00, 0x00}, []byte{0x9D, 0x01, 0x2A}, le16(300), le16(200))
	out, _, err := WriteWebPMetadata(buildVP8(vp8), &Metadata{XMP: []byte("<x:xmpmeta/>")})
	if err != nil {
		t.Fatalf("WriteWebPMetadata VP8: %v", err)
	}
	chunks := []struct {
		fourcc string
		data   []byte
	}{}
	pos := 12
	for pos+8 <= len(out) {
		sz := int(binary.LittleEndian.Uint32(out[pos+4 : pos+8]))
		chunks = append(chunks, struct {
			fourcc string
			data   []byte
		}{string(out[pos : pos+4]), out[pos+8 : pos+8+sz]})
		pos += 8 + sz
		if sz%2 == 1 {
			pos++
		}
	}
	found := false
	for _, c := range chunks {
		if c.fourcc != "VP8X" || len(c.data) < 10 {
			continue
		}
		found = true
		w := 1 + int(uint32(c.data[4])|uint32(c.data[5])<<8|uint32(c.data[6])<<16)
		h := 1 + int(uint32(c.data[7])|uint32(c.data[8])<<8|uint32(c.data[9])<<16)
		if w != 300 || h != 200 {
			t.Fatalf("VP8X dimensions = %dx%d, want 300x200", w, h)
		}
	}
	if !found {
		t.Fatalf("VP8X chunk not found in output")
	}

	// A start code at offset 0 with no valid offset-3 start code is rejected.
	badVP8 := []byte{0x9D, 0x01, 0x2A, 0x00, 0x00, 0x00, 0x10, 0x00, 0x20, 0x00}
	if _, _, err := WriteWebPMetadata(buildVP8(badVP8), &Metadata{XMP: []byte("<x:xmpmeta/>")}); err == nil {
		t.Fatalf("expected error for VP8 data without spec start code")
	}
}

func TestRecipeHelpers(t *testing.T) {
	empty := &Metadata{Texts: map[string]string{}}
	if empty.HasA1111() || empty.HasComfyUI() {
		t.Fatalf("empty metadata should have no recipes")
	}
	if empty.A1111Text() != "" || empty.ComfyPromptText() != "" || empty.ComfyWorkflowText() != "" {
		t.Fatalf("empty metadata recipe texts should be empty")
	}

	// UserComment without A1111 markers is not a recipe.
	exif := SetEXIFUserComment(nil, "just a plain comment")
	if m := (&Metadata{EXIF: exif}); m.HasA1111() || m.A1111Text() != "" {
		t.Fatalf("plain comment treated as A1111: %q", m.A1111Text())
	}

	a1111 := "masterpiece\nNegative prompt: lowres\nSteps: 20, Sampler: Euler"
	exif = SetEXIFUserComment(nil, a1111)
	m := &Metadata{EXIF: exif, Texts: map[string]string{}}
	if !m.HasA1111() || m.A1111Text() != a1111 {
		t.Fatalf("A1111 with Negative prompt not detected: %q", m.A1111Text())
	}

	stepsOnly := "some text\n  Steps: 20, Sampler: Euler\nCFG scale: 7"
	exif = SetEXIFUserComment(nil, stepsOnly)
	m = &Metadata{EXIF: exif, Texts: map[string]string{}}
	if !m.HasA1111() || m.A1111Text() != stepsOnly {
		t.Fatalf("A1111 with trimmed Steps: line not detected: %q", m.A1111Text())
	}

	// ComfyUI EXIF prefixes.
	exif = SetEXIFASCII(nil, exifTagModel, "prompt:{\"1\": \"hi\"}")
	exif = SetEXIFASCII(exif, exifTagMake, "workflow:{\"nodes\": []}")
	m = &Metadata{EXIF: exif, Texts: map[string]string{}}
	if !m.HasComfyUI() || m.ComfyPromptText() != `{"1": "hi"}` || m.ComfyWorkflowText() != `{"nodes": []}` {
		t.Fatalf("Comfy prefixes not decoded: prompt=%q workflow=%q", m.ComfyPromptText(), m.ComfyWorkflowText())
	}
	if m.HasA1111() {
		t.Fatalf("Comfy EXIF should not look like A1111")
	}

	exif = SetEXIFASCII(nil, exifTagModel, "not-a-prefix")
	exif = SetEXIFASCII(exif, exifTagMake, "also-not-a-prefix")
	m = &Metadata{EXIF: exif, Texts: map[string]string{}}
	if m.HasComfyUI() || m.ComfyPromptText() != "" || m.ComfyWorkflowText() != "" {
		t.Fatalf("non-prefixed Make/Model treated as ComfyUI")
	}

	// Texts take precedence over EXIF.
	exif = SetEXIFUserComment(nil, "exif a1111\nNegative prompt: exif")
	exif = SetEXIFASCII(exif, exifTagModel, "prompt:exif-prompt")
	exif = SetEXIFASCII(exif, exifTagMake, "workflow:exif-workflow")
	m = &Metadata{
		EXIF: exif,
		Texts: map[string]string{
			metaKeyParameters: "text a1111",
			metaKeyPrompt:     "text-prompt",
			metaKeyWorkflow:   "text-workflow",
		},
	}
	if m.A1111Text() != "text a1111" || m.ComfyPromptText() != "text-prompt" || m.ComfyWorkflowText() != "text-workflow" {
		t.Fatalf("Texts should take precedence: %q %q %q", m.A1111Text(), m.ComfyPromptText(), m.ComfyWorkflowText())
	}
}

func TestPrepareMetadataRecipeSync(t *testing.T) {
	a1111 := "masterpiece, 1girl\nNegative prompt: lowres, bad anatomy\nSteps: 20, Sampler: Euler"
	prompt := `{"1": {"class_type": "CLIPTextEncode", "inputs": {"text": "hi"}}}`
	workflow := `{"nodes": [], "links": []}`

	// PNG text chunks sync into EXIF for non-PNG targets.
	m := &Metadata{
		IPTC: []byte("iptc bytes"),
		Texts: map[string]string{
			metaKeyParameters: a1111,
			metaKeyPrompt:     prompt,
			metaKeyWorkflow:   workflow,
			"Comment":         "extra chunk",
		},
	}
	warnings := PrepareMetadata(m, FormatWebP, 512, 384)
	if EXIFUserComment(m.EXIF) != a1111 {
		t.Fatalf("UserComment = %q", EXIFUserComment(m.EXIF))
	}
	if got := EXIFASCII(m.EXIF, exifTagModel); got != "prompt:"+prompt {
		t.Fatalf("Model = %q", got)
	}
	if got := EXIFASCII(m.EXIF, exifTagMake); got != "workflow:"+workflow {
		t.Fatalf("Make = %q", got)
	}
	if !m.HasA1111() || !m.HasComfyUI() {
		t.Fatalf("recipes should still be readable")
	}
	if EXIFOrientation(m.EXIF) != 1 {
		t.Fatalf("orientation not normalized")
	}
	d, ok := parseEXIF(m.EXIF)
	if !ok {
		t.Fatal("EXIF not parseable")
	}
	if e := d.exif.find(exifTagPixelXDimension); e == nil || binary.LittleEndian.Uint32(e.raw) != 512 {
		t.Fatalf("PixelXDimension not set: %v", e)
	}
	if e := d.exif.find(exifTagPixelYDimension); e == nil || binary.LittleEndian.Uint32(e.raw) != 384 {
		t.Fatalf("PixelYDimension not set: %v", e)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v, want 2 deduplicated", warnings)
	}
	if !metaTestHasWarning(warnings, "IPTC/Photoshop metadata is kept only in JPEG") {
		t.Fatalf("missing IPTC warning: %v", warnings)
	}
	if !metaTestHasWarning(warnings, "extra PNG text chunks are kept only in PNG") {
		t.Fatalf("missing extra text warning: %v", warnings)
	}

	// JPEG target keeps IPTC (no IPTC warning), extra chunks still warn.
	m2 := &Metadata{
		IPTC:  []byte("iptc bytes"),
		Texts: map[string]string{metaKeyParameters: a1111, "Comment": "extra chunk"},
	}
	warnings = PrepareMetadata(m2, FormatJPEG, 64, 48)
	if metaTestHasWarning(warnings, "IPTC/Photoshop metadata is kept only in JPEG") {
		t.Fatalf("JPEG should not warn about IPTC: %v", warnings)
	}
	if !metaTestHasWarning(warnings, "extra PNG text chunks are kept only in PNG") {
		t.Fatalf("missing extra text warning for JPEG: %v", warnings)
	}

	// PNG target: EXIF recipes become text chunks; existing EXIF recipe tags
	// are left alone and still normalized.
	srcExif := SetEXIFUserComment(nil, a1111)
	srcExif = SetEXIFASCII(srcExif, exifTagModel, "prompt:"+prompt)
	srcExif = SetEXIFASCII(srcExif, exifTagMake, "workflow:"+workflow)
	m3 := &Metadata{EXIF: srcExif}
	warnings = PrepareMetadata(m3, FormatPNG, 64, 48)
	if m3.Texts[metaKeyParameters] != a1111 || m3.Texts[metaKeyPrompt] != prompt || m3.Texts[metaKeyWorkflow] != workflow {
		t.Fatalf("PNG Texts not populated: %v", m3.Texts)
	}
	if EXIFUserComment(m3.EXIF) != a1111 {
		t.Fatalf("PNG EXIF UserComment altered: %q", EXIFUserComment(m3.EXIF))
	}
	if EXIFASCII(m3.EXIF, exifTagModel) != "prompt:"+prompt || EXIFASCII(m3.EXIF, exifTagMake) != "workflow:"+workflow {
		t.Fatalf("PNG EXIF Make/Model altered")
	}
	if EXIFOrientation(m3.EXIF) != 1 {
		t.Fatalf("PNG EXIF orientation not normalized")
	}
	d3, _ := parseEXIF(m3.EXIF)
	if e := d3.exif.find(exifTagPixelXDimension); e == nil || binary.LittleEndian.Uint32(e.raw) != 64 {
		t.Fatalf("PNG EXIF PixelXDimension not updated")
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected PNG warnings: %v", warnings)
	}

	// PNG target with only text chunks must not create EXIF.
	m4 := &Metadata{Texts: map[string]string{metaKeyParameters: a1111, metaKeyPrompt: prompt}}
	warnings = PrepareMetadata(m4, FormatPNG, 64, 48)
	if m4.EXIF != nil {
		t.Fatalf("EXIF should not be created for PNG-only recipes")
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}

	// JXL target syncs recipes into EXIF and warns about IPTC.
	m5 := &Metadata{
		IPTC:  []byte("iptc"),
		Texts: map[string]string{metaKeyParameters: a1111},
	}
	warnings = PrepareMetadata(m5, FormatJXL, 0, 0)
	if EXIFUserComment(m5.EXIF) != a1111 {
		t.Fatalf("JXL EXIF UserComment = %q", EXIFUserComment(m5.EXIF))
	}
	if !metaTestHasWarning(warnings, "IPTC/Photoshop metadata is kept only in JPEG") {
		t.Fatalf("missing JXL IPTC warning: %v", warnings)
	}
	if len(warnings) != 1 {
		t.Fatalf("unexpected JXL warnings: %v", warnings)
	}

	if PrepareMetadata(nil, FormatJPEG, 10, 10) != nil {
		t.Fatalf("PrepareMetadata(nil) should be nil")
	}

	// SyncRecipesForTarget directly.
	m6 := &Metadata{Texts: map[string]string{metaKeyParameters: a1111}}
	m6.SyncRecipesForTarget(FormatPNG)
	if m6.EXIF != nil {
		t.Fatalf("SyncRecipesForTarget(PNG) created EXIF")
	}
	m6.SyncRecipesForTarget(FormatWebP)
	if EXIFUserComment(m6.EXIF) != a1111 {
		t.Fatalf("SyncRecipesForTarget(WebP) did not set UserComment")
	}

	// WriteMetadata for JXL/AVIF returns the input unchanged.
	raw := []byte("opaque-jxl-or-avif")
	for _, f := range []Format{FormatJXL, FormatAVIF} {
		out, w, err := WriteMetadata(f, raw, m6)
		if err != nil || w != nil || !bytes.Equal(out, raw) {
			t.Fatalf("WriteMetadata(%s) should pass through unchanged", f)
		}
	}
}

func TestExtractMetadataUnknownAndMalformed(t *testing.T) {
	m := ExtractMetadata(Format("bmp"), []byte("whatever"))
	if m == nil || m.Texts == nil {
		t.Fatalf("unknown format metadata = %+v", m)
	}
	m = ExtractMetadata(FormatPNG, []byte("garbage"))
	if m == nil || m.Texts == nil {
		t.Fatalf("garbage PNG metadata = %+v", m)
	}

	inputs := [][]byte{
		nil,
		{},
		[]byte("RIFF"),
		[]byte("RIFF\x00\x00\x00\x00WEBP"),
		[]byte("\xFF\xD8"),
		[]byte("\x89PNG\r\n\x1a\n"),
	}
	rng := rand.New(rand.NewSource(99))
	for i := 0; i < 100; i++ {
		b := make([]byte, rng.Intn(100))
		rng.Read(b)
		inputs = append(inputs, b)
	}
	for _, in := range inputs {
		for _, f := range []Format{FormatPNG, FormatJPEG, FormatWebP, FormatJXL, FormatAVIF} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("ExtractMetadata(%s) panicked: %v", f, r)
					}
				}()
				got := ExtractMetadata(f, in)
				if got == nil || got.Texts == nil {
					t.Fatalf("ExtractMetadata(%s) returned nil or nil Texts", f)
				}
			}()
		}
	}
}
