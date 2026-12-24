package main

import (
	"context"
	"testing"
)

func TestConvertPopupSuppressesExtraPNGWarning(t *testing.T) {
	withExtra, _, err := WritePNGMetadata(metaTestPNG(t), &Metadata{Texts: map[string]string{
		"Comment": "extra chunk",
	}})
	if err != nil {
		t.Fatalf("WritePNGMetadata: %v", err)
	}
	c, f := newTestConverter(t, Toolchain{}, false)
	f.mu.Lock()
	f.file = withExtra
	f.mu.Unlock()
	info := ImageInfo{ID: 1, FileType: "png", Width: 8, Height: 6}
	req := ConvertRequest{
		Gallery:   "g",
		ImageID:   1,
		Target:    FormatWebP,
		Quality:   80,
		LockRatio: true,
		SkipSame:  true,
		Info:      &info,
	}

	res, err := c.Convert(context.Background(), req)
	if err != nil {
		t.Fatalf("Convert without popup note: %v", err)
	}
	if !metaTestHasWarning(res.Warnings, extraPNGTextWarning) {
		t.Fatalf("quick/batch warning missing: %v", res.Warnings)
	}

	req.ExtraPNGWarningInUI = true
	res, err = c.Convert(context.Background(), req)
	if err != nil {
		t.Fatalf("Convert with popup note: %v", err)
	}
	if metaTestHasWarning(res.Warnings, extraPNGTextWarning) {
		t.Fatalf("popup conversion repeated the warning: %v", res.Warnings)
	}
}
