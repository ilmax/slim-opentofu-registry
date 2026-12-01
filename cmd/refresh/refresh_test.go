package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeServer serves releases (paged like Example) plus their assets.
// releases: tag -> asset name -> file content (or testdata path via "@").
type fakeServer struct {
	*httptest.Server
	tags   []string
	assets map[string]map[string]string
}

func newFakeServer(t *testing.T, tags []string, assets map[string]map[string]string) *fakeServer {
	f := &fakeServer{tags: tags, assets: assets}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/repos/o/r/releases", func(w http.ResponseWriter, r *http.Request) {
		// Page size 2 regardless of the requested limit, like a server-side cap.
		page := 1
		fmt.Sscan(r.URL.Query().Get("page"), &page)
		var out []release
		for i := (page - 1) * 2; i < page*2 && i < len(f.tags); i++ {
			rel := release{TagName: f.tags[i]}
			for name := range f.assets[f.tags[i]] {
				rel.Assets = append(rel.Assets, struct {
					Name               string `json:"name"`
					BrowserDownloadURL string `json:"browser_download_url"`
				}{name, f.URL + "/asset/" + f.tags[i] + "/" + name})
			}
			out = append(out, rel)
		}
		json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/asset/", func(w http.ResponseWriter, r *http.Request) {
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/asset/"), "/", 2)
		body, ok := f.assets[parts[0]][parts[1]]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(body, "@") {
			raw, err := os.ReadFile(body[1:])
			if err != nil {
				t.Fatal(err)
			}
			w.Write(raw)
			return
		}
		fmt.Fprint(w, body)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

func testProvider(f *fakeServer, minVersion string) Provider {
	return Provider{
		Slug: "example", Title: "Example", MinVersion: minVersion,
		Docs:     DocsSpec{API: f.URL + "/api/v1", Owner: "o", Repo: "r"},
		Registry: Registry{Namespace: "internal", Type: "example"},
	}
}

func readVersions(t *testing.T, root string) map[string][]string {
	raw, err := os.ReadFile(filepath.Join(root, "v1/providers/internal/example/versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Versions []struct {
			Version   string
			Platforms []struct{ OS, Arch string }
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, e := range v.Versions {
		out[e.Version] = []string{}
		for _, p := range e.Platforms {
			out[e.Version] = append(out[e.Version], p.OS+"_"+p.Arch)
		}
	}
	return out
}

func TestRefreshBothRegistryLayouts(t *testing.T) {
	td := "testdata/registry/"
	f := newFakeServer(t, []string{"v0.4.1", "v0.4.0"}, map[string]map[string]string{
		"v0.4.1": {
			"terraform-provider-example_0.4.1_linux_amd64_registry.json": "@" + td + "0.4.1_linux_amd64_registry.json",
			"terraform-provider-example_0.4.1_linux_arm64_registry.json": "@" + td + "0.4.1_linux_arm64_registry.json",
			"terraform-provider-example_0.4.1_linux_amd64.zip":           "zip-amd64",
			"terraform-provider-example_0.4.1_linux_arm64.zip":           "zip-arm64",
		},
		"v0.4.0": {
			"terraform-provider-example_0.4.0_registry.json":   "@" + td + "0.4.0_registry.json",
			"terraform-provider-example_0.4.0_linux_arm64.zip": "zip-arm64",
		},
	})
	root := t.TempDir()
	if err := refreshProvider(root, testProvider(f, ""), ""); err != nil {
		t.Fatal(err)
	}
	got := readVersions(t, root)
	if len(got["0.4.1"]) != 2 {
		t.Fatalf("0.4.1 should list both platforms, got %v", got["0.4.1"])
	}
	if len(got["0.4.0"]) != 1 || got["0.4.0"][0] != "linux_arm64" {
		t.Fatalf("0.4.0 (single-file layout): %v", got["0.4.0"])
	}
	for _, p := range []string{"v1/providers/internal/example/0.4.1/download/linux/amd64.json", "dl/example/0.4.1/terraform-provider-example_0.4.1_linux_amd64.zip"} {
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRefreshMinVersionAndPagination(t *testing.T) {
	// 5 releases over 3 pages of 2; 0.10.0 must sort above 0.9.0 and 0.5.0-rc1 is ignored.
	tags := []string{"v0.10.0", "v0.9.0", "v0.5.0-rc1", "v0.2.4", "v0.2.3"}
	assets := map[string]map[string]string{}
	for _, tag := range tags {
		v := strings.TrimPrefix(tag, "v")
		assets[tag] = map[string]string{
			fmt.Sprintf("terraform-provider-example_%s_registry.json", v):   fmt.Sprintf(`{"os":"linux","arch":"arm64","filename":"terraform-provider-example_%s_linux_arm64.zip","shasum":"x"}`, v),
			fmt.Sprintf("terraform-provider-example_%s_linux_arm64.zip", v): "z",
		}
	}
	f := newFakeServer(t, tags, assets)

	root := t.TempDir()
	if err := refreshProvider(root, testProvider(f, "0.2.4"), ""); err != nil {
		t.Fatal(err)
	}
	got := readVersions(t, root)
	if len(got) != 3 || got["0.10.0"] == nil || got["0.9.0"] == nil || got["0.2.4"] == nil {
		t.Fatalf("want 0.10.0, 0.9.0, 0.2.4 only, got %v", got)
	}

	root = t.TempDir()
	if err := refreshProvider(root, testProvider(f, "0.10.0"), ""); err != nil {
		t.Fatal(err)
	}
	if got := readVersions(t, root); len(got) != 1 || got["0.10.0"] == nil {
		t.Fatalf("min 0.10.0 must exclude 0.9.0 (numeric compare), got %v", got)
	}

	root = t.TempDir() // no min_version: every (non-prerelease) release, across all pages
	if err := refreshProvider(root, testProvider(f, ""), ""); err != nil {
		t.Fatal(err)
	}
	if got := readVersions(t, root); len(got) != 4 {
		t.Fatalf("want 4 versions, got %v", got)
	}
}

func TestRegistryMetaURLs(t *testing.T) {
	mk := func(names ...string) release {
		var r release
		for _, n := range names {
			r.Assets = append(r.Assets, struct {
				Name               string `json:"name"`
				BrowserDownloadURL string `json:"browser_download_url"`
			}{n, "u/" + n})
		}
		return r
	}
	rel := mk("terraform-provider-x_1.0.0_registry.json", "terraform-provider-x_1.0.0_linux_amd64_registry.json",
		"terraform-provider-x_1.0.0_docs.zip", "terraform-provider-x_1.0.1_linux_amd64_registry.json", "terraform-provider-y_1.0.0_registry.json")
	if got := registryMetaURLs(rel, "x", "1.0.0"); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	if hasBinaryAsset(mk("terraform-provider-x_1.0.0_docs.zip"), "x", "1.0.0") {
		t.Fatal("docs.zip is not a binary")
	}
	if !hasBinaryAsset(mk("terraform-provider-x_1.0.0_linux_amd64.zip"), "x", "1.0.0") {
		t.Fatal("platform zip is a binary")
	}
}

func TestMinVersionValidation(t *testing.T) {
	cfg := Config{Providers: []Provider{{
		Slug: "a", Title: "A", MinVersion: "v0.2",
		Docs:     DocsSpec{API: "x", Owner: "o", Repo: "r"},
		Registry: Registry{Namespace: "n", Type: "t"},
	}}}
	if err := cfg.validate(); err == nil {
		t.Fatal("v0.2 should be rejected")
	}
	cfg.Providers[0].MinVersion = "0.2.4"
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshWithRetryIsBounded(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Error(w, "nope", http.StatusUnauthorized)
	}))
	defer srv.Close()
	cfg := Config{Providers: []Provider{{
		Slug: "example", Title: "Example",
		Docs:     DocsSpec{API: srv.URL, Owner: "o", Repo: "r"},
		Registry: Registry{Namespace: "internal", Type: "example"},
	}}}
	refreshWithRetry(t.TempDir(), cfg, []time.Duration{time.Millisecond, time.Millisecond})
	if hits != 3 {
		t.Fatalf("want 1 try + 2 retries, got %d", hits)
	}
}
