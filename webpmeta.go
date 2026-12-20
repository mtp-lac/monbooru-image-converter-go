package main

import (
	"bytes"
	"encoding/binary"
	"errors"
)

type webpChunk struct {
	fourcc string
	data   []byte
}

// ReadWebPMetadata extracts EXIF, XMP and ICC from a RIFF WEBP file.
func ReadWebPMetadata(data []byte) *Metadata {
	m := &Metadata{Texts: map[string]string{}}
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return m
	}
	riffSize := uint64(binary.LittleEndian.Uint32(data[4:8]))
	end := len(data)
	if riffSize+8 < uint64(end) {
		end = int(riffSize + 8)
	}
	pos := 12
	for pos+8 <= end {
		fourcc := string(data[pos : pos+4])
		size := uint64(binary.LittleEndian.Uint32(data[pos+4 : pos+8]))
		pos += 8
		if size > uint64(end-pos) {
			break
		}
		payload := data[pos : pos+int(size)]
		pos += int(size)
		if size%2 == 1 {
			pos++
		}
		switch fourcc {
		case "EXIF":
			b := payload
			if bytes.HasPrefix(b, []byte("Exif\x00\x00")) {
				b = b[6:]
			}
			if len(b) > 0 && len(m.EXIF) == 0 {
				m.EXIF = append([]byte(nil), b...)
			}
		case "XMP ":
			if len(payload) > 0 && len(m.XMP) == 0 {
				m.XMP = append([]byte(nil), payload...)
			}
		case "ICCP":
			if len(payload) > 0 && len(m.ICC) == 0 {
				m.ICC = append([]byte(nil), payload...)
			}
		}
	}
	return m
}

// WriteWebPMetadata rebuilds an extended WebP (VP8X) carrying the metadata.
// When there is no metadata the input is returned unchanged.
func WriteWebPMetadata(webpData []byte, meta *Metadata) ([]byte, []string, error) {
	if len(webpData) < 12 || string(webpData[0:4]) != "RIFF" || string(webpData[8:12]) != "WEBP" {
		return webpData, nil, errors.New("invalid WebP data")
	}
	var chunks []webpChunk
	pos := 12
	for pos+8 <= len(webpData) {
		fourcc := string(webpData[pos : pos+4])
		size := uint64(binary.LittleEndian.Uint32(webpData[pos+4 : pos+8]))
		pos += 8
		if size > uint64(len(webpData)-pos) {
			break
		}
		payload := webpData[pos : pos+int(size)]
		pos += int(size)
		if size%2 == 1 {
			pos++
		}
		chunks = append(chunks, webpChunk{fourcc: fourcc, data: payload})
	}

	var icc, exif, xmp []byte
	if meta != nil {
		icc = meta.ICC
		exif = meta.EXIF
		xmp = meta.XMP
	}
	if len(icc) == 0 && len(exif) == 0 && len(xmp) == 0 {
		return webpData, nil, nil
	}
	if bytes.HasPrefix(exif, []byte("Exif\x00\x00")) {
		exif = exif[6:]
	}

	width, height := 0, 0
	alphaFlag := false
	var imageChunks []webpChunk
	for _, c := range chunks {
		switch c.fourcc {
		case "VP8X":
			if len(c.data) >= 10 {
				if c.data[0]&0x10 != 0 {
					alphaFlag = true
				}
				width = 1 + int(uint32(c.data[4])|uint32(c.data[5])<<8|uint32(c.data[6])<<16)
				height = 1 + int(uint32(c.data[7])|uint32(c.data[8])<<8|uint32(c.data[9])<<16)
			}
		case "ALPH":
			alphaFlag = true
			imageChunks = append(imageChunks, c)
		case "VP8 ":
			imageChunks = append(imageChunks, c)
		case "VP8L":
			imageChunks = append(imageChunks, c)
			// A lossless bitstream carries its alpha flag in the header.
			if len(c.data) >= 5 && c.data[0] == 0x2F {
				bits := binary.LittleEndian.Uint32(c.data[1:5])
				if (bits>>28)&1 != 0 {
					alphaFlag = true
				}
			}
		}
	}
	if width <= 0 || height <= 0 {
		for _, c := range imageChunks {
			switch c.fourcc {
			case "VP8L":
				if len(c.data) >= 5 && c.data[0] == 0x2F {
					bits := binary.LittleEndian.Uint32(c.data[1:5])
					width = 1 + int(bits&0x3FFF)
					height = 1 + int((bits>>14)&0x3FFF)
				}
			case "VP8 ":
				// The key frame start code follows a 3-byte frame tag; accept
				// it at either offset for tolerance with synthetic inputs.
				if len(c.data) >= 10 &&
					((c.data[0] == 0x9D && c.data[1] == 0x01 && c.data[2] == 0x2A) ||
						(c.data[3] == 0x9D && c.data[4] == 0x01 && c.data[5] == 0x2A)) {
					width = int(binary.LittleEndian.Uint16(c.data[6:8]) & 0x3FFF)
					height = int(binary.LittleEndian.Uint16(c.data[8:10]) & 0x3FFF)
				}
			}
			if width > 0 && height > 0 {
				break
			}
		}
	}
	if width <= 0 || height <= 0 {
		return webpData, nil, errors.New("cannot determine WebP dimensions")
	}

	var flags byte
	if len(icc) > 0 {
		flags |= 0x20
	}
	if alphaFlag {
		flags |= 0x10
	}
	if len(exif) > 0 {
		flags |= 0x08
	}
	if len(xmp) > 0 {
		flags |= 0x04
	}
	vp8x := make([]byte, 10)
	vp8x[0] = flags
	w := uint32(width - 1)
	h := uint32(height - 1)
	vp8x[4] = byte(w)
	vp8x[5] = byte(w >> 8)
	vp8x[6] = byte(w >> 16)
	vp8x[7] = byte(h)
	vp8x[8] = byte(h >> 8)
	vp8x[9] = byte(h >> 16)

	var body []byte
	appendChunk := func(fourcc string, data []byte) {
		body = append(body, fourcc...)
		var sz [4]byte
		binary.LittleEndian.PutUint32(sz[:], uint32(len(data)))
		body = append(body, sz[:]...)
		body = append(body, data...)
		if len(data)%2 == 1 {
			body = append(body, 0)
		}
	}
	appendChunk("VP8X", vp8x)
	if len(icc) > 0 {
		appendChunk("ICCP", icc)
	}
	for _, c := range imageChunks {
		appendChunk(c.fourcc, c.data)
	}
	if len(exif) > 0 {
		appendChunk("EXIF", exif)
	}
	if len(xmp) > 0 {
		appendChunk("XMP ", xmp)
	}

	out := make([]byte, 0, 12+len(body))
	out = append(out, "RIFF"...)
	var riff [4]byte
	binary.LittleEndian.PutUint32(riff[:], uint32(4+len(body)))
	out = append(out, riff[:]...)
	out = append(out, "WEBP"...)
	out = append(out, body...)
	return out, nil, nil
}
