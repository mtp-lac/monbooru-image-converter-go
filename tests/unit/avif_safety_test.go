package main

import (
	"encoding/binary"
	"testing"
	"time"
)

func oversizedAVIFBox() []byte {
	data := append(formatsAVIFBox("avif"), []byte("\x00\x00\x00\x01free")...)
	return binary.BigEndian.AppendUint64(data, ^uint64(15))
}

func TestAVIFAnimationRejectsOversizedBox(t *testing.T) {
	done := make(chan bool, 1)
	go func() { done <- avifAnimated(oversizedAVIFBox()) }()
	select {
	case animated := <-done:
		if animated {
			t.Fatal("unexpected animation")
		}
	case <-time.After(time.Second):
		t.Fatal("box walk did not terminate")
	}
}

func TestAVIFLocationTable(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		sizes, baseIndex, count byte
		data                    []byte
		valid                   bool
	}{
		{"empty", 0, 0, 0, nil, true},
		{"no progress", 0, 0, 3, nil, false},
		{"truncated", 0x11, 0, 2, []byte{1, 2}, false},
		{"offset too wide", 0x90, 0, 0, nil, false},
		{"length too wide", 9, 0, 0, nil, false},
		{"base too wide", 0, 0x90, 0, nil, false},
		{"index too wide", 0, 9, 0, nil, false},
		{"all fields", 0x11, 0x11, 1, []byte{3, 1, 2}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte{1, 0, 0, 0, tc.sizes, tc.baseIndex, 0, 1, 0, 7, 0, 0, 0, 0}
			data = append(data, make([]byte, tc.baseIndex>>4)...)
			data = append(data, 0, tc.count)
			item, ok := avifParseIloc(append(data, tc.data...))[7]
			if ok != tc.valid || (ok && len(item.extents) != int(tc.count)) {
				t.Fatalf("item = %+v, present = %v", item, ok)
			}
		})
	}
	// The malformed first item has no extent bytes to skip. Keep the next item.
	items := avifParseIloc([]byte{0, 0, 0, 0, 0, 0, 0, 2, 0, 1, 0, 0, 0, 3, 0, 2, 0, 0, 0, 0})
	if _, ok := items[2]; !ok || len(items) != 1 {
		t.Fatalf("items = %v", items)
	}
}

func TestAVIFItemBounds(t *testing.T) {
	for _, tc := range []struct {
		name    string
		method  uint16
		base    uint64
		extents []avifExtent
		want    string
	}{
		{"file offset overflow", 0, ^uint64(0), []avifExtent{{1, 1}}, ""},
		{"idat offset overflow", 1, ^uint64(0) - 1, []avifExtent{{2, 1}}, ""},
		{"idat base overflow", 1, ^uint64(0), []avifExtent{{0, 1}}, ""},
		{"over file budget", 0, 0, []avifExtent{{0, 3}, {1, 2}}, ""},
		{"at file budget", 0, 0, []avifExtent{{0, 2}, {1, 2}}, "abbc"},
		{"relative", 1, 1, []avifExtent{{1, 1}}, "d"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := avifReadItemData([]byte("abcd"), avifIlocItem{tc.method, tc.base, tc.extents}, 1)
			if string(got) != tc.want || (tc.want == "" && got != nil) {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func FuzzAVIFAnimated(f *testing.F) {
	f.Add(oversizedAVIFBox())
	f.Add(formatsAVIFBox("avis"))
	f.Add(formatsAVIFBox("avif"))
	f.Fuzz(func(t *testing.T, data []byte) { avifAnimated(data) })
}

func FuzzAVIFParseIloc(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0, 0, 0, 0, 1, 0, 1, 0, 0, 0, 3})
	f.Add([]byte{0, 0, 0, 0, 0x11, 0, 0, 1, 0, 1, 0, 0, 0, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		count := 0
		for _, item := range avifParseIloc(data) {
			count += len(item.extents)
		}
		if count > len(data) {
			t.Fatal("extent count exceeds input size")
		}
	})
}

func FuzzReadAVIFMetadata(f *testing.F) {
	f.Add(oversizedAVIFBox())
	f.Add(formatsISOMBox("meta", append(make([]byte, 4), formatsISOMBox("iloc", make([]byte, 8))...)))
	f.Fuzz(func(t *testing.T, data []byte) {
		m := ReadAVIFMetadata(data)
		if m == nil || m.Texts == nil || len(m.EXIF) > len(data) || len(m.XMP) > len(data) || len(m.ICC) > len(data) {
			t.Fatal("invalid metadata result")
		}
	})
}
