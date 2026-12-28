package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	monplug "github.com/monbooru/registry/sdk/go"
)

func selectionKey(t *testing.T, p *plugin, base string, ids []int64) string {
	t.Helper()
	p.Name = "image-converter-go"
	reply, err := p.selectionLink(t.Context(), monplug.Click{Gallery: "art", Scope: monplug.Scope{ImageIDs: ids}})
	_, key, ok := strings.Cut(reply.Message, base+"/plugins/image-converter-go/selection/")
	if err != nil || reply.Warn || reply.Refresh || !ok || key == "" || len([]rune(reply.Message)) > 200 {
		t.Fatalf("selection link: %+v, %v", reply, err)
	}
	return key
}

func requestSelection(p *plugin, key, method, data string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/selection/"+key, strings.NewReader(data))
	r.SetPathValue("key", key)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	p.selectionPage(w, r)
	return w
}

func TestSelectionFormSingle(t *testing.T) {
	p := newWarningTestPlugin(t, metaTestPNG(t))
	key := selectionKey(t, p, p.URL, []int64{1})
	w := requestSelection(p, key, "GET", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "Convert image #1") || !strings.Contains(w.Body.String(), "8×6") {
		t.Fatal(w.Body.String())
	}
	w = requestSelection(p, key, "POST", "format=png&quality=80")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "alert warn") {
		t.Fatal("same-format refusal should keep the form")
	}
	for _, want := range []int{303, 410} {
		w = requestSelection(p, key, "POST", "format=webp&quality=80&width=4&ratio=1")
		if w.Code != want {
			t.Fatalf("got status %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
}

func TestSelectionFormBatch(t *testing.T) {
	p := &plugin{Plugin: monplug.New()}
	p.applySettings(monplug.Settings{"monbooru_url": "https://gallery.example/", "format": "jpeg", "quality": float64(73), "allow_recipe_loss": true})
	ids := []int64{11, 29}
	key := selectionKey(t, p, "https://gallery.example", ids)
	ids[0] = 99
	item := p.selections.pending[key]
	if item.gallery != "art" || item.ids[0] != 11 {
		t.Fatal("selection changed after click")
	}
	page := requestSelection(p, key, "GET", "").Body.String()
	for _, want := range []string{"Convert 2 selected images", "Convert 2 images", `value="jpeg" selected`, `value="73"`, `name="allow_recipe_loss">`, "Checked per image"} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
	w := requestSelection(p, key, "POST", "format=avif&width=640&quality=101")
	if !strings.Contains(w.Body.String(), "quality must be 1-100") || !strings.Contains(w.Body.String(), `value="640"`) || item.busy {
		t.Fatal("refused batch should allow corrections")
	}
	item.busy = true
	if requestSelection(p, key, "POST", "").Code != 409 {
		t.Fatal("concurrent submission accepted")
	}
	item.busy = false
	item.expires = time.Now().Add(-time.Second)
	if requestSelection(p, key, "GET", "").Code != 410 {
		t.Fatal("expired selection accepted")
	}
}

func TestSelectionLinkRejectsEmptyOrInvalidTarget(t *testing.T) {
	p := &plugin{Plugin: monplug.New()}
	if reply, _ := p.selectionLink(t.Context(), monplug.Click{}); !reply.Warn {
		t.Fatal("empty selection accepted")
	}
	for _, base := range []string{"gallery.example", "http://example.org?q=abc", "https://example.org/" + strings.Repeat("a", 200)} {
		p.applySettings(monplug.Settings{"monbooru_url": base})
		reply, _ := p.selectionLink(t.Context(), monplug.Click{Scope: monplug.Scope{ImageIDs: []int64{1}}})
		if !reply.Warn || len(p.selections.pending) != 0 {
			t.Fatalf("accepted %s", base)
		}
	}
}
