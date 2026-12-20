package main

import (
	"bytes"
	"encoding/binary"
	"errors"
)

const (
	jpegMetaExifPrefix  = "Exif\x00\x00"
	jpegMetaXMPPrefix   = "http://ns.adobe.com/xap/1.0/\x00"
	jpegMetaICCPrefix   = "ICC_PROFILE\x00"
	jpegMetaIPTCPrefix  = "Photoshop 3.0\x00"
	jpegMetaMaxPayload  = 65533
	jpegMetaICCChunkMax = 65519
)

// ReadJPEGMetadata extracts EXIF, XMP, ICC and Photoshop/IPTC from a JPEG.
// Malformed segments are skipped and it never panics.
func ReadJPEGMetadata(data []byte) *Metadata {
	m := &Metadata{Texts: map[string]string{}}
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xD8 {
		return m
	}
	iccChunks := map[int][]byte{}
	iccTotal := 0
	pos := 2
	for pos < len(data) {
		if data[pos] != 0xFF {
			pos++
			continue
		}
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++
		if marker == 0x00 {
			continue
		}
		if marker == 0xD8 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if marker == 0xD9 || marker == 0xDA { // EOI or SOS: stop before entropy data
			break
		}
		if pos+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			break
		}
		payload := data[pos+2 : pos+segLen]
		pos += segLen

		switch marker {
		case 0xE1: // APP1
			if bytes.HasPrefix(payload, []byte(jpegMetaExifPrefix)) && len(m.EXIF) == 0 {
				m.EXIF = append([]byte(nil), payload[len(jpegMetaExifPrefix):]...)
			} else if bytes.HasPrefix(payload, []byte(jpegMetaXMPPrefix)) && len(m.XMP) == 0 {
				m.XMP = append([]byte(nil), payload[len(jpegMetaXMPPrefix):]...)
			}
		case 0xE2: // APP2
			if bytes.HasPrefix(payload, []byte(jpegMetaICCPrefix)) && len(payload) >= 14 {
				seq := int(payload[12])
				total := int(payload[13])
				if total >= 1 && seq >= 1 && seq <= total {
					iccChunks[seq] = append([]byte(nil), payload[14:]...)
					iccTotal = total
				}
			}
		case 0xED: // APP13
			if bytes.HasPrefix(payload, []byte(jpegMetaIPTCPrefix)) && m.IPTC == nil {
				m.IPTC = append([]byte(nil), payload[len(jpegMetaIPTCPrefix):]...)
			}
		}
	}
	if iccTotal > 0 && len(iccChunks) == iccTotal {
		var icc []byte
		ok := true
		for i := 1; i <= iccTotal; i++ {
			c, found := iccChunks[i]
			if !found {
				ok = false
				break
			}
			icc = append(icc, c...)
		}
		if ok {
			m.ICC = icc
		}
	}
	return m
}

// WriteJPEGMetadata inserts metadata segments immediately after SOI in front of
// the encoded JPEG data.
func WriteJPEGMetadata(jpegData []byte, meta *Metadata) ([]byte, []string, error) {
	if len(jpegData) < 2 || jpegData[0] != 0xFF || jpegData[1] != 0xD8 {
		return jpegData, nil, errors.New("invalid JPEG data")
	}
	var warnings []string
	var segs []byte
	addSegment := func(marker byte, payload []byte) {
		var hdr [4]byte
		hdr[0] = 0xFF
		hdr[1] = marker
		binary.BigEndian.PutUint16(hdr[2:4], uint16(len(payload)+2))
		segs = append(segs, hdr[:]...)
		segs = append(segs, payload...)
	}

	if meta != nil {
		if len(meta.EXIF) > 0 {
			exif := meta.EXIF
			if bytes.HasPrefix(exif, []byte(jpegMetaExifPrefix)) {
				exif = exif[len(jpegMetaExifPrefix):]
			}
			payload := make([]byte, 0, len(jpegMetaExifPrefix)+len(exif))
			payload = append(payload, jpegMetaExifPrefix...)
			payload = append(payload, exif...)
			if len(payload) > jpegMetaMaxPayload {
				stripped := StripEXIFASCII(exif, exifTagMake, exifTagModel)
				if len(stripped) > 0 {
					payload = payload[:0]
					payload = append(payload, jpegMetaExifPrefix...)
					payload = append(payload, stripped...)
				} else {
					payload = nil
				}
			}
			if len(payload) > jpegMetaMaxPayload {
				payload = nil
			}
			if payload != nil {
				addSegment(0xE1, payload)
			} else {
				warnings = append(warnings, "EXIF too large for JPEG; dropped")
			}
		}
		if len(meta.XMP) > 0 {
			payload := make([]byte, 0, len(jpegMetaXMPPrefix)+len(meta.XMP))
			payload = append(payload, jpegMetaXMPPrefix...)
			payload = append(payload, meta.XMP...)
			if len(payload) <= jpegMetaMaxPayload {
				addSegment(0xE1, payload)
			} else {
				warnings = append(warnings, "XMP too large for JPEG; dropped")
			}
		}
		if len(meta.ICC) > 0 {
			n := (len(meta.ICC) + jpegMetaICCChunkMax - 1) / jpegMetaICCChunkMax
			if n > 255 {
				warnings = append(warnings, "ICC profile too large for JPEG; dropped")
			} else {
				for i := 0; i < n; i++ {
					start := i * jpegMetaICCChunkMax
					end := start + jpegMetaICCChunkMax
					if end > len(meta.ICC) {
						end = len(meta.ICC)
					}
					chunk := meta.ICC[start:end]
					payload := make([]byte, 0, 14+len(chunk))
					payload = append(payload, jpegMetaICCPrefix...)
					payload = append(payload, byte(i+1), byte(n))
					payload = append(payload, chunk...)
					addSegment(0xE2, payload)
				}
			}
		}
		if len(meta.IPTC) > 0 {
			payload := make([]byte, 0, len(jpegMetaIPTCPrefix)+len(meta.IPTC))
			payload = append(payload, jpegMetaIPTCPrefix...)
			payload = append(payload, meta.IPTC...)
			if len(payload) <= jpegMetaMaxPayload {
				addSegment(0xED, payload)
			} else {
				warnings = append(warnings, "IPTC too large for JPEG; dropped")
			}
		}
	}

	out := make([]byte, 0, 2+len(segs)+len(jpegData)-2)
	out = append(out, 0xFF, 0xD8)
	out = append(out, segs...)
	out = append(out, jpegData[2:]...)
	return out, warnings, nil
}
