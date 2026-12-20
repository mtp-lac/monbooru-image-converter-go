package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"

	"github.com/gen2brain/webp"
	xdraw "golang.org/x/image/draw"
	xwebp "golang.org/x/image/webp"
)

// DecodePixels decodes the still pixels of PNG, JPEG or WebP. JPEG XL and AVIF
// are decoded by their external decoders (see Converter.decodeExternal).
func DecodePixels(format Format, data []byte) (image.Image, error) {
	switch format {
	case FormatPNG:
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode PNG: %w", err)
		}
		return img, nil
	case FormatJPEG:
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode JPEG: %w", err)
		}
		return img, nil
	case FormatWebP:
		// Orientation is applied explicitly through OrientImage.
		// x/image/webp decodes VP8L (lossless) exactly; gen2brain/webp is
		// used for encoding.
		img, err := xwebp.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("decode WebP: %w", err)
		}
		return img, nil
	case FormatJXL, FormatAVIF:
		return nil, fmt.Errorf("%s images are decoded by an external tool", format)
	default:
		return nil, fmt.Errorf("cannot decode format %q", format)
	}
}

func is16BitModel(m color.Model) bool {
	switch m {
	case color.NRGBA64Model, color.RGBA64Model, color.Gray16Model:
		return true
	default:
		return false
	}
}

// OrientImage applies an EXIF orientation (1..8; anything else is treated as 1)
// and returns the oriented image with its dimensions. Identity returns img
// unchanged.
func OrientImage(img image.Image, orientation int) (image.Image, int, int) {
	if orientation < 1 || orientation > 8 {
		orientation = 1
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if orientation == 1 || w <= 0 || h <= 0 {
		return img, w, h
	}
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	use16 := is16BitModel(img.ColorModel())
	var dst draw.Image
	if use16 {
		dst = image.NewNRGBA64(image.Rect(0, 0, dw, dh))
	} else {
		dst = image.NewNRGBA(image.Rect(0, 0, dw, dh))
	}
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			sx, sy := orientationSourcePoint(orientation, x, y, w, h)
			c := img.At(b.Min.X+sx, b.Min.Y+sy)
			if use16 {
				dst.Set(x, y, color.NRGBA64Model.Convert(c))
			} else {
				dst.Set(x, y, color.NRGBAModel.Convert(c))
			}
		}
	}
	return dst, dw, dh
}

// orientationSourcePoint maps a destination pixel back to the source pixel.
func orientationSourcePoint(orientation, x, y, w, h int) (int, int) {
	switch orientation {
	case 2: // mirror horizontal
		return w - 1 - x, y
	case 3: // rotate 180
		return w - 1 - x, h - 1 - y
	case 4: // mirror vertical
		return x, h - 1 - y
	case 5: // transpose (mirror across the main diagonal)
		return y, x
	case 6: // rotate 90 clockwise
		return y, h - 1 - x
	case 7: // transverse (mirror across the anti-diagonal)
		return w - 1 - y, h - 1 - x
	case 8: // rotate 270 clockwise (90 counter-clockwise)
		return w - 1 - y, x
	default:
		return x, y
	}
}

// ResizeImage scales img to width x height with Catmull-Rom filtering. Matching
// dimensions return img unchanged; dimensions are clamped to at least 1.
func ResizeImage(img image.Image, width, height int) image.Image {
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	b := img.Bounds()
	if b.Dx() == width && b.Dy() == height {
		return img
	}
	var dst draw.Image
	if is16BitModel(img.ColorModel()) {
		dst = image.NewNRGBA64(image.Rect(0, 0, width, height))
	} else {
		dst = image.NewNRGBA(image.Rect(0, 0, width, height))
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	return dst
}

// FlattenAlpha composites img over a solid background, discarding transparency.
func FlattenAlpha(img image.Image, bg color.Color) *image.RGBA {
	if bg == nil {
		bg = color.White
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(bg), image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Over)
	return dst
}

func encodePNGWithLevel(img image.Image, level png.CompressionLevel) ([]byte, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(&buf, img); err != nil {
		return nil, fmt.Errorf("encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// EncodePNG encodes img as PNG; quality is ignored.
func EncodePNG(img image.Image, quality int) ([]byte, error) {
	return encodePNGWithLevel(img, png.DefaultCompression)
}

// encodePNGTool encodes img as PNG with the fastest compression for handing
// to external encoders, which decode it immediately.
func encodePNGTool(img image.Image) ([]byte, error) {
	return encodePNGWithLevel(img, png.BestSpeed)
}

// EncodeJPEG flattens alpha onto white and encodes img as JPEG.
func EncodeJPEG(img image.Image, quality int) ([]byte, error) {
	q := clampQuality(quality)
	flat := FlattenAlpha(img, color.White)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: q}); err != nil {
		return nil, fmt.Errorf("encode JPEG: %w", err)
	}
	return buf.Bytes(), nil
}

// EncodeWebP encodes img as WebP; quality 100 is lossless.
func EncodeWebP(img image.Image, quality int) ([]byte, error) {
	q := clampQuality(quality)
	var opts webp.Options
	if q >= 100 {
		opts = webp.Options{Lossless: true, Exact: true, Method: 4}
	} else {
		opts = webp.Options{Quality: q, Method: 4}
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, opts); err != nil {
		return nil, fmt.Errorf("encode WebP: %w", err)
	}
	return buf.Bytes(), nil
}

// EncodePixels encodes img in one of the in-process formats.
func EncodePixels(format Format, img image.Image, quality int) ([]byte, error) {
	switch format {
	case FormatPNG:
		return EncodePNG(img, quality)
	case FormatJPEG:
		return EncodeJPEG(img, quality)
	case FormatWebP:
		return EncodeWebP(img, quality)
	case FormatJXL, FormatAVIF:
		return nil, fmt.Errorf("%s encoding needs an external tool", format)
	default:
		return nil, fmt.Errorf("cannot encode format %q", format)
	}
}

func clampQuality(q int) int {
	if q < 1 {
		return 1
	}
	if q > 100 {
		return 100
	}
	return q
}
