package main

import (
	"bytes"
	"encoding/binary"
)

type bmffBox struct {
	typ          string
	content      []byte
	contentStart int // offset into the slice passed to bmffParseBoxes
	boxEnd       int
}

// bmffParseBoxes walks a sequence of ISO BMFF boxes in data[start:end]. It is
// fully bounds-checked and stops at the first malformed box header.
func bmffParseBoxes(data []byte, start, end int) []bmffBox {
	if start < 0 {
		start = 0
	}
	if end > len(data) {
		end = len(data)
	}
	var out []bmffBox
	pos := start
	for pos+8 <= end {
		size32 := binary.BigEndian.Uint32(data[pos : pos+4])
		typ := string(data[pos+4 : pos+8])
		header := 8
		var size uint64
		switch size32 {
		case 0:
			size = uint64(end - pos)
		case 1:
			if pos+16 > end {
				return out
			}
			size = binary.BigEndian.Uint64(data[pos+8 : pos+16])
			header = 16
		default:
			size = uint64(size32)
		}
		if size < uint64(header) || size > uint64(end-pos) {
			break
		}
		cs := pos + header
		be := pos + int(size)
		out = append(out, bmffBox{typ: typ, content: data[cs:be], contentStart: cs, boxEnd: be})
		pos = be
	}
	return out
}

type avifItemInfo struct {
	id          uint32
	typ         string
	contentType string
}

type avifExtent struct {
	offset uint64
	length uint64
}

type avifIlocItem struct {
	constructionMethod uint16
	baseOffset         uint64
	extents            []avifExtent
}

func avifReadCString(c []byte, pos int) (string, int, bool) {
	if pos < 0 || pos > len(c) {
		return "", pos, false
	}
	i := bytes.IndexByte(c[pos:], 0)
	if i < 0 {
		return "", pos, false
	}
	return string(c[pos : pos+i]), pos + i + 1, true
}

func avifParseInfe(c []byte) (avifItemInfo, bool) {
	if len(c) < 4 {
		return avifItemInfo{}, false
	}
	ver := c[0]
	pos := 4
	info := avifItemInfo{}
	if ver == 0 || ver == 1 {
		if pos+4 > len(c) {
			return avifItemInfo{}, false
		}
		info.id = uint32(binary.BigEndian.Uint16(c[pos : pos+2]))
		pos += 4                            // item_ID + item_protection_index
		_, p, ok := avifReadCString(c, pos) // item_name
		if !ok {
			return avifItemInfo{}, false
		}
		pos = p
		ct, p, ok := avifReadCString(c, pos) // content_type
		if !ok {
			return avifItemInfo{}, false
		}
		info.typ = "mime"
		info.contentType = ct
		_ = p
		return info, true
	}
	switch ver {
	case 2:
		if pos+2 > len(c) {
			return avifItemInfo{}, false
		}
		info.id = uint32(binary.BigEndian.Uint16(c[pos : pos+2]))
		pos += 2
	case 3:
		if pos+4 > len(c) {
			return avifItemInfo{}, false
		}
		info.id = binary.BigEndian.Uint32(c[pos : pos+4])
		pos += 4
	default:
		return avifItemInfo{}, false
	}
	if pos+2+4 > len(c) {
		return avifItemInfo{}, false
	}
	pos += 2 // item_protection_index
	info.typ = string(c[pos : pos+4])
	pos += 4
	_, p, ok := avifReadCString(c, pos) // item_name
	if !ok {
		return avifItemInfo{}, false
	}
	pos = p
	if info.typ == "mime" {
		ct, p, ok := avifReadCString(c, pos)
		if !ok {
			return avifItemInfo{}, false
		}
		info.contentType = ct
		pos = p
	}
	return info, true
}

func avifReadUintBE(b []byte, n int) (uint64, bool) {
	if n == 0 {
		return 0, true
	}
	if n < 0 || n > 8 || len(b) < n {
		return 0, false
	}
	var v uint64
	for i := 0; i < n; i++ {
		v = v<<8 | uint64(b[i])
	}
	return v, true
}

func avifParseIloc(c []byte) map[uint32]avifIlocItem {
	res := map[uint32]avifIlocItem{}
	if len(c) < 4 {
		return res
	}
	ver := c[0]
	pos := 4
	if pos+2 > len(c) {
		return res
	}
	sizes0 := c[pos]
	sizes1 := c[pos+1]
	pos += 2
	offsetSize := int(sizes0 >> 4)
	lengthSize := int(sizes0 & 0x0F)
	baseOffsetSize := int(sizes1 >> 4)
	indexSize := 0
	if ver == 1 || ver == 2 {
		indexSize = int(sizes1 & 0x0F)
	}
	if offsetSize > 8 || lengthSize > 8 || baseOffsetSize > 8 || indexSize > 8 {
		return res
	}
	extentBytes := indexSize + offsetSize + lengthSize
	var itemCount uint32
	if ver < 2 {
		if pos+2 > len(c) {
			return res
		}
		itemCount = uint32(binary.BigEndian.Uint16(c[pos : pos+2]))
		pos += 2
	} else {
		if pos+4 > len(c) {
			return res
		}
		itemCount = binary.BigEndian.Uint32(c[pos : pos+4])
		pos += 4
	}
	for i := uint32(0); i < itemCount; i++ {
		var id uint32
		if ver < 2 {
			if pos+2 > len(c) {
				break
			}
			id = uint32(binary.BigEndian.Uint16(c[pos : pos+2]))
			pos += 2
		} else {
			if pos+4 > len(c) {
				break
			}
			id = binary.BigEndian.Uint32(c[pos : pos+4])
			pos += 4
		}
		var method uint16
		if ver == 1 || ver == 2 {
			if pos+2 > len(c) {
				break
			}
			method = binary.BigEndian.Uint16(c[pos:pos+2]) & 0x000F
			pos += 2
		}
		if pos+2 > len(c) {
			break
		}
		pos += 2 // data_reference_index
		bo, ok := avifReadUintBE(c[pos:], baseOffsetSize)
		if !ok {
			break
		}
		pos += baseOffsetSize
		if pos+2 > len(c) {
			break
		}
		extCount := int(binary.BigEndian.Uint16(c[pos : pos+2]))
		pos += 2
		if extCount > 0 {
			if extentBytes == 0 {
				continue
			}
			if extCount > (len(c)-pos)/extentBytes {
				break
			}
		}
		item := avifIlocItem{constructionMethod: method, baseOffset: bo}
		// The field widths and complete list have been checked above.
		for j := 0; j < extCount; j++ {
			pos += indexSize
			eo, _ := avifReadUintBE(c[pos:], offsetSize)
			pos += offsetSize
			el, _ := avifReadUintBE(c[pos:], lengthSize)
			pos += lengthSize
			item.extents = append(item.extents, avifExtent{offset: eo, length: el})
		}
		res[id] = item
	}
	return res
}

func avifReadItemData(file []byte, it avifIlocItem, idatStart int) []byte {
	limit := uint64(len(file))
	base := it.baseOffset
	if base > limit {
		return nil
	}
	switch it.constructionMethod {
	case 0: // Absolute file offset.
	case 1:
		if idatStart < 0 || uint64(idatStart) > limit-base {
			return nil
		}
		base += uint64(idatStart)
	default:
		return nil
	}
	var out []byte
	for _, ex := range it.extents {
		if ex.length == 0 {
			continue
		}
		if ex.offset > limit-base {
			return nil
		}
		start := base + ex.offset
		// Overlapping extents must not expand an item beyond the file size.
		if ex.length > limit-start || ex.length > limit-uint64(len(out)) {
			return nil
		}
		out = append(out, file[start:start+ex.length]...)
	}
	return out
}

// ReadAVIFMetadata extracts EXIF, XMP and ICC from an AVIF/HEIF file by
// parsing its ISO BMFF boxes. All offsets are bounds-checked.
func ReadAVIFMetadata(data []byte) *Metadata {
	m := &Metadata{Texts: map[string]string{}}
	top := bmffParseBoxes(data, 0, len(data))
	var metaBox *bmffBox
	for i := range top {
		if top[i].typ == "meta" {
			metaBox = &top[i]
			break
		}
	}
	if metaBox == nil || len(metaBox.content) < 4 {
		return m
	}
	// meta is a FullBox: version + flags precede its child boxes.
	children := bmffParseBoxes(data, metaBox.contentStart+4, metaBox.boxEnd)

	idatStart := -1
	for _, b := range children {
		if b.typ == "idat" {
			idatStart = b.contentStart
			break
		}
	}
	if idatStart < 0 {
		for _, b := range top {
			if b.typ == "idat" {
				idatStart = b.contentStart
				break
			}
		}
	}

	var items []avifItemInfo
	iloc := map[uint32]avifIlocItem{}
	for _, b := range children {
		switch b.typ {
		case "iinf":
			c := b.content
			if len(c) < 4 {
				continue
			}
			ver := c[0]
			pos := 4
			if ver == 0 {
				if pos+2 > len(c) {
					continue
				}
				pos += 2 // entry_count
			} else {
				if pos+4 > len(c) {
					continue
				}
				pos += 4 // entry_count
			}
			for _, ib := range bmffParseBoxes(c, pos, len(c)) {
				if ib.typ != "infe" {
					continue
				}
				if info, ok := avifParseInfe(ib.content); ok {
					items = append(items, info)
				}
			}
		case "iloc":
			iloc = avifParseIloc(b.content)
		}
	}

	var exifID, xmpID uint32
	hasExif, hasXMP := false, false
	for _, it := range items {
		switch it.typ {
		case "Exif":
			if !hasExif {
				exifID = it.id
				hasExif = true
			}
		case "mime":
			if it.contentType == "application/rdf+xml" && !hasXMP {
				xmpID = it.id
				hasXMP = true
			}
		}
	}
	if hasExif {
		if it, ok := iloc[exifID]; ok {
			payload := avifReadItemData(data, it, idatStart)
			if len(payload) >= 4 {
				off := uint64(binary.BigEndian.Uint32(payload[:4]))
				start := 4 + off
				if start >= uint64(len(payload)) {
					start = 4
				}
				exif := payload[start:]
				if bytes.HasPrefix(exif, []byte("Exif\x00\x00")) {
					exif = exif[6:]
				}
				if len(exif) > 0 {
					m.EXIF = append([]byte(nil), exif...)
				}
			}
		}
	}
	if hasXMP {
		if it, ok := iloc[xmpID]; ok {
			if payload := avifReadItemData(data, it, idatStart); len(payload) > 0 {
				m.XMP = append([]byte(nil), payload...)
			}
		}
	}

	for _, b := range children {
		if b.typ != "iprp" {
			continue
		}
		for _, ib := range bmffParseBoxes(b.content, 0, len(b.content)) {
			if ib.typ != "ipco" {
				continue
			}
			for _, cb := range bmffParseBoxes(ib.content, 0, len(ib.content)) {
				if cb.typ != "colr" || len(cb.content) < 4 {
					continue
				}
				switch string(cb.content[:4]) {
				case "prof", "rICC":
					icc := cb.content[4:]
					if len(icc) > 0 && len(m.ICC) == 0 {
						m.ICC = append([]byte(nil), icc...)
					}
				case "nclx":
					// 4-byte type + 3 big-endian uint16 + 1 range byte.
					if len(cb.content) >= 11 && m.CICP == nil {
						c := cb.content
						m.CICP = &CICP{
							Primaries: binary.BigEndian.Uint16(c[4:6]),
							Transfer:  binary.BigEndian.Uint16(c[6:8]),
							Matrix:    binary.BigEndian.Uint16(c[8:10]),
							FullRange: c[10]&0x80 != 0,
						}
					}
				}
			}
		}
	}
	return m
}
