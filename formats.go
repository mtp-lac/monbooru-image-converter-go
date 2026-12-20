package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
)

var formatSpecTable = []FormatSpec{
	{
		Format:           FormatPNG,
		Label:            "PNG",
		Ext:              ".png",
		MonbooruFileType: "png",
		External:         false,
		KeepsA1111:       true,
		KeepsComfy:       true,
	},
	{
		Format:           FormatJPEG,
		Label:            "JPEG",
		Ext:              ".jpg",
		MonbooruFileType: "jpeg",
		External:         false,
		KeepsA1111:       true,
		KeepsComfy:       false,
	},
	{
		Format:           FormatWebP,
		Label:            "WebP",
		Ext:              ".webp",
		MonbooruFileType: "webp",
		External:         false,
		KeepsA1111:       true,
		KeepsComfy:       true,
	},
	{
		Format:           FormatJXL,
		Label:            "JPEG XL",
		Ext:              ".jxl",
		MonbooruFileType: "jxl",
		External:         true,
		KeepsA1111:       false,
		KeepsComfy:       false,
	},
	{
		Format:           FormatAVIF,
		Label:            "AVIF",
		Ext:              ".avif",
		MonbooruFileType: "avif",
		External:         true,
		KeepsA1111:       false,
		KeepsComfy:       false,
	},
}

// FormatSpecs returns the output formats in menu order.
func FormatSpecs() []FormatSpec {
	return append([]FormatSpec(nil), formatSpecTable...)
}

// LookupFormat returns the spec for one format.
func LookupFormat(f Format) (FormatSpec, bool) {
	for _, spec := range formatSpecTable {
		if spec.Format == f {
			return spec, true
		}
	}
	return FormatSpec{}, false
}

// ParseFormat reads a format name from configuration or a route.
func ParseFormat(s string) (Format, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "png":
		return FormatPNG, true
	case "jpg", "jpeg":
		return FormatJPEG, true
	case "webp":
		return FormatWebP, true
	case "jxl", "jpeg xl", "jpegxl":
		return FormatJXL, true
	case "avif":
		return FormatAVIF, true
	default:
		return "", false
	}
}

// FormatFromFileType maps Monbooru's file_type field to a format.
func FormatFromFileType(fileType string) (Format, bool) {
	switch strings.ToLower(strings.TrimSpace(fileType)) {
	case "png":
		return FormatPNG, true
	case "jpeg", "jpg":
		return FormatJPEG, true
	case "webp":
		return FormatWebP, true
	case "jxl":
		return FormatJXL, true
	case "avif":
		return FormatAVIF, true
	default:
		return "", false
	}
}

var (
	pngSignature    = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	jxlBoxSignature = []byte{0x0d, 0x0a, 0x87, 0x0a}
)

// DetectFormat identifies a still image from its magic bytes.
func DetectFormat(data []byte) (Format, bool) {
	switch {
	case len(data) >= len(pngSignature) && bytes.Equal(data[:len(pngSignature)], pngSignature):
		return FormatPNG, true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return FormatJPEG, true
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return FormatWebP, true
	case isJXL(data):
		return FormatJXL, true
	case isAVIFMagic(data):
		return FormatAVIF, true
	default:
		return "", false
	}
}

func isJXL(data []byte) bool {
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0x0a {
		return true
	}
	if len(data) >= 12 && string(data[4:8]) == "JXL " && bytes.Equal(data[8:12], jxlBoxSignature) {
		return true
	}
	return false
}

func isAVIFMagic(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	boxSize := uint64(binary.BigEndian.Uint32(data[0:4]))
	if boxSize == 0 || boxSize > uint64(len(data)) {
		boxSize = uint64(len(data))
	}
	// Major brand at 8:12, minor version at 12:16, compatible brands after.
	if brand := string(data[8:12]); brand == "avif" || brand == "avis" {
		return true
	}
	for off := 16; uint64(off)+4 <= boxSize; off += 4 {
		brand := string(data[off : off+4])
		if brand == "avif" || brand == "avis" {
			return true
		}
	}
	return false
}

// IsAnimated reports whether the encoded image is an animation. Only PNG, WebP,
// AVIF and JPEG XL can be animated. JPEG XL needs jxlinfo; a missing tool or a
// failed inspection is an error rather than "not animated", so an animation is
// never cut to a single frame. tempDir holds the temporary JXL passed to
// jxlinfo ("" means os.TempDir).
func IsAnimated(ctx context.Context, format Format, data []byte, tools Toolchain, tempDir string) (bool, error) {
	switch format {
	case FormatPNG:
		return pngAnimated(data), nil
	case FormatWebP:
		return webpAnimated(data), nil
	case FormatAVIF:
		return avifAnimated(data), nil
	case FormatJXL:
		return jxlAnimated(ctx, data, tools, tempDir)
	default:
		return false, nil
	}
}

func pngAnimated(data []byte) bool {
	if len(data) < len(pngSignature) || !bytes.Equal(data[:len(pngSignature)], pngSignature) {
		return false
	}
	off := len(pngSignature)
	for off+8 <= len(data) {
		length := uint64(binary.BigEndian.Uint32(data[off : off+4]))
		typ := string(data[off+4 : off+8])
		if typ == "acTL" {
			return true
		}
		if typ == "IEND" {
			return false
		}
		next := uint64(off) + 12 + length // length + type + data + CRC
		if next > uint64(len(data)) || next <= uint64(off) {
			return false
		}
		off = int(next)
	}
	return false
}

func webpAnimated(data []byte) bool {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false
	}
	off := 12
	for off+8 <= len(data) {
		fourcc := string(data[off : off+4])
		size := uint64(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		switch fourcc {
		case "ANIM", "ANMF":
			return true
		case "VP8X":
			if off+8 < len(data) && data[off+8]&0x02 != 0 {
				return true
			}
		}
		next := uint64(off) + 8 + size
		if size%2 == 1 {
			next++
		}
		if next <= uint64(off) || next > uint64(len(data)) {
			return false
		}
		off = int(next)
	}
	return false
}

func avifAnimated(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	boxSize := uint64(binary.BigEndian.Uint32(data[0:4]))
	if boxSize == 0 || boxSize > uint64(len(data)) {
		boxSize = uint64(len(data))
	}
	if string(data[8:12]) == "avis" {
		return true
	}
	for off := 16; uint64(off)+4 <= boxSize; off += 4 {
		if string(data[off:off+4]) == "avis" {
			return true
		}
	}

	// Any top-level moov box means a track (animation) is present.
	off := uint64(0)
	for off+8 <= uint64(len(data)) {
		size := uint64(binary.BigEndian.Uint32(data[off : off+4]))
		typ := string(data[off+4 : off+8])
		if typ == "moov" {
			return true
		}
		if size == 1 {
			if off+16 > uint64(len(data)) {
				return false
			}
			size = binary.BigEndian.Uint64(data[off+8 : off+16])
		} else if size == 0 {
			return false
		}
		if size < 8 || off+size > uint64(len(data)) {
			return false
		}
		off += size
	}
	return false
}

func jxlAnimated(ctx context.Context, data []byte, tools Toolchain, tempDir string) (bool, error) {
	if tools.JXLInfo == "" {
		return false, errors.New("JPEG XL images need jxlinfo to check for animations; put it in the plugin folder or set the tools folder in the plugin settings")
	}
	f, err := os.CreateTemp(tempDir, "monbooru-jxlinfo-*.jxl")
	if err != nil {
		return false, fmt.Errorf("check JPEG XL animation: %w", err)
	}
	path := f.Name()
	defer func() { _ = os.Remove(path) }()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return false, fmt.Errorf("check JPEG XL animation: %w", err)
	}
	if err := f.Close(); err != nil {
		return false, fmt.Errorf("check JPEG XL animation: %w", err)
	}
	out, err := RunTool(ctx, tools.JXLInfo, path)
	if err != nil {
		return false, fmt.Errorf("check JPEG XL animation: %w", err)
	}
	if bytes.Contains(out, []byte("Have animation: 1")) {
		return true, nil
	}
	if bytes.Contains(bytes.ToLower(out), []byte("jpeg xl")) {
		return false, nil
	}
	return false, errors.New("jxlinfo did not report a JPEG XL image")
}
