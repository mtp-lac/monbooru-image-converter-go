package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"
)

func TestFormatsParseAndLookup(t *testing.T) {
	cases := []struct {
		in   string
		want Format
		ok   bool
	}{
		{"png", FormatPNG, true},
		{" PNG ", FormatPNG, true},
		{"jpg", FormatJPEG, true},
		{"JPEG", FormatJPEG, true},
		{"webp", FormatWebP, true},
		{"jxl", FormatJXL, true},
		{"JPEG XL", FormatJXL, true},
		{"jpegxl", FormatJXL, true},
		{"avif", FormatAVIF, true},
		{"gif", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseFormat(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseFormat(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}

	casesType := []struct {
		in   string
		want Format
		ok   bool
	}{
		{"png", FormatPNG, true},
		{"jpeg", FormatJPEG, true},
		{"jpg", FormatJPEG, true},
		{"webp", FormatWebP, true},
		{"jxl", FormatJXL, true},
		{"avif", FormatAVIF, true},
		{"gif", "", false},
	}
	for _, tc := range casesType {
		got, ok := FormatFromFileType(tc.in)
		if ok != tc.ok || got != tc.want {
			t.Errorf("FormatFromFileType(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFormatsSpecs(t *testing.T) {
	specs := FormatSpecs()
	wantOrder := []Format{FormatPNG, FormatJPEG, FormatWebP, FormatJXL, FormatAVIF}
	if len(specs) != len(wantOrder) {
		t.Fatalf("FormatSpecs() has %d entries, want %d", len(specs), len(wantOrder))
	}
	for i, want := range wantOrder {
		if specs[i].Format != want {
			t.Errorf("specs[%d].Format = %q, want %q", i, specs[i].Format, want)
		}
		spec, ok := LookupFormat(want)
		if !ok || spec != specs[i] {
			t.Errorf("LookupFormat(%q) = (%+v, %v), want %+v", want, spec, ok, specs[i])
		}
	}
	if _, ok := LookupFormat(Format("gif")); ok {
		t.Error("LookupFormat accepted gif")
	}

	png, _ := LookupFormat(FormatPNG)
	if png.Label != "PNG" || png.Ext != ".png" || png.MonbooruFileType != "png" || png.External || !png.KeepsA1111 || !png.KeepsComfy {
		t.Errorf("unexpected PNG spec: %+v", png)
	}
	jpeg, _ := LookupFormat(FormatJPEG)
	if jpeg.Label != "JPEG" || jpeg.Ext != ".jpg" || jpeg.MonbooruFileType != "jpeg" || jpeg.External || !jpeg.KeepsA1111 || jpeg.KeepsComfy {
		t.Errorf("unexpected JPEG spec: %+v", jpeg)
	}
	webp, _ := LookupFormat(FormatWebP)
	if webp.Label != "WebP" || webp.Ext != ".webp" || webp.MonbooruFileType != "webp" || webp.External || !webp.KeepsA1111 || !webp.KeepsComfy {
		t.Errorf("unexpected WebP spec: %+v", webp)
	}
	jxl, _ := LookupFormat(FormatJXL)
	if jxl.Label != "JPEG XL" || jxl.Ext != ".jxl" || jxl.MonbooruFileType != "jxl" || !jxl.External || jxl.KeepsA1111 || jxl.KeepsComfy {
		t.Errorf("unexpected JXL spec: %+v", jxl)
	}
	avif, _ := LookupFormat(FormatAVIF)
	if avif.Label != "AVIF" || avif.Ext != ".avif" || avif.MonbooruFileType != "avif" || !avif.External || avif.KeepsA1111 || avif.KeepsComfy {
		t.Errorf("unexpected AVIF spec: %+v", avif)
	}
}

func TestFormatsDetect(t *testing.T) {
	formatsAVIF := formatsAVIFBox("avif", "mif1")
	formatsAVIS := formatsAVIFBox("avis", "avif")
	formatsJXLBare := []byte{0xff, 0x0a, 0x00, 0x00}
	formatsJXLBox := []byte{0, 0, 0, 12, 'J', 'X', 'L', ' ', 0x0d, 0x0a, 0x87, 0x0a}
	webp := formatsWebPBytes(formatsWebPChunk("VP8X", []byte{0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0}))

	cases := []struct {
		name string
		data []byte
		want Format
		ok   bool
	}{
		{"png", append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 8)...), FormatPNG, true},
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0}, FormatJPEG, true},
		{"webp", webp, FormatWebP, true},
		{"jxl bare", formatsJXLBare, FormatJXL, true},
		{"jxl box", formatsJXLBox, FormatJXL, true},
		{"avif", formatsAVIF, FormatAVIF, true},
		{"avis", formatsAVIS, FormatAVIF, true},
		{"empty", nil, "", false},
		{"short", []byte{0xff, 0xd8}, "", false},
		{"riff not webp", []byte("RIFF\x00\x00\x00\x00WAVE"), "", false},
		{"ftyp other", formatsAVIFBox("mp42", "isom"), "", false},
		{"jxl bad sig", []byte{0, 0, 0, 12, 'J', 'X', 'L', ' ', 0, 0, 0, 0}, "", false},
	}
	for _, tc := range cases {
		got, ok := DetectFormat(tc.data)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: DetectFormat = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFormatsIsAnimated(t *testing.T) {
	ctx := context.Background()
	noTools := Toolchain{}

	pngStatic := formatsPNGBytes(
		formatsPNGChunk("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0}),
		formatsPNGChunk("IDAT", []byte{0x00}),
	)
	pngAnimated := formatsPNGBytes(
		formatsPNGChunk("IHDR", []byte{0, 0, 0, 1, 0, 0, 0, 1, 8, 6, 0, 0, 0}),
		formatsPNGChunk("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0}),
		formatsPNGChunk("IDAT", []byte{0x00}),
	)

	webpStatic := formatsWebPBytes(
		formatsWebPChunk("VP8X", []byte{0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0}),
		formatsWebPChunk("VP8 ", []byte{0, 0, 0, 0}),
	)
	webpAnimChunk := formatsWebPBytes(formatsWebPChunk("ANIM", []byte{0, 0, 0, 0}))
	webpAnmfChunk := formatsWebPBytes(formatsWebPChunk("ANMF", []byte{0, 0, 0, 0}))
	webpAnimFlag := formatsWebPBytes(
		formatsWebPChunk("VP8X", []byte{0x02, 0, 0, 0, 0, 0, 0, 0, 0, 0}),
	)

	avifStatic := formatsAVIFBox("avif", "mif1", "miaf")
	avifAnim := formatsAVIFBox("avis", "avif", "msf1")
	avifMoov := append(formatsAVIFBox("avif", "mif1"), formatsISOMBox("moov", nil)...)

	jpeg := []byte{0xff, 0xd8, 0xff, 0xe0}

	cases := []struct {
		name    string
		format  Format
		data    []byte
		want    bool
		wantErr bool
	}{
		{"png static", FormatPNG, pngStatic, false, false},
		{"png apng", FormatPNG, pngAnimated, true, false},
		{"png truncated", FormatPNG, pngAnimated[:14], false, false},
		{"webp static", FormatWebP, webpStatic, false, false},
		{"webp anim chunk", FormatWebP, webpAnimChunk, true, false},
		{"webp anmf chunk", FormatWebP, webpAnmfChunk, true, false},
		{"webp anim flag", FormatWebP, webpAnimFlag, true, false},
		{"avif static", FormatAVIF, avifStatic, false, false},
		{"avif avis", FormatAVIF, avifAnim, true, false},
		{"avif moov", FormatAVIF, avifMoov, true, false},
		{"jpeg", FormatJPEG, jpeg, false, false},
		{"jxl without jxlinfo", FormatJXL, []byte{0xff, 0x0a, 0x00, 0x00}, false, true},
		{"unknown", Format("gif"), []byte("GIF89a"), false, false},
	}
	for _, tc := range cases {
		got, err := IsAnimated(ctx, tc.format, tc.data, noTools, "")
		if got != tc.want || (err != nil) != tc.wantErr {
			t.Errorf("%s: IsAnimated = (%v, %v), want (%v, err=%v)", tc.name, got, err, tc.want, tc.wantErr)
		}
	}

	// Bounds safety: no panics on truncated inputs.
	for _, data := range [][]byte{nil, {}, {0x89}, pngAnimated[:20], formatsWebPBytes(formatsWebPChunk("ANIM", nil))[:13], avifAnim[:10]} {
		for _, f := range []Format{FormatPNG, FormatJPEG, FormatWebP, FormatJXL, FormatAVIF} {
			_, _ = IsAnimated(ctx, f, data, noTools, "")
		}
	}
}

func formatsPNGChunk(typ string, data []byte) []byte {
	var out bytes.Buffer
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], uint32(len(data)))
	out.Write(buf[:])
	out.WriteString(typ)
	out.Write(data)
	out.Write([]byte{0, 0, 0, 0}) // CRC is not checked here
	return out.Bytes()
}

func formatsPNGBytes(chunks ...[]byte) []byte {
	out := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for _, c := range chunks {
		out = append(out, c...)
	}
	out = append(out, formatsPNGChunk("IEND", nil)...)
	return out
}

func formatsWebPChunk(fourcc string, data []byte) []byte {
	var out bytes.Buffer
	out.WriteString(fourcc)
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], uint32(len(data)))
	out.Write(buf[:])
	out.Write(data)
	if len(data)%2 == 1 {
		out.WriteByte(0)
	}
	return out.Bytes()
}

func formatsWebPBytes(chunks ...[]byte) []byte {
	body := []byte("WEBP")
	for _, c := range chunks {
		body = append(body, c...)
	}
	var out bytes.Buffer
	out.WriteString("RIFF")
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], uint32(len(body)))
	out.Write(buf[:])
	out.Write(body)
	return out.Bytes()
}

func formatsAVIFBox(major string, compatible ...string) []byte {
	payload := make([]byte, 0, 8+4*len(compatible))
	payload = append(payload, major...)
	payload = append(payload, 0, 0, 0, 0)
	for _, brand := range compatible {
		payload = append(payload, brand...)
	}
	var out bytes.Buffer
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], uint32(8+len(payload)))
	out.Write(buf[:])
	out.WriteString("ftyp")
	out.Write(payload)
	return out.Bytes()
}

func formatsISOMBox(typ string, payload []byte) []byte {
	var out bytes.Buffer
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], uint32(8+len(payload)))
	out.Write(buf[:])
	out.WriteString(typ)
	out.Write(payload)
	return out.Bytes()
}
