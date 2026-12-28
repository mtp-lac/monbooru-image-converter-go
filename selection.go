package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	monplug "github.com/monbooru/registry/sdk/go"
)

// The batch bar only supports relays. Keep the selection behind a short link
// so even a selection spanning many pages fits Monbooru's 200-character reply.
type selection struct {
	gallery string
	ids     []int64
	expires time.Time
	busy    bool
}

type selectionStore struct {
	mu      sync.Mutex
	pending map[string]*selection
}

func (s *selectionStore) save(key, gallery string, ids []int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending = make(map[string]*selection)
	}
	now := time.Now()
	var oldest string
	for k, item := range s.pending {
		if !now.Before(item.expires) {
			delete(s.pending, k)
		} else if oldest == "" || item.expires.Before(s.pending[oldest].expires) {
			oldest = k
		}
	}
	if len(s.pending) >= 32 {
		delete(s.pending, oldest)
	}
	s.pending[key] = &selection{gallery: gallery, ids: slices.Clone(ids), expires: now.Add(15 * time.Minute)}
}

func (p *plugin) selectionLink(_ context.Context, click monplug.Click) (monplug.Reply, error) {
	ids := click.Scope.ImageIDs
	if len(ids) == 0 {
		return monplug.Reply{Warn: true, Message: "No images selected."}, nil
	}
	base := p.config().MonbooruURL
	if base == "" {
		base = p.URL
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(base, " <>\n\t\r") {
		return monplug.Reply{Warn: true, Message: "Check the Monbooru URL for selection links in plugin settings."}, nil
	}
	key := rand.Text()
	link := u.JoinPath("plugins", p.Name, "selection", key).String()
	msg := fmt.Sprintf("Open Convert settings (%d selected) → %s", len(ids), link)
	if len([]rune(msg)) > 200 {
		return monplug.Reply{Warn: true, Message: "The selection link is too long. Set a shorter Monbooru URL in plugin settings."}, nil
	}
	p.selections.save(key, click.Gallery, ids)
	return monplug.Reply{Message: msg}, nil
}

func (p *plugin) selectionPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "same-origin")
	post := r.Method == http.MethodPost
	if !post && r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	key := r.PathValue("key")
	s := &p.selections
	s.mu.Lock()
	item := s.pending[key]
	if item == nil || !time.Now().Before(item.expires) {
		delete(s.pending, key)
		s.mu.Unlock()
		http.Error(w, "This selection has expired or was already submitted. Click Convert in the selection bar again.", http.StatusGone)
		return
	}
	if item.busy {
		s.mu.Unlock()
		http.Error(w, "This selection is already being submitted.", http.StatusConflict)
		return
	}
	item.busy = post
	s.mu.Unlock()

	accepted := p.showConvertForm(w, r, item.gallery, item.ids, true)
	if post {
		s.mu.Lock()
		item.busy = false
		if accepted {
			delete(s.pending, key)
		}
		s.mu.Unlock()
	}
}
