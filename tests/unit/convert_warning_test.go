package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	monplug "github.com/monbooru/registry/sdk/go"
)

const (
	removedExtraPNGTextWarning = "extra PNG text chunks are kept only in PNG"
	keptGRAYICCWarn            = "GRAY ICC profile dropped (output is RGB)"
)

// extraTextAndGRAYICCPNG builds a PNG with both an extra text chunk that
// non-PNG targets cannot carry and a GRAY ICC profile that PrepareMetadata
// drops with a warning. The ICC warning is the control: it must still reach
// every completion path after the text-chunk warning was retired.
func extraTextAndGRAYICCPNG(t *testing.T) []byte {
	t.Helper()
	data, _, err := WritePNGMetadata(metaTestPNG(t), &Metadata{
		ICC:   metaTestICC("GRAY"),
		Texts: map[string]string{"Comment": "extra chunk"},
	})
	if err != nil {
		t.Fatalf("WritePNGMetadata: %v", err)
	}
	return data
}

func warningTestInfo() ImageInfo {
	return ImageInfo{ID: 1, FileType: "png", Width: 8, Height: 6}
}

// newWarningTestPlugin serves the image record and file through a fake
// Monbooru so the popup and relay handlers run against the same fixture.
func newWarningTestPlugin(t *testing.T, file []byte) *plugin {
	t.Helper()
	f := &fakeMonbooru{file: file}
	inner := f.handler(t)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/images/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1,"file_type":"png","width":8,"height":6,"file_size":123,"source_type":""}`))
	})
	mux.Handle("/", inner)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	p := &plugin{Plugin: monplug.New()}
	p.URL = srv.URL
	p.DataDir = t.TempDir()
	p.state.Store(&runtimeState{cfg: defaultConfig()})
	return p
}

func assertNoDroppedExtraPNGWarning(t *testing.T, where, text string, warnings []string) {
	t.Helper()
	if strings.Contains(text, removedExtraPNGTextWarning) || metaTestHasWarning(warnings, removedExtraPNGTextWarning) {
		t.Fatalf("%s still reports the removed extra PNG text warning: warnings=%v text=%q", where, warnings, text)
	}
}

func assertKeptICCWarn(t *testing.T, where, text string, warnings []string) {
	t.Helper()
	if warnings != nil && !metaTestHasWarning(warnings, keptGRAYICCWarn) {
		t.Fatalf("%s lost the unrelated ICC warning: warnings=%v", where, warnings)
	}
	if text != "" && !strings.Contains(text, keptGRAYICCWarn) {
		t.Fatalf("%s lost the unrelated ICC warning in %q", where, text)
	}
}

// A direct sync conversion is what the quick/batch relay runs for one small
// image; neither its result nor the background task summary built from it may
// repeat the retired text-chunk warning.
func TestConvertNeverReportsDroppedExtraPNGTextChunks(t *testing.T) {
	c, f := newTestConverter(t, Toolchain{}, false)
	f.mu.Lock()
	f.file = extraTextAndGRAYICCPNG(t)
	f.mu.Unlock()
	info := warningTestInfo()
	res, err := c.Convert(context.Background(), ConvertRequest{
		Gallery:   "g",
		ImageID:   1,
		Target:    FormatWebP,
		Quality:   80,
		LockRatio: true,
		SkipSame:  true,
		Info:      &info,
	})
	if err != nil {
		t.Fatalf("Convert: %v", err)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("conversion dropped the ICC warning too")
	}
	assertNoDroppedExtraPNGWarning(t, "sync conversion", "", res.Warnings)
	assertKeptICCWarn(t, "sync conversion warnings", "", res.Warnings)

	reply := replyForResult(res)
	assertNoDroppedExtraPNGWarning(t, "sync reply", reply.Message, nil)
	assertKeptICCWarn(t, "sync reply", reply.Message, nil)

	summary := taskSummary(1, 0, 0, "WebP", false, "", "", "#1: "+res.Warnings[0])
	assertNoDroppedExtraPNGWarning(t, "task summary", summary, nil)
	assertKeptICCWarn(t, "task summary", summary, nil)
}

// The Convert popup goes through convertImage and replyForResult.
func TestPopupConversionNeverReportsDroppedExtraPNGTextChunks(t *testing.T) {
	p := newWarningTestPlugin(t, extraTextAndGRAYICCPNG(t))
	form := monplug.Settings{"format": "webp", "quality": float64(80), "ratio": true}
	reply, err := p.convertImage(context.Background(), "g", 1, warningTestInfo(), form)
	if err != nil {
		t.Fatalf("convertImage: %v", err)
	}
	if reply.Warn {
		t.Fatalf("popup conversion was refused: %q", reply.Message)
	}
	if !strings.Contains(reply.Message, "Converted to WebP") {
		t.Fatalf("popup reply = %q, want a conversion notice", reply.Message)
	}
	assertNoDroppedExtraPNGWarning(t, "popup reply", reply.Message, nil)
	assertKeptICCWarn(t, "popup reply", reply.Message, nil)
}

// The quick/batch relay handler is the non-popup completion path.
func TestQuickConversionNeverReportsDroppedExtraPNGTextChunks(t *testing.T) {
	p := newWarningTestPlugin(t, extraTextAndGRAYICCPNG(t))
	handler := p.quickHandler(FormatWebP)
	reply, err := handler(context.Background(), monplug.Click{
		Gallery: "g",
		Scope:   monplug.Scope{ImageIDs: []int64{1}},
	})
	if err != nil {
		t.Fatalf("quickHandler: %v", err)
	}
	if reply.Warn {
		t.Fatalf("quick conversion was refused: %q", reply.Message)
	}
	if !strings.Contains(reply.Message, "Converted to WebP") {
		t.Fatalf("quick reply = %q, want a conversion notice", reply.Message)
	}
	assertNoDroppedExtraPNGWarning(t, "quick reply", reply.Message, nil)
	assertKeptICCWarn(t, "quick reply", reply.Message, nil)
}
