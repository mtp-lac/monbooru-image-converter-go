package main

import (
	"bytes"
	"encoding/binary"
	"io"

	"github.com/andybalholm/brotli"
)

const maxJXLBrotliPayload = 64 << 20 // 64 MiB cap on decompressed brob metadata

// applyJXLBox applies the metadata payload of a plain JXL Exif or XMP box.
func applyJXLBox(m *Metadata, typ string, content []byte) {
	switch typ {
	case "Exif":
		if len(content) >= 4 {
			off := uint64(binary.BigEndian.Uint32(content[:4]))
			start := 4 + off
			if start >= uint64(len(content)) {
				start = 4
			}
			payload := content[start:]
			if bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
				payload = payload[6:]
			}
			if len(payload) > 0 && len(m.EXIF) == 0 {
				m.EXIF = append([]byte(nil), payload...)
			}
		}
	case "xml ":
		if len(content) > 0 && len(m.XMP) == 0 {
			m.XMP = append([]byte(nil), content...)
		}
	}
}

// applyJXLBrobBox unwraps a brob box: 4-byte inner box type followed by a
// Brotli-compressed payload. Malformed, unknown or oversize data is ignored.
func applyJXLBrobBox(m *Metadata, content []byte) {
	if len(content) < 4 {
		return
	}
	inner := string(content[:4])
	if inner != "Exif" && inner != "xml " {
		return
	}
	r := brotli.NewReader(bytes.NewReader(content[4:]))
	payload, err := io.ReadAll(io.LimitReader(r, maxJXLBrotliPayload+1))
	if err != nil || len(payload) == 0 || len(payload) > maxJXLBrotliPayload {
		return
	}
	applyJXLBox(m, inner, payload)
}

// walkJXLBoxes visits the top-level boxes of a JPEG XL container, calling fn
// with each box type and content. It stops at the first malformed or truncated
// box. Bare codestreams and containers whose first box is not the JXL signature
// box are ignored, matching ReadJXLMetadata. fn returns true to stop early.
func walkJXLBoxes(data []byte, fn func(typ string, content []byte) bool) {
	if len(data) >= 2 && data[0] == 0xFF && data[1] == 0x0A {
		return
	}
	if len(data) < 12 {
		return
	}
	pos := 0
	first := true
	for pos+8 <= len(data) {
		size32 := binary.BigEndian.Uint32(data[pos : pos+4])
		typ := string(data[pos+4 : pos+8])
		header := 8
		var boxSize uint64
		switch size32 {
		case 0:
			// A size of 0 means the box runs to the end of the file.
			boxSize = uint64(len(data) - pos)
		case 1:
			// A size of 1 is followed by a 64-bit extended size.
			if pos+16 > len(data) {
				return
			}
			boxSize = binary.BigEndian.Uint64(data[pos+8 : pos+16])
			header = 16
		default:
			boxSize = uint64(size32)
		}
		if boxSize < uint64(header) || boxSize > uint64(len(data)-pos) {
			break
		}
		if first {
			if typ != "JXL " {
				return
			}
			first = false
		}
		content := data[pos+header : pos+int(boxSize)]
		if fn(typ, content) {
			return
		}
		pos += int(boxSize)
	}
}

// ReadJXLMetadata extracts EXIF and XMP from a JPEG XL container. Bare
// codestreams carry no accessible metadata and yield an empty result.
func ReadJXLMetadata(data []byte) *Metadata {
	m := &Metadata{Texts: map[string]string{}}
	walkJXLBoxes(data, func(typ string, content []byte) bool {
		switch typ {
		case "Exif", "xml ":
			applyJXLBox(m, typ, content)
		case "brob":
			applyJXLBrobBox(m, content)
		}
		return false
	})
	return m
}

// jxlHasJPEGReconstruction reports whether data is a JPEG XL container with a
// top-level jbrd box, which carries the data needed to restore the original
// JPEG bitstream. Bare codestreams and malformed containers report false.
func jxlHasJPEGReconstruction(data []byte) bool {
	found := false
	walkJXLBoxes(data, func(typ string, _ []byte) bool {
		if typ == "jbrd" {
			found = true
			return true
		}
		return false
	})
	return found
}
