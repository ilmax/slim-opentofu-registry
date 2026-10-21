package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestWriteVersionJSON(t *testing.T) {
	root := t.TempDir()
	info := versionInfoJSON{Chart: "0.4.7", Version: "0.4.7", Created: "2026-10-09T12:00:00Z", Revision: "abc"}
	if err := writeVersionJSON(root, info); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "version.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got versionInfoJSON
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Chart != "0.4.7" || got.Created != "2026-10-09T12:00:00Z" {
		t.Fatalf("got %+v", got)
	}
}

func TestRefreshHandlerMutex(t *testing.T) {
	var mu sync.Mutex
	mu.Lock() // simulate in-flight refresh

	mux := http.NewServeMux()
	mux.HandleFunc("POST /refresh", func(w http.ResponseWriter, r *http.Request) {
		if !mu.TryLock() {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "refresh already running"})
			return
		}
		mu.Unlock()
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
	})

	req := httptest.NewRequest(http.MethodPost, "/refresh", nil)
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("status %d want 409", rr.Code)
	}

	mu.Unlock()
	time.Sleep(0)
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req)
	if rr2.Code != http.StatusAccepted {
		t.Fatalf("status %d want 202", rr2.Code)
	}
}

func TestHomepageCardHrefIndex(t *testing.T) {
	root := t.TempDir()
	cfg := Config{
		Site:      Site{Title: "Registry"},
		Providers: []Provider{{Slug: "example", Title: "Example", Registry: Registry{Namespace: "internal", Type: "example"}}},
	}
	if err := writeHomepage(root, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `href="/example/"`; !strings.Contains(string(raw), want) {
		t.Fatalf("missing %q in:\n%s", want, raw)
	}
	if err := writeDocsifyConfig(root, cfg); err != nil {
		t.Fatal(err)
	}
	cfgJS, err := os.ReadFile(filepath.Join(root, "docsify-config.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cfgJS), "'/example/?': '/example/index.md'") {
		t.Fatalf("missing directory→index alias:\n%s", cfgJS)
	}
}
