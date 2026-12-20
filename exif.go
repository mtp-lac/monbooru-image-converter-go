package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"sort"
	"strings"
	"unicode/utf16"
)

// EXIF/TIFF tag IDs used by the plugin.
const (
	exifTagMake            uint16 = 0x010F
	exifTagModel           uint16 = 0x0110
	exifTagOrientation     uint16 = 0x0112
	exifTagExifIFD         uint16 = 0x8769
	exifTagGPSIFD          uint16 = 0x8825
	exifTagUserComment     uint16 = 0x9286
	exifTagPixelXDimension uint16 = 0xA002
	exifTagPixelYDimension uint16 = 0xA003
	exifTagInteropIFD      uint16 = 0xA005
)

// TIFF field types.
const (
	tiffTypeByte      uint16 = 1
	tiffTypeASCII     uint16 = 2
	tiffTypeShort     uint16 = 3
	tiffTypeLong      uint16 = 4
	tiffTypeRational  uint16 = 5
	tiffTypeSByte     uint16 = 6
	tiffTypeUndefined uint16 = 7
	tiffTypeSShort    uint16 = 8
	tiffTypeSLong     uint16 = 9
	tiffTypeSRational uint16 = 10
	tiffTypeFloat     uint16 = 11
	tiffTypeDouble    uint16 = 12
	tiffTypeIFD       uint16 = 13
)

type exifEntry struct {
	tag   uint16
	typ   uint16
	count uint32
	raw   []byte
}

type exifIFD struct {
	entries []exifEntry
}

type exifDoc struct {
	order   binary.ByteOrder
	little  bool
	ifd0    *exifIFD
	exif    *exifIFD
	gps     *exifIFD
	interop *exifIFD
}

func exifTypeSize(typ uint16) int {
	switch typ {
	case tiffTypeByte, tiffTypeASCII, tiffTypeSByte, tiffTypeUndefined:
		return 1
	case tiffTypeShort, tiffTypeSShort:
		return 2
	case tiffTypeLong, tiffTypeSLong, tiffTypeFloat, tiffTypeIFD:
		return 4
	case tiffTypeRational, tiffTypeSRational, tiffTypeDouble:
		return 8
	default:
		return 0
	}
}

// parseEXIF parses a raw TIFF payload. It never panics and returns false when
// the header is unusable.
func parseEXIF(raw []byte) (*exifDoc, bool) {
	if len(raw) >= 6 && string(raw[:6]) == "Exif\x00\x00" {
		raw = raw[6:]
	}
	if len(raw) < 8 {
		return nil, false
	}
	var order binary.ByteOrder
	little := false
	switch string(raw[:2]) {
	case "II":
		order = binary.LittleEndian
		little = true
	case "MM":
		order = binary.BigEndian
	default:
		return nil, false
	}
	if order.Uint16(raw[2:4]) != 42 {
		return nil, false
	}
	off0 := uint64(order.Uint32(raw[4:8]))
	if off0 < 8 || off0+2 > uint64(len(raw)) {
		return nil, false
	}
	ifd0 := parseEXIFIFD(raw, order, int(off0))
	if ifd0 == nil {
		return nil, false
	}
	d := &exifDoc{order: order, little: little, ifd0: ifd0}
	if ptr := ifd0.find(exifTagExifIFD); ptr != nil {
		if o, ok := exifEntryLong(order, ptr); ok && o >= 8 && o+2 <= uint64(len(raw)) {
			if sub := parseEXIFIFD(raw, order, int(o)); sub != nil {
				d.exif = sub
				if iptr := sub.find(exifTagInteropIFD); iptr != nil {
					if io, ok := exifEntryLong(order, iptr); ok && io >= 8 && io+2 <= uint64(len(raw)) {
						d.interop = parseEXIFIFD(raw, order, int(io))
					}
				}
			}
		}
	}
	if ptr := ifd0.find(exifTagGPSIFD); ptr != nil {
		if o, ok := exifEntryLong(order, ptr); ok && o >= 8 && o+2 <= uint64(len(raw)) {
			d.gps = parseEXIFIFD(raw, order, int(o))
		}
	}
	return d, true
}

func exifEntryLong(order binary.ByteOrder, e *exifEntry) (uint64, bool) {
	if e == nil || len(e.raw) < 4 {
		return 0, false
	}
	return uint64(order.Uint32(e.raw[:4])), true
}

func parseEXIFIFD(raw []byte, order binary.ByteOrder, off int) *exifIFD {
	if off < 0 || off+2 > len(raw) {
		return nil
	}
	count := int(order.Uint16(raw[off : off+2]))
	pos := off + 2
	maxEntries := (len(raw) - pos) / 12
	if count > maxEntries {
		count = maxEntries
	}
	if count <= 0 {
		return &exifIFD{}
	}
	ifd := &exifIFD{entries: make([]exifEntry, 0, count)}
	for i := 0; i < count; i++ {
		p := pos + i*12
		e := exifEntry{
			tag:   order.Uint16(raw[p : p+2]),
			typ:   order.Uint16(raw[p+2 : p+4]),
			count: order.Uint32(raw[p+4 : p+8]),
		}
		valField := raw[p+8 : p+12]
		sz := exifTypeSize(e.typ)
		if sz == 0 {
			// Unknown type: keep the raw 4-byte value field untouched.
			e.raw = append([]byte(nil), valField...)
			ifd.entries = append(ifd.entries, e)
			continue
		}
		total := uint64(sz) * uint64(e.count)
		if total <= 4 {
			e.raw = append([]byte(nil), valField[:total]...)
			ifd.entries = append(ifd.entries, e)
			continue
		}
		valOff := uint64(order.Uint32(valField))
		if valOff >= uint64(len(raw)) {
			continue
		}
		avail := uint64(len(raw)) - valOff
		if total > avail {
			// Truncated value: clamp to what is present.
			e.count = uint32(avail / uint64(sz))
			total = uint64(e.count) * uint64(sz)
			if total == 0 {
				continue
			}
		}
		e.raw = append([]byte(nil), raw[int(valOff):int(valOff+total)]...)
		ifd.entries = append(ifd.entries, e)
	}
	return ifd
}

func (ifd *exifIFD) find(tag uint16) *exifEntry {
	if ifd == nil {
		return nil
	}
	for i := range ifd.entries {
		if ifd.entries[i].tag == tag {
			return &ifd.entries[i]
		}
	}
	return nil
}

func exifSetEntry(ifd *exifIFD, e exifEntry) {
	if ifd == nil {
		return
	}
	out := ifd.entries[:0]
	for _, x := range ifd.entries {
		if x.tag != e.tag {
			out = append(out, x)
		}
	}
	ifd.entries = append(out, e)
}

func exifRemoveEntry(ifd *exifIFD, tag uint16) {
	if ifd == nil {
		return
	}
	out := ifd.entries[:0]
	for _, x := range ifd.entries {
		if x.tag != tag {
			out = append(out, x)
		}
	}
	ifd.entries = out
}

func newExifDoc() *exifDoc {
	d := &exifDoc{order: binary.LittleEndian, little: true, ifd0: &exifIFD{}}
	exifSetEntry(d.ifd0, exifEntry{
		tag:   exifTagOrientation,
		typ:   tiffTypeShort,
		count: 1,
		raw:   d.shortBytes(1),
	})
	return d
}

func (d *exifDoc) shortBytes(v uint16) []byte {
	b := make([]byte, 2)
	d.order.PutUint16(b, v)
	return b
}

func (d *exifDoc) longBytes(v uint32) []byte {
	b := make([]byte, 4)
	d.order.PutUint32(b, v)
	return b
}

func exifCopyEntries(ifd *exifIFD) []exifEntry {
	if ifd == nil {
		return nil
	}
	out := make([]exifEntry, len(ifd.entries))
	copy(out, ifd.entries)
	return out
}

func exifFilterTags(entries []exifEntry, drop ...uint16) []exifEntry {
	out := entries[:0]
	for _, e := range entries {
		skip := false
		for _, t := range drop {
			if e.tag == t {
				skip = true
				break
			}
		}
		if !skip {
			out = append(out, e)
		}
	}
	return out
}

func exifAlign2(n int) int { return (n + 1) &^ 1 }

func exifEntryArea(n int) int { return 2 + 12*n + 4 }

func exifDataSize(entries []exifEntry) int {
	total := 0
	for _, e := range entries {
		if len(e.raw) > 4 {
			total += exifAlign2(len(e.raw))
		}
	}
	return total
}

func exifSortEntries(entries []exifEntry) {
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].tag < entries[j].tag })
}

// build serializes the document as a fresh TIFF payload. IFD1 (thumbnail) is
// intentionally dropped: every next-IFD pointer is written as zero.
func (d *exifDoc) build() []byte {
	if d == nil || d.ifd0 == nil {
		return nil
	}
	ifd0 := exifFilterTags(exifCopyEntries(d.ifd0), exifTagExifIFD, exifTagGPSIFD)
	exifIFD := exifFilterTags(exifCopyEntries(d.exif), exifTagInteropIFD)
	gps := exifCopyEntries(d.gps)
	interop := exifCopyEntries(d.interop)

	hasExif := len(exifIFD) > 0
	hasGps := len(gps) > 0
	hasInterop := hasExif && len(interop) > 0

	n0 := len(ifd0)
	if hasExif {
		n0++
	}
	if hasGps {
		n0++
	}
	ne := len(exifIFD)
	if hasInterop {
		ne++
	}

	var off uint64 = 8
	ifd0Off := off
	off += uint64(exifEntryArea(n0) + exifDataSize(ifd0))
	var exifOff, gpsOff, interopOff uint64
	if hasExif {
		exifOff = off
		off += uint64(exifEntryArea(ne) + exifDataSize(exifIFD))
	}
	if hasGps {
		gpsOff = off
		off += uint64(exifEntryArea(len(gps)) + exifDataSize(gps))
	}
	if hasInterop {
		interopOff = off
		off += uint64(exifEntryArea(len(interop)) + exifDataSize(interop))
	}
	if off > math.MaxUint32 {
		return nil
	}

	if hasExif {
		ifd0 = append(ifd0, exifEntry{tag: exifTagExifIFD, typ: tiffTypeLong, count: 1, raw: d.longBytes(uint32(exifOff))})
	}
	if hasGps {
		ifd0 = append(ifd0, exifEntry{tag: exifTagGPSIFD, typ: tiffTypeLong, count: 1, raw: d.longBytes(uint32(gpsOff))})
	}
	if hasInterop {
		exifIFD = append(exifIFD, exifEntry{tag: exifTagInteropIFD, typ: tiffTypeLong, count: 1, raw: d.longBytes(uint32(interopOff))})
	}
	exifSortEntries(ifd0)
	exifSortEntries(exifIFD)
	exifSortEntries(gps)
	exifSortEntries(interop)

	out := make([]byte, 0, int(off))
	if d.little {
		out = append(out, 'I', 'I')
	} else {
		out = append(out, 'M', 'M')
	}
	var hdr [6]byte
	d.order.PutUint16(hdr[0:2], 42)
	d.order.PutUint32(hdr[2:6], uint32(ifd0Off))
	out = append(out, hdr[:]...)

	out = appendEXIFIFD(out, d.order, uint32(ifd0Off), ifd0)
	if hasExif {
		out = appendEXIFIFD(out, d.order, uint32(exifOff), exifIFD)
	}
	if hasGps {
		out = appendEXIFIFD(out, d.order, uint32(gpsOff), gps)
	}
	if hasInterop {
		out = appendEXIFIFD(out, d.order, uint32(interopOff), interop)
	}
	if uint64(len(out)) != off {
		return nil
	}
	return out
}

func appendEXIFIFD(dst []byte, order binary.ByteOrder, baseOffset uint32, entries []exifEntry) []byte {
	entryArea := exifEntryArea(len(entries))
	dataStart := baseOffset + uint32(entryArea)
	var cnt [2]byte
	order.PutUint16(cnt[:], uint16(len(entries)))
	dst = append(dst, cnt[:]...)

	data := make([]byte, 0, exifDataSize(entries))
	valOff := uint64(dataStart)
	for _, e := range entries {
		var hdr [8]byte
		order.PutUint16(hdr[0:2], e.tag)
		order.PutUint16(hdr[2:4], e.typ)
		order.PutUint32(hdr[4:8], e.count)
		dst = append(dst, hdr[:]...)
		var field [4]byte
		if len(e.raw) <= 4 {
			copy(field[:], e.raw)
		} else {
			order.PutUint32(field[:], uint32(valOff))
			data = append(data, e.raw...)
			if len(e.raw)%2 == 1 {
				data = append(data, 0)
			}
			valOff = uint64(dataStart) + uint64(len(data))
		}
		dst = append(dst, field[:]...)
	}
	// Next IFD pointer: always zero (drops IFD1).
	dst = append(dst, 0, 0, 0, 0)
	dst = append(dst, data...)
	return dst
}

// EXIFOrientation returns the IFD0 Orientation value (1..8), or 1 when the tag
// is missing, out of range, or the payload is malformed.
func EXIFOrientation(raw []byte) int {
	d, ok := parseEXIF(raw)
	if !ok {
		return 1
	}
	e := d.ifd0.find(exifTagOrientation)
	if e == nil || len(e.raw) < 2 {
		return 1
	}
	var v uint16
	switch e.typ {
	case tiffTypeShort:
		v = d.order.Uint16(e.raw[:2])
	case tiffTypeLong:
		if len(e.raw) >= 4 {
			v = uint16(d.order.Uint32(e.raw[:4]))
		}
	default:
		v = d.order.Uint16(e.raw[:2])
	}
	if v < 1 || v > 8 {
		return 1
	}
	return int(v)
}

// EXIFUserComment decodes the ExifIFD UserComment tag using the charset
// prefixes Monbooru understands.
func EXIFUserComment(raw []byte) string {
	d, ok := parseEXIF(raw)
	if !ok {
		return ""
	}
	var e *exifEntry
	if d.exif != nil {
		e = d.exif.find(exifTagUserComment)
	}
	if e == nil {
		e = d.ifd0.find(exifTagUserComment)
	}
	if e == nil || len(e.raw) == 0 {
		return ""
	}
	return decodeEXIFUserComment(e.raw)
}

func decodeEXIFUserComment(uc []byte) string {
	if len(uc) == 0 {
		return ""
	}
	if len(uc) >= 8 && string(uc[:8]) == "ASCII\x00\x00\x00" {
		return strings.TrimRight(string(uc[8:]), "\x00")
	}
	if len(uc) >= 8 && string(uc[:8]) == "UNICODE\x00" {
		return decodeEXIFUTF16(uc[8:])
	}
	if len(uc) >= 8 && exifAllZero(uc[:8]) {
		return strings.TrimRight(string(uc[8:]), "\x00")
	}
	return strings.TrimRight(string(uc), "\x00")
}

func exifAllZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func decodeEXIFUTF16(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	bigEndian := true
	if len(b) >= 2 {
		if b[0] == 0xFF && b[1] == 0xFE {
			bigEndian = false
			b = b[2:]
		} else if b[0] == 0xFE && b[1] == 0xFF {
			bigEndian = true
			b = b[2:]
		} else {
			evenZero, oddZero := 0, 0
			for i, c := range b {
				if c == 0 {
					if i%2 == 0 {
						evenZero++
					} else {
						oddZero++
					}
				}
			}
			if oddZero > evenZero {
				bigEndian = false
			}
		}
	}
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		var u uint16
		if bigEndian {
			u = uint16(b[i])<<8 | uint16(b[i+1])
		} else {
			u = uint16(b[i+1])<<8 | uint16(b[i])
		}
		units = append(units, u)
	}
	s := string(utf16.Decode(units))
	return strings.TrimRight(s, "\x00")
}

func encodeEXIFUserComment(text string) []byte {
	ascii := true
	for _, r := range text {
		if r > 0x7F {
			ascii = false
			break
		}
	}
	if ascii {
		out := make([]byte, 0, 8+len(text))
		out = append(out, "ASCII\x00\x00\x00"...)
		out = append(out, text...)
		return out
	}
	units := utf16.Encode([]rune(text))
	out := make([]byte, 8+2*len(units))
	copy(out, "UNICODE\x00")
	for i, u := range units {
		binary.BigEndian.PutUint16(out[8+2*i:], u)
	}
	return out
}

// EXIFASCII reads an ASCII tag (e.g. Make 0x010F, Model 0x0110) up to the first
// NUL. Sub-IFDs are searched when the tag is not present in IFD0.
func EXIFASCII(raw []byte, tag uint16) string {
	d, ok := parseEXIF(raw)
	if !ok {
		return ""
	}
	var e *exifEntry
	for _, ifd := range []*exifIFD{d.ifd0, d.exif, d.gps, d.interop} {
		if e = ifd.find(tag); e != nil {
			break
		}
	}
	if e == nil {
		return ""
	}
	b := e.raw
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// SetEXIFUserComment sets or replaces UserComment in the Exif IFD, creating a
// minimal little-endian EXIF document when raw is nil or unparseable.
func SetEXIFUserComment(raw []byte, text string) []byte {
	d, ok := parseEXIF(raw)
	if !ok {
		d = newExifDoc()
	}
	d.exif = d.newExifIFD()
	exifRemoveEntry(d.ifd0, exifTagUserComment)
	exifRemoveEntry(d.gps, exifTagUserComment)
	exifRemoveEntry(d.interop, exifTagUserComment)
	enc := encodeEXIFUserComment(text)
	exifSetEntry(d.exif, exifEntry{
		tag:   exifTagUserComment,
		typ:   tiffTypeUndefined,
		count: uint32(len(enc)),
		raw:   enc,
	})
	return d.build()
}

func (d *exifDoc) newExifIFD() *exifIFD {
	if d.exif == nil {
		d.exif = &exifIFD{}
	}
	return d.exif
}

// SetEXIFASCII sets or replaces an ASCII tag in IFD0. Empty text removes the
// tag (returning nil when no document existed).
func SetEXIFASCII(raw []byte, tag uint16, text string) []byte {
	if i := strings.IndexByte(text, 0); i >= 0 {
		text = text[:i]
	}
	d, ok := parseEXIF(raw)
	if !ok {
		if text == "" {
			return nil
		}
		d = newExifDoc()
	}
	for _, ifd := range []*exifIFD{d.ifd0, d.exif, d.gps, d.interop} {
		exifRemoveEntry(ifd, tag)
	}
	if text == "" {
		return d.build()
	}
	val := make([]byte, len(text)+1)
	copy(val, text)
	exifSetEntry(d.ifd0, exifEntry{
		tag:   tag,
		typ:   tiffTypeASCII,
		count: uint32(len(val)),
		raw:   val,
	})
	return d.build()
}

// NormalizeEXIF sets Orientation to 1, updates PixelXDimension/PixelYDimension
// in the Exif IFD (creating it if needed), and drops IFD1. Nil raw returns nil.
func NormalizeEXIF(raw []byte, width, height int) []byte {
	if len(raw) == 0 {
		return nil
	}
	d, ok := parseEXIF(raw)
	if !ok {
		return nil
	}
	exifSetEntry(d.ifd0, exifEntry{
		tag:   exifTagOrientation,
		typ:   tiffTypeShort,
		count: 1,
		raw:   d.shortBytes(1),
	})
	if width > 0 || height > 0 {
		if d.exif == nil {
			d.exif = &exifIFD{}
		}
		if width > 0 && uint64(width) <= math.MaxUint32 {
			exifSetEntry(d.exif, exifEntry{
				tag:   exifTagPixelXDimension,
				typ:   tiffTypeLong,
				count: 1,
				raw:   d.longBytes(uint32(width)),
			})
		}
		if height > 0 && uint64(height) <= math.MaxUint32 {
			exifSetEntry(d.exif, exifEntry{
				tag:   exifTagPixelYDimension,
				typ:   tiffTypeLong,
				count: 1,
				raw:   d.longBytes(uint32(height)),
			})
		}
	}
	return d.build()
}

// StripEXIFASCII rebuilds the EXIF payload without the given ASCII tags,
// preserving every other tag and sub-IFD.
func StripEXIFASCII(raw []byte, tags ...uint16) []byte {
	if len(raw) == 0 {
		return nil
	}
	d, ok := parseEXIF(raw)
	if !ok {
		return nil
	}
	for _, tag := range tags {
		for _, ifd := range []*exifIFD{d.ifd0, d.exif, d.gps, d.interop} {
			exifRemoveEntry(ifd, tag)
		}
	}
	return d.build()
}
