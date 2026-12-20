package main

import (
	"image"
	"image/color"
	"testing"
)

func pixelsTestImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8(30 + x*25),
				G: uint8(40 + y*20),
				B: uint8(110 + x*7 + y*5),
				A: 255,
			})
		}
	}
	return img
}

func pixelsNRGBAAt(img image.Image, x, y int) color.NRGBA {
	return color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
}

func pixelsNear(a, b uint8, tol int) bool {
	d := int(a) - int(b)
	if d < 0 {
		d = -d
	}
	return d <= tol
}

func TestPixelsEncodeDecodeRoundTrip(t *testing.T) {
	src := pixelsTestImage(16, 12)

	pngData, err := EncodePixels(FormatPNG, src, 90)
	if err != nil {
		t.Fatalf("EncodePixels PNG: %v", err)
	}
	if f, ok := DetectFormat(pngData); !ok || f != FormatPNG {
		t.Fatalf("DetectFormat(PNG output) = (%q, %v)", f, ok)
	}
	pngImg, err := DecodePixels(FormatPNG, pngData)
	if err != nil {
		t.Fatalf("DecodePixels PNG: %v", err)
	}
	if pngImg.Bounds().Dx() != 16 || pngImg.Bounds().Dy() != 12 {
		t.Fatalf("PNG bounds = %v", pngImg.Bounds())
	}
	want := pixelsNRGBAAt(src, 7, 5)
	got := pixelsNRGBAAt(pngImg, 7, 5)
	if got != want {
		t.Errorf("PNG pixel = %+v, want %+v", got, want)
	}

	jpegData, err := EncodePixels(FormatJPEG, src, 90)
	if err != nil {
		t.Fatalf("EncodePixels JPEG: %v", err)
	}
	if f, ok := DetectFormat(jpegData); !ok || f != FormatJPEG {
		t.Fatalf("DetectFormat(JPEG output) = (%q, %v)", f, ok)
	}
	jpegImg, err := DecodePixels(FormatJPEG, jpegData)
	if err != nil {
		t.Fatalf("DecodePixels JPEG: %v", err)
	}
	if jpegImg.Bounds().Dx() != 16 || jpegImg.Bounds().Dy() != 12 {
		t.Fatalf("JPEG bounds = %v", jpegImg.Bounds())
	}
	got = pixelsNRGBAAt(jpegImg, 7, 5)
	if !pixelsNear(got.R, want.R, 40) || !pixelsNear(got.G, want.G, 40) || !pixelsNear(got.B, want.B, 40) {
		t.Errorf("JPEG pixel = %+v, want about %+v", got, want)
	}

	webpData, err := EncodePixels(FormatWebP, src, 80)
	if err != nil {
		t.Fatalf("EncodePixels WebP: %v", err)
	}
	if f, ok := DetectFormat(webpData); !ok || f != FormatWebP {
		t.Fatalf("DetectFormat(WebP output) = (%q, %v)", f, ok)
	}
	webpImg, err := DecodePixels(FormatWebP, webpData)
	if err != nil {
		t.Fatalf("DecodePixels WebP: %v", err)
	}
	if webpImg.Bounds().Dx() != 16 || webpImg.Bounds().Dy() != 12 {
		t.Fatalf("WebP bounds = %v", webpImg.Bounds())
	}
	got = pixelsNRGBAAt(webpImg, 7, 5)
	if !pixelsNear(got.R, want.R, 40) || !pixelsNear(got.G, want.G, 40) || !pixelsNear(got.B, want.B, 40) {
		t.Errorf("WebP lossy pixel = %+v, want about %+v", got, want)
	}

	losslessData, err := EncodePixels(FormatWebP, src, 100)
	if err != nil {
		t.Fatalf("EncodePixels WebP lossless: %v", err)
	}
	losslessImg, err := DecodePixels(FormatWebP, losslessData)
	if err != nil {
		t.Fatalf("DecodePixels WebP lossless: %v", err)
	}
	// gen2brain/webp decodes into YCbCr 4:2:0 even for lossless files, so the
	// round trip is close but not bit-exact through that decoder.
	got = pixelsNRGBAAt(losslessImg, 3, 9)
	want2 := pixelsNRGBAAt(src, 3, 9)
	if !pixelsNear(got.R, want2.R, 40) || !pixelsNear(got.G, want2.G, 40) || !pixelsNear(got.B, want2.B, 40) {
		t.Errorf("WebP lossless pixel = %+v, want about %+v", got, want2)
	}
}

func TestPixelsEncodePNGTool(t *testing.T) {
	src := pixelsTestImage(16, 12)
	data, err := encodePNGTool(src)
	if err != nil {
		t.Fatalf("encodePNGTool: %v", err)
	}
	if f, ok := DetectFormat(data); !ok || f != FormatPNG {
		t.Fatalf("encodePNGTool output is not PNG: (%q, %v)", f, ok)
	}
	img, err := DecodePixels(FormatPNG, data)
	if err != nil {
		t.Fatalf("DecodePixels(encodePNGTool output): %v", err)
	}
	if img.Bounds().Dx() != 16 || img.Bounds().Dy() != 12 {
		t.Fatalf("PNG bounds = %v", img.Bounds())
	}
	want := pixelsNRGBAAt(src, 7, 5)
	if got := pixelsNRGBAAt(img, 7, 5); got != want {
		t.Errorf("PNG pixel = %+v, want %+v", got, want)
	}
}

func TestPixelsDecodeExternalsReturnError(t *testing.T) {
	if _, err := DecodePixels(FormatJXL, []byte{0xff, 0x0a}); err == nil {
		t.Error("DecodePixels(JXL) succeeded")
	}
	if _, err := DecodePixels(FormatAVIF, []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 'a', 'v', 'i', 'f'}); err == nil {
		t.Error("DecodePixels(AVIF) succeeded")
	}
	if _, err := EncodePixels(FormatJXL, pixelsTestImage(2, 2), 90); err == nil {
		t.Error("EncodePixels(JXL) succeeded")
	}
	if _, err := EncodePixels(FormatAVIF, pixelsTestImage(2, 2), 90); err == nil {
		t.Error("EncodePixels(AVIF) succeeded")
	}
}

func TestPixelsOrient(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	// Labels: 1 2 3 / 4 5 6
	for i := 1; i <= 6; i++ {
		x := (i - 1) % 3
		y := (i - 1) / 3
		src.SetNRGBA(x, y, color.NRGBA{R: uint8(i), G: 0, B: 0, A: 255})
	}

	cases := []struct {
		orientation int
		wantW       int
		wantH       int
		want        [][]uint8
	}{
		{1, 3, 2, [][]uint8{{1, 2, 3}, {4, 5, 6}}},
		{2, 3, 2, [][]uint8{{3, 2, 1}, {6, 5, 4}}},
		{3, 3, 2, [][]uint8{{6, 5, 4}, {3, 2, 1}}},
		{4, 3, 2, [][]uint8{{4, 5, 6}, {1, 2, 3}}},
		{5, 2, 3, [][]uint8{{1, 4}, {2, 5}, {3, 6}}},
		{6, 2, 3, [][]uint8{{4, 1}, {5, 2}, {6, 3}}},
		{7, 2, 3, [][]uint8{{6, 3}, {5, 2}, {4, 1}}},
		{8, 2, 3, [][]uint8{{3, 6}, {2, 5}, {1, 4}}},
	}
	for _, tc := range cases {
		got, w, h := OrientImage(src, tc.orientation)
		if w != tc.wantW || h != tc.wantH {
			t.Errorf("orientation %d: dims = %dx%d, want %dx%d", tc.orientation, w, h, tc.wantW, tc.wantH)
			continue
		}
		if got.Bounds().Dx() != tc.wantW || got.Bounds().Dy() != tc.wantH {
			t.Errorf("orientation %d: bounds = %v", tc.orientation, got.Bounds())
			continue
		}
		for y := 0; y < tc.wantH; y++ {
			for x := 0; x < tc.wantW; x++ {
				if label := pixelsNRGBAAt(got, x, y).R; label != tc.want[y][x] {
					t.Errorf("orientation %d: pixel (%d,%d) = %d, want %d", tc.orientation, x, y, label, tc.want[y][x])
				}
			}
		}
	}

	// Invalid orientations are identity and return the original image.
	for _, o := range []int{0, 9, -3} {
		got, w, h := OrientImage(src, o)
		if w != 3 || h != 2 {
			t.Errorf("orientation %d: dims = %dx%d", o, w, h)
		}
		if got != image.Image(src) {
			t.Errorf("orientation %d: did not return the original image", o)
		}
	}
	same, w, h := OrientImage(src, 1)
	if same != image.Image(src) || w != 3 || h != 2 {
		t.Errorf("orientation 1: expected identity, got %dx%d", w, h)
	}

	// 16-bit images keep their 16-bit color model through orientation.
	src16 := image.NewNRGBA64(image.Rect(0, 0, 3, 2))
	for i := 1; i <= 6; i++ {
		x := (i - 1) % 3
		y := (i - 1) / 3
		v := uint16(i) * 0x1111
		src16.SetNRGBA64(x, y, color.NRGBA64{R: v, G: v, B: v, A: 0xffff})
	}
	got16, w, h := OrientImage(src16, 6)
	if w != 2 || h != 3 {
		t.Fatalf("16-bit orientation 6 dims = %dx%d", w, h)
	}
	if _, ok := got16.(*image.NRGBA64); !ok {
		t.Fatalf("16-bit orientation returned %T, want *image.NRGBA64", got16)
	}
	c := color.NRGBA64Model.Convert(got16.At(0, 0)).(color.NRGBA64)
	if c.R != 4*0x1111 {
		t.Errorf("16-bit oriented (0,0) R = %#x, want %#x", c.R, 4*0x1111)
	}
}

func TestPixelsResize(t *testing.T) {
	src := pixelsTestImage(4, 2)
	if same := ResizeImage(src, 4, 2); same != image.Image(src) {
		t.Error("ResizeImage did not return the original image when dimensions match")
	}
	big := ResizeImage(src, 8, 4)
	if big.Bounds().Dx() != 8 || big.Bounds().Dy() != 4 {
		t.Fatalf("resized bounds = %v", big.Bounds())
	}
	if _, ok := big.(*image.NRGBA); !ok {
		t.Errorf("resized image is %T, want *image.NRGBA", big)
	}
	clamped := ResizeImage(src, 0, -5)
	if clamped.Bounds().Dx() != 1 || clamped.Bounds().Dy() != 1 {
		t.Errorf("clamped bounds = %v, want 1x1", clamped.Bounds())
	}

	src16 := image.NewNRGBA64(image.Rect(0, 0, 2, 2))
	big16 := ResizeImage(src16, 4, 4)
	if _, ok := big16.(*image.NRGBA64); !ok {
		t.Errorf("16-bit resized image is %T, want *image.NRGBA64", big16)
	}
}

func TestPixelsFlattenAlpha(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	src.SetNRGBA(0, 0, color.NRGBA{R: 0, G: 0, B: 0, A: 0})
	src.SetNRGBA(1, 0, color.NRGBA{R: 255, G: 0, B: 0, A: 128})

	bg := color.RGBA{R: 0, G: 0, B: 255, A: 255}
	flat := FlattenAlpha(src, bg)
	if flat.Bounds().Dx() != 2 || flat.Bounds().Dy() != 1 {
		t.Fatalf("flattened bounds = %v", flat.Bounds())
	}
	transparent := flat.RGBAAt(0, 0)
	if transparent != bg {
		t.Errorf("transparent pixel = %+v, want %+v", transparent, bg)
	}
	semi := flat.RGBAAt(1, 0)
	if !pixelsNear(semi.R, 128, 3) || semi.G != 0 || !pixelsNear(semi.B, 127, 3) || semi.A != 255 {
		t.Errorf("semi-transparent pixel = %+v, want about R=128 G=0 B=127 A=255", semi)
	}

	jpegData, err := EncodeJPEG(src, 90)
	if err != nil {
		t.Fatalf("EncodeJPEG: %v", err)
	}
	if f, ok := DetectFormat(jpegData); !ok || f != FormatJPEG {
		t.Fatalf("EncodeJPEG output is not JPEG: (%q, %v)", f, ok)
	}
}
