package main

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"strings"
	"testing"
)

func exifTestDoc(t *testing.T, raw []byte) *exifDoc {
	t.Helper()
	d, ok := parseEXIF(raw)
	if !ok {
		t.Fatalf("parseEXIF failed for %d-byte payload", len(raw))
	}
	return d
}

func exifTestEntryCount(ifd *exifIFD, tag uint16) int {
	if ifd == nil {
		return 0
	}
	n := 0
	for _, e := range ifd.entries {
		if e.tag == tag {
			n++
		}
	}
	return n
}

func TestEXIFUserCommentRoundTrip(t *testing.T) {
	cases := []string{
		"masterpiece, 1girl\nNegative prompt: lowres, bad anatomy\nSteps: 20, Sampler: Euler",
		"日本語のプロンプト 🎨 with emoji",
		"éèêë üñî",
		"plain ascii only",
	}
	for _, text := range cases {
		raw := SetEXIFUserComment(nil, text)
		if len(raw) < 8 || !bytes.HasPrefix(raw, []byte("II*\x00")) {
			t.Fatalf("expected little-endian TIFF header, got %q", raw[:exifTestMinInt(len(raw), 8)])
		}
		if got := EXIFUserComment(raw); got != text {
			t.Fatalf("UserComment round-trip mismatch: got %q want %q", got, text)
		}
		if got := EXIFOrientation(raw); got != 1 {
			t.Fatalf("minimal EXIF orientation = %d, want 1", got)
		}
	}
}

func TestEXIFUserCommentPrefixesAndHeuristic(t *testing.T) {
	// ASCII text gets the ASCII prefix.
	raw := SetEXIFUserComment(nil, "hello")
	d := exifTestDoc(t, raw)
	e := d.exif.find(exifTagUserComment)
	if e == nil || !bytes.HasPrefix(e.raw, []byte("ASCII\x00\x00\x00")) {
		t.Fatalf("ASCII UserComment prefix missing: %q", e.raw)
	}
	if got := string(e.raw[8:]); got != "hello" {
		t.Fatalf("ASCII payload = %q", got)
	}

	// Non-ASCII gets UNICODE prefix + UTF-16BE (no BOM).
	text := "日本語 🎨"
	raw = SetEXIFUserComment(nil, text)
	d = exifTestDoc(t, raw)
	e = d.exif.find(exifTagUserComment)
	if e == nil || !bytes.HasPrefix(e.raw, []byte("UNICODE\x00")) {
		t.Fatalf("UNICODE UserComment prefix missing: %q", e.raw)
	}
	if bytes.HasPrefix(e.raw[8:], []byte{0xFE, 0xFF}) || bytes.HasPrefix(e.raw[8:], []byte{0xFF, 0xFE}) {
		t.Fatalf("UTF-16 encoding must not include a BOM")
	}
	if EXIFUserComment(raw) != text {
		t.Fatalf("unicode round-trip mismatch")
	}

	// Replacement on repeated calls must not duplicate the tag.
	raw2 := SetEXIFUserComment(raw, "second")
	d2 := exifTestDoc(t, raw2)
	if n := exifTestEntryCount(d2.exif, exifTagUserComment); n != 1 {
		t.Fatalf("UserComment entries = %d, want 1", n)
	}
	if got := EXIFUserComment(raw2); got != "second" {
		t.Fatalf("replacement failed: %q", got)
	}

	// Decoding variants: 8 zero bytes + UTF-8.
	var zeroPrefixed []byte
	zeroPrefixed = append(zeroPrefixed, 0, 0, 0, 0, 0, 0, 0, 0)
	zeroPrefixed = append(zeroPrefixed, "utf8 ✓"...)
	rawZero := exifTestWithUserComment(t, zeroPrefixed)
	if got := EXIFUserComment(rawZero); got != "utf8 ✓" {
		t.Fatalf("zero-prefix decode = %q", got)
	}

	// Raw fallback.
	rawRaw := exifTestWithUserComment(t, []byte("plain raw comment\x00\x00"))
	if got := EXIFUserComment(rawRaw); got != "plain raw comment" {
		t.Fatalf("raw fallback decode = %q", got)
	}

	// UTF-16LE with BOM.
	le := []byte("UNICODE\x00")
	le = append(le, 0xFF, 0xFE)
	for _, u := range []uint16{'h', 'i', ' ', 'é'} {
		le = append(le, byte(u), byte(u>>8))
	}
	rawLE := exifTestWithUserComment(t, le)
	if got := EXIFUserComment(rawLE); got != "hi é" {
		t.Fatalf("UTF-16LE BOM decode = %q", got)
	}

	// UTF-16LE without BOM (zero bytes at odd indices).
	leNoBOM := []byte("UNICODE\x00")
	for _, u := range []uint16{'h', 'i'} {
		leNoBOM = append(leNoBOM, byte(u), byte(u>>8))
	}
	rawLE2 := exifTestWithUserComment(t, leNoBOM)
	if got := EXIFUserComment(rawLE2); got != "hi" {
		t.Fatalf("UTF-16LE heuristic decode = %q", got)
	}

	// UTF-16BE without BOM (zero bytes at even indices).
	beNoBOM := []byte("UNICODE\x00")
	for _, u := range []uint16{'h', 'i'} {
		beNoBOM = append(beNoBOM, byte(u>>8), byte(u))
	}
	rawBE := exifTestWithUserComment(t, beNoBOM)
	if got := EXIFUserComment(rawBE); got != "hi" {
		t.Fatalf("UTF-16BE heuristic decode = %q", got)
	}
}

// exifTestWithUserComment builds a minimal EXIF whose UserComment raw payload
// is supplied verbatim.
func exifTestWithUserComment(t *testing.T, payload []byte) []byte {
	t.Helper()
	d := newExifDoc()
	d.exif = &exifIFD{}
	exifSetEntry(d.exif, exifEntry{
		tag:   exifTagUserComment,
		typ:   tiffTypeUndefined,
		count: uint32(len(payload)),
		raw:   append([]byte(nil), payload...),
	})
	raw := d.build()
	if len(raw) == 0 {
		t.Fatal("build returned nil")
	}
	return raw
}

func TestEXIFASCIITags(t *testing.T) {
	raw := SetEXIFASCII(nil, exifTagModel, `prompt:{"1": {"class_type": "CLIPTextEncode"}}`)
	if got := EXIFASCII(raw, exifTagModel); got != `prompt:{"1": {"class_type": "CLIPTextEncode"}}` {
		t.Fatalf("Model = %q", got)
	}
	if got := EXIFOrientation(raw); got != 1 {
		t.Fatalf("orientation = %d, want 1", got)
	}

	wf := `workflow:{"nodes": [], "links": []}`
	raw = SetEXIFASCII(raw, exifTagMake, wf)
	if got := EXIFASCII(raw, exifTagMake); got != wf {
		t.Fatalf("Make = %q", got)
	}
	if got := EXIFASCII(raw, exifTagModel); got != `prompt:{"1": {"class_type": "CLIPTextEncode"}}` {
		t.Fatalf("Model lost after Make set: %q", got)
	}

	// No duplicate entries after repeated sets.
	raw = SetEXIFASCII(raw, exifTagMake, wf+"!")
	d := exifTestDoc(t, raw)
	if n := exifTestEntryCount(d.ifd0, exifTagMake); n != 1 {
		t.Fatalf("Make entries = %d, want 1", n)
	}
	if got := EXIFASCII(raw, exifTagMake); got != wf+"!" {
		t.Fatalf("Make replaced = %q", got)
	}

	// Empty text removes the tag.
	raw = SetEXIFASCII(raw, exifTagModel, "")
	if got := EXIFASCII(raw, exifTagModel); got != "" {
		t.Fatalf("Model not removed: %q", got)
	}
	if got := EXIFASCII(raw, exifTagMake); got != wf+"!" {
		t.Fatalf("Make lost after Model removal: %q", got)
	}
	if out := SetEXIFASCII(nil, exifTagMake, ""); out != nil {
		t.Fatalf("empty set on nil should return nil, got %d bytes", len(out))
	}
}

func TestEXIFBigEndianPreserved(t *testing.T) {
	d := &exifDoc{order: binary.BigEndian, little: false, ifd0: &exifIFD{}}
	exifSetEntry(d.ifd0, exifEntry{tag: exifTagOrientation, typ: tiffTypeShort, count: 1, raw: d.shortBytes(6)})
	exifSetEntry(d.ifd0, exifEntry{tag: exifTagMake, typ: tiffTypeASCII, count: 8, raw: []byte("MMMaker\x00")})
	raw := d.build()
	if !bytes.HasPrefix(raw, []byte("MM\x00*")) {
		t.Fatalf("expected big-endian header, got % x", raw[:4])
	}
	if EXIFOrientation(raw) != 6 {
		t.Fatalf("orientation = %d, want 6", EXIFOrientation(raw))
	}
	if EXIFASCII(raw, exifTagMake) != "MMMaker" {
		t.Fatalf("Make = %q", EXIFASCII(raw, exifTagMake))
	}

	raw = SetEXIFUserComment(raw, "big endian comment")
	if !bytes.HasPrefix(raw, []byte("MM\x00*")) {
		t.Fatalf("byte order changed after SetEXIFUserComment")
	}
	if got := EXIFUserComment(raw); got != "big endian comment" {
		t.Fatalf("UserComment = %q", got)
	}
	if EXIFOrientation(raw) != 6 {
		t.Fatalf("orientation lost: %d", EXIFOrientation(raw))
	}
	if EXIFASCII(raw, exifTagMake) != "MMMaker" {
		t.Fatalf("Make lost")
	}

	raw = SetEXIFASCII(raw, exifTagModel, "ModelX")
	if !bytes.HasPrefix(raw, []byte("MM\x00*")) {
		t.Fatalf("byte order changed after SetEXIFASCII")
	}
	if EXIFASCII(raw, exifTagModel) != "ModelX" {
		t.Fatalf("Model = %q", EXIFASCII(raw, exifTagModel))
	}

	norm := NormalizeEXIF(raw, 640, 480)
	if !bytes.HasPrefix(norm, []byte("MM\x00*")) {
		t.Fatalf("byte order changed after NormalizeEXIF")
	}
	if EXIFOrientation(norm) != 1 {
		t.Fatalf("orientation = %d, want 1", EXIFOrientation(norm))
	}
	nd := exifTestDoc(t, norm)
	if e := nd.exif.find(exifTagPixelXDimension); e == nil || binary.BigEndian.Uint32(e.raw) != 640 {
		t.Fatalf("PixelXDimension not 640: %v", e)
	}
	if e := nd.exif.find(exifTagPixelYDimension); e == nil || binary.BigEndian.Uint32(e.raw) != 480 {
		t.Fatalf("PixelYDimension not 480: %v", e)
	}
}

func TestEXIFOrientationValues(t *testing.T) {
	for v := 1; v <= 8; v++ {
		d := &exifDoc{order: binary.LittleEndian, little: true, ifd0: &exifIFD{}}
		exifSetEntry(d.ifd0, exifEntry{tag: exifTagOrientation, typ: tiffTypeShort, count: 1, raw: d.shortBytes(uint16(v))})
		if got := EXIFOrientation(d.build()); got != v {
			t.Fatalf("orientation %d read back as %d", v, got)
		}
	}
	for _, v := range []uint16{0, 9, 0xFFFF} {
		d := &exifDoc{order: binary.LittleEndian, little: true, ifd0: &exifIFD{}}
		exifSetEntry(d.ifd0, exifEntry{tag: exifTagOrientation, typ: tiffTypeShort, count: 1, raw: d.shortBytes(v)})
		if got := EXIFOrientation(d.build()); got != 1 {
			t.Fatalf("out-of-range orientation %d read as %d, want 1", v, got)
		}
	}
	if got := EXIFOrientation(nil); got != 1 {
		t.Fatalf("nil orientation = %d", got)
	}
	if got := EXIFOrientation([]byte("not an exif payload")); got != 1 {
		t.Fatalf("garbage orientation = %d", got)
	}
	if got := EXIFOrientation([]byte("II*\x00\x08\x00\x00\x00\x01\x00")); got != 1 {
		t.Fatalf("truncated orientation = %d", got)
	}
}

func TestNormalizeEXIFPreservesAndDropsIFD1(t *testing.T) {
	// Build a doc with Orientation=6, Make and an unknown >4-byte tag.
	d := &exifDoc{order: binary.LittleEndian, little: true, ifd0: &exifIFD{}}
	exifSetEntry(d.ifd0, exifEntry{tag: exifTagOrientation, typ: tiffTypeShort, count: 1, raw: d.shortBytes(6)})
	exifSetEntry(d.ifd0, exifEntry{tag: exifTagMake, typ: tiffTypeASCII, count: 5, raw: []byte("Make\x00")})
	unknownTag := uint16(0x9C9C)
	exifSetEntry(d.ifd0, exifEntry{tag: unknownTag, typ: tiffTypeUndefined, count: 5, raw: []byte("abcde")})
	raw := d.build()

	// Append an IFD1 (thumbnail directory) and link it from IFD0.
	rawWithIFD1, ifd1Off := exifTestAppendIFD1(t, raw)
	if ifd1Off == 0 {
		t.Fatal("failed to append IFD1")
	}

	norm := NormalizeEXIF(rawWithIFD1, 100, 50)
	if len(norm) == 0 {
		t.Fatal("NormalizeEXIF returned nil")
	}
	if got := EXIFOrientation(norm); got != 1 {
		t.Fatalf("orientation after normalize = %d, want 1", got)
	}
	nd := exifTestDoc(t, norm)
	if e := nd.ifd0.find(unknownTag); e == nil || string(e.raw) != "abcde" {
		t.Fatalf("unknown tag not preserved: %+v", e)
	}
	if EXIFASCII(norm, exifTagMake) != "Make" {
		t.Fatalf("Make not preserved: %q", EXIFASCII(norm, exifTagMake))
	}
	if e := nd.exif.find(exifTagPixelXDimension); e == nil || binary.LittleEndian.Uint32(e.raw) != 100 {
		t.Fatalf("PixelXDimension = %v", e)
	}
	if e := nd.exif.find(exifTagPixelYDimension); e == nil || binary.LittleEndian.Uint32(e.raw) != 50 {
		t.Fatalf("PixelYDimension = %v", e)
	}
	// IFD0 next pointer must be zero now.
	cnt := int(binary.LittleEndian.Uint16(norm[8:10]))
	nextPos := 8 + 2 + 12*cnt
	if nextPos+4 > len(norm) {
		t.Fatalf("bad IFD0 layout")
	}
	if next := binary.LittleEndian.Uint32(norm[nextPos : nextPos+4]); next != 0 {
		t.Fatalf("IFD0 next pointer = %d, want 0 (IFD1 must be dropped)", next)
	}

	if out := NormalizeEXIF(nil, 10, 10); out != nil {
		t.Fatalf("NormalizeEXIF(nil) = % x, want nil", out)
	}
	if out := NormalizeEXIF([]byte("garbage"), 10, 10); out != nil {
		t.Fatalf("NormalizeEXIF(garbage) = % x, want nil", out)
	}
}

// exifTestAppendIFD1 links a minimal IFD1 after raw and returns the new raw and
// the IFD1 offset.
func exifTestAppendIFD1(t *testing.T, raw []byte) ([]byte, uint32) {
	t.Helper()
	if len(raw) < 10 || string(raw[:2]) != "II" {
		return nil, 0
	}
	cnt := int(binary.LittleEndian.Uint16(raw[8:10]))
	nextPos := 8 + 2 + 12*cnt
	if nextPos+4 > len(raw) {
		return nil, 0
	}
	ifd1Off := uint32(len(raw))
	// IFD1: 1 entry (JPEGInterchangeFormat 0x0201 LONG 1 -> bogus offset),
	// then an ASCII "thumbnail" value.
	var ifd1 bytes.Buffer
	var cntBuf [2]byte
	binary.LittleEndian.PutUint16(cntBuf[:], 1)
	ifd1.Write(cntBuf[:])
	var entry [12]byte
	binary.LittleEndian.PutUint16(entry[0:2], 0x0201)
	binary.LittleEndian.PutUint16(entry[2:4], 4)
	binary.LittleEndian.PutUint32(entry[4:8], 1)
	binary.LittleEndian.PutUint32(entry[8:12], 0)
	ifd1.Write(entry[:])
	ifd1.Write([]byte{0, 0, 0, 0}) // next IFD
	out := append([]byte(nil), raw...)
	binary.LittleEndian.PutUint32(out[nextPos:nextPos+4], ifd1Off)
	out = append(out, ifd1.Bytes()...)
	return out, ifd1Off
}

func TestStripEXIFASCII(t *testing.T) {
	raw := SetEXIFASCII(nil, exifTagMake, "workflow:"+strings.Repeat("w", 200))
	raw = SetEXIFASCII(raw, exifTagModel, "prompt:"+strings.Repeat("p", 200))
	raw = SetEXIFUserComment(raw, "Untouched comment")
	raw = NormalizeEXIF(raw, 320, 240)
	before := len(raw)

	stripped := StripEXIFASCII(raw, exifTagMake, exifTagModel)
	if len(stripped) == 0 {
		t.Fatal("StripEXIFASCII returned nil")
	}
	if len(stripped) >= before {
		t.Fatalf("stripped payload not smaller: %d vs %d", len(stripped), before)
	}
	if got := EXIFASCII(stripped, exifTagMake); got != "" {
		t.Fatalf("Make remained: %q", got)
	}
	if got := EXIFASCII(stripped, exifTagModel); got != "" {
		t.Fatalf("Model remained: %q", got)
	}
	if got := EXIFUserComment(stripped); got != "Untouched comment" {
		t.Fatalf("UserComment lost: %q", got)
	}
	if got := EXIFOrientation(stripped); got != 1 {
		t.Fatalf("orientation = %d", got)
	}
	d := exifTestDoc(t, stripped)
	if e := d.exif.find(exifTagPixelXDimension); e == nil || binary.LittleEndian.Uint32(e.raw) != 320 {
		t.Fatalf("PixelXDimension lost")
	}
}

func TestEXIFMalformedNoPanic(t *testing.T) {
	inputs := [][]byte{
		nil,
		{},
		[]byte("II"),
		[]byte("II*\x00"),
		[]byte("II*\x00\x08\x00\x00"),
		[]byte("MM\x00*\x00\x00\x00\x08"),
		[]byte("II*\x00\xFF\xFF\xFF\xFF"),
		[]byte("II*\x00\x08\x00\x00\x00\xFF\xFF"),
		[]byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00"),
	}
	// Truncate a valid payload at every length.
	valid := SetEXIFUserComment(nil, "malformed test payload")
	for i := 0; i < len(valid); i++ {
		inputs = append(inputs, valid[:i])
	}
	// Deterministic random inputs.
	rng := rand.New(rand.NewSource(42))
	for i := 0; i < 200; i++ {
		n := rng.Intn(160)
		b := make([]byte, n)
		for j := range b {
			b[j] = byte(rng.Intn(256))
		}
		if n >= 4 && rng.Intn(2) == 0 {
			copy(b, "II\x2a\x00")
		}
		inputs = append(inputs, b)
	}
	for _, in := range inputs {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("panic on %d-byte input: %v", len(in), r)
				}
			}()
			_ = EXIFOrientation(in)
			_ = EXIFUserComment(in)
			_ = EXIFASCII(in, exifTagMake)
			_ = EXIFASCII(in, exifTagModel)
			_ = SetEXIFUserComment(in, "x")
			_ = SetEXIFASCII(in, exifTagModel, "y")
			_ = NormalizeEXIF(in, 10, 20)
			_ = StripEXIFASCII(in, exifTagMake, exifTagModel)
		}()
	}

	// Setting on garbage must still produce a readable EXIF.
	raw := SetEXIFUserComment([]byte("total garbage"), "recovered")
	if got := EXIFUserComment(raw); got != "recovered" {
		t.Fatalf("recovered UserComment = %q", got)
	}
	raw = SetEXIFASCII([]byte("total garbage"), exifTagMake, "RecoveredMake")
	if got := EXIFASCII(raw, exifTagMake); got != "RecoveredMake" {
		t.Fatalf("recovered Make = %q", got)
	}
}

func exifTestMinInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
