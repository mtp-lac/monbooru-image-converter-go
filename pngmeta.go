package main

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"sort"
	"strings"
	"unicode/utf8"
)

var pngMetaSignature = []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

const (
	pngMetaTextBudget = 64 << 20
	pngMetaInflateCap = 64 << 20
	pngMetaICCPName   = "ICC Profile"
	pngMetaXMPKeyword = "XML:com.adobe.xmp"
)

type pngChunk struct {
	typ  string
	data []byte
}

// ReadPNGMetadata extracts EXIF, ICC, XMP and text chunks from a PNG file.
// Malformed chunks are skipped and it never panics.
func ReadPNGMetadata(data []byte) *Metadata {
	m := &Metadata{Texts: map[string]string{}}
	if len(data) < 8 || !bytes.Equal(data[:8], pngMetaSignature) {
		return m
	}
	budget := pngMetaTextBudget
	pos := 8
	for pos+12 <= len(data) {
		length := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		if length > uint64(len(data)-pos-12) {
			break
		}
		typ := string(data[pos+4 : pos+8])
		chunk := data[pos+8 : pos+8+int(length)]
		pos += 12 + int(length)
		switch typ {
		case "tEXt":
			if budget <= 0 {
				continue
			}
			i := bytes.IndexByte(chunk, 0)
			if i <= 0 {
				continue
			}
			key := decodePNGLatin1(chunk[:i])
			val := decodePNGLatin1(chunk[i+1:])
			if len(val) > budget {
				continue
			}
			budget -= len(val)
			m.Texts[key] = val
		case "zTXt":
			if budget <= 0 {
				continue
			}
			i := bytes.IndexByte(chunk, 0)
			if i <= 0 || i+2 > len(chunk) {
				continue
			}
			if chunk[i+1] != 0 { // compression method must be 0
				continue
			}
			out, ok := inflatePNG(chunk[i+2:], budget, pngMetaInflateCap)
			if !ok {
				continue
			}
			budget -= len(out)
			m.Texts[decodePNGLatin1(chunk[:i])] = string(out)
		case "iTXt":
			if budget <= 0 {
				continue
			}
			i := bytes.IndexByte(chunk, 0)
			if i <= 0 || i+3 > len(chunk) {
				continue
			}
			key := decodePNGLatin1(chunk[:i])
			rest := chunk[i+1:]
			compFlag := rest[0]
			compMethod := rest[1]
			rest = rest[2:]
			j := bytes.IndexByte(rest, 0)
			if j < 0 {
				continue
			}
			rest = rest[j+1:] // drop language tag
			j = bytes.IndexByte(rest, 0)
			if j < 0 {
				continue
			}
			rest = rest[j+1:] // drop translated keyword
			var textBytes []byte
			switch compFlag {
			case 0:
				textBytes = rest
				if len(textBytes) > budget {
					continue
				}
			case 1:
				if compMethod != 0 {
					continue
				}
				out, ok := inflatePNG(rest, budget, pngMetaInflateCap)
				if !ok {
					continue
				}
				textBytes = out
			default:
				continue
			}
			budget -= len(textBytes)
			if key == pngMetaXMPKeyword {
				m.XMP = append([]byte(nil), textBytes...)
			} else {
				m.Texts[key] = string(textBytes)
			}
		case "eXIf":
			if len(chunk) == 0 {
				continue
			}
			b := chunk
			if bytes.HasPrefix(b, []byte("Exif\x00\x00")) {
				b = b[6:]
			}
			if len(b) > 0 && len(m.EXIF) == 0 {
				m.EXIF = append([]byte(nil), b...)
			}
		case "iCCP":
			i := bytes.IndexByte(chunk, 0)
			if i <= 0 || i+2 > len(chunk) {
				continue
			}
			if chunk[i+1] != 0 { // compression method must be 0
				continue
			}
			out, ok := inflatePNG(chunk[i+2:], pngMetaInflateCap, pngMetaInflateCap)
			if !ok || len(out) == 0 {
				continue
			}
			if len(m.ICC) == 0 {
				m.ICC = out
			}
		case "IEND":
			pos = len(data)
		}
	}
	return m
}

// inflatePNG inflates zlib data, refusing output larger than limit.
func inflatePNG(data []byte, limit, hardCap int) ([]byte, bool) {
	if limit <= 0 {
		return nil, false
	}
	if hardCap < limit {
		limit = hardCap
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	defer zr.Close()
	out, err := io.ReadAll(io.LimitReader(zr, int64(limit)+1))
	if err != nil {
		return nil, false
	}
	if len(out) > limit {
		return nil, false
	}
	return out, true
}

func decodePNGLatin1(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

type pngTextChunk struct {
	keyword string
	value   string
}

// WritePNGMetadata rewrites a PNG with the metadata embedded. Existing
// iCCP/eXIf/tEXt/zTXt/iTXt chunks are replaced.
func WritePNGMetadata(pngData []byte, meta *Metadata) ([]byte, []string, error) {
	chunks, err := parsePNGChunks(pngData)
	if err != nil {
		return pngData, nil, err
	}
	var injected []pngChunk

	var icc, exif, xmp []byte
	texts := map[string]string{}
	if meta != nil {
		icc = meta.ICC
		exif = meta.EXIF
		xmp = meta.XMP
		for k, v := range meta.Texts {
			texts[k] = v
		}
	}
	if bytes.HasPrefix(exif, []byte("Exif\x00\x00")) {
		exif = exif[6:]
	}
	if len(xmp) == 0 {
		if t := texts[pngMetaXMPKeyword]; t != "" {
			xmp = []byte(t)
		}
	}
	delete(texts, pngMetaXMPKeyword)

	// iCCP
	if len(icc) > 0 {
		var zbuf bytes.Buffer
		zw := zlib.NewWriter(&zbuf)
		if _, err := zw.Write(icc); err == nil {
			if err := zw.Close(); err == nil {
				var payload bytes.Buffer
				payload.WriteString(pngMetaICCPName)
				payload.WriteByte(0)
				payload.WriteByte(0) // compression method
				payload.Write(zbuf.Bytes())
				injected = append(injected, pngChunk{typ: "iCCP", data: payload.Bytes()})
			}
		}
	}

	// eXIf
	if len(exif) > 0 {
		injected = append(injected, pngChunk{typ: "eXIf", data: append([]byte(nil), exif...)})
	}

	// Text chunks in deterministic order.
	orderedKeys := make([]string, 0, len(texts))
	for _, k := range []string{metaKeyParameters, metaKeyPrompt, metaKeyWorkflow} {
		if _, ok := texts[k]; ok {
			orderedKeys = append(orderedKeys, k)
		}
	}
	var rest []string
	for k := range texts {
		if k == metaKeyParameters || k == metaKeyPrompt || k == metaKeyWorkflow {
			continue
		}
		rest = append(rest, k)
	}
	sort.Strings(rest)
	orderedKeys = append(orderedKeys, rest...)

	for _, k := range orderedKeys {
		val := texts[k]
		if val == "" || !validPNGKeyword(k) {
			continue
		}
		if pngIsLatin1(val) {
			var payload bytes.Buffer
			payload.Write(pngLatin1Bytes(k))
			payload.WriteByte(0)
			payload.Write(pngLatin1Bytes(val))
			injected = append(injected, pngChunk{typ: "tEXt", data: payload.Bytes()})
		} else {
			var payload bytes.Buffer
			payload.Write(pngLatin1Bytes(k))
			payload.WriteByte(0)
			payload.WriteByte(0) // compression flag
			payload.WriteByte(0) // compression method
			payload.WriteByte(0) // language tag terminator
			payload.WriteByte(0) // translated keyword terminator
			payload.WriteString(val)
			injected = append(injected, pngChunk{typ: "iTXt", data: payload.Bytes()})
		}
	}

	// XMP iTXt
	if len(xmp) > 0 {
		var payload bytes.Buffer
		payload.WriteString(pngMetaXMPKeyword)
		payload.WriteByte(0)
		payload.WriteByte(0) // compression flag
		payload.WriteByte(0) // compression method
		payload.WriteByte(0) // language tag terminator
		payload.WriteByte(0) // translated keyword terminator
		payload.Write(xmp)
		injected = append(injected, pngChunk{typ: "iTXt", data: payload.Bytes()})
	}

	var out bytes.Buffer
	out.Write(pngMetaSignature)
	written := false
	writeInjected := func() {
		if written {
			return
		}
		for _, c := range injected {
			writePNGChunk(&out, c.typ, c.data)
		}
		written = true
	}
	if len(chunks) == 0 || chunks[0].typ != "IHDR" {
		writeInjected()
	}
	for _, c := range chunks {
		switch c.typ {
		case "iCCP", "eXIf", "tEXt", "zTXt", "iTXt":
			continue
		}
		writePNGChunk(&out, c.typ, c.data)
		if c.typ == "IHDR" {
			writeInjected()
		}
	}
	writeInjected()
	return out.Bytes(), nil, nil
}

func parsePNGChunks(data []byte) ([]pngChunk, error) {
	if len(data) < 8 || !bytes.Equal(data[:8], pngMetaSignature) {
		return nil, errors.New("invalid PNG data")
	}
	var chunks []pngChunk
	pos := 8
	for pos < len(data) {
		if pos+12 > len(data) {
			return nil, errors.New("truncated PNG chunk")
		}
		length := uint64(binary.BigEndian.Uint32(data[pos : pos+4]))
		if length > uint64(len(data)-pos-12) {
			return nil, errors.New("PNG chunk length out of bounds")
		}
		typ := string(data[pos+4 : pos+8])
		payload := data[pos+8 : pos+8+int(length)]
		chunks = append(chunks, pngChunk{typ: typ, data: payload})
		pos += 12 + int(length)
		if typ == "IEND" {
			break
		}
	}
	return chunks, nil
}

func writePNGChunk(out *bytes.Buffer, typ string, payload []byte) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	out.Write(lenBuf[:])
	out.WriteString(typ)
	out.Write(payload)
	crc := crc32.NewIEEE()
	crc.Write([]byte(typ))
	crc.Write(payload)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc.Sum32())
	out.Write(crcBuf[:])
}

func validPNGKeyword(k string) bool {
	if k == "" || len(k) > 79 {
		return false
	}
	for _, r := range k {
		if r == 0 || r > 0xFF {
			return false
		}
	}
	return true
}

func pngIsLatin1(s string) bool {
	for _, r := range s {
		if r == 0 || r > 0xFF {
			return false
		}
	}
	return true
}

func pngLatin1Bytes(s string) []byte {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		if r > 0xFF {
			r = '?'
		}
		out = append(out, byte(r))
	}
	return out
}
