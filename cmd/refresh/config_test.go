package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	cfg, err := loadConfig(filepath.Join("testdata", "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("providers: %d", len(cfg.Providers))
	}
	if !cfg.needsSPIFFE() {
		t.Fatal("expected needsSPIFFE")
	}
	fj := cfg.Providers[0]
	if fj.Slug != "example" || fj.Registry.Type != "example" {
		t.Fatalf("unexpected provider: %+v", fj)
	}
	want := "https://git.example.com/acme/terraform-provider-example"
	if fj.sourceURL() != want {
		t.Fatalf("sourceURL: %s", fj.sourceURL())
	}
}

func TestWriteDocsifyConfig(t *testing.T) {
	cfg, err := loadConfig(filepath.Join("testdata", "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := writeDocsifyConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "docsify-config.js"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{
		"name: 'Provider Registry'",
		"loadSidebar: true",
		"alias:",
		`'/example/(\\d+\\.\\d+(?:\\.\\d+)?)/.*/_sidebar\\.md': '/example/$1/_sidebar.md'`,
		`'/example/.*/_sidebar\\.md': '/example/_sidebar.md'`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	for _, banned := range []string{"search:", "/cache/", "github-raw"} {
		if strings.Contains(s, banned) {
			t.Fatalf("unexpected %q in:\n%s", banned, s)
		}
	}
}

func TestWriteHomepage(t *testing.T) {
	cfg, err := loadConfig(filepath.Join("testdata", "providers.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "example"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "example", "meta.json"),
		[]byte(`{"title":"Example","slug":"example","latest":"0.2.5","versions":["0.2.5"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeHomepage(dir, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{
		"# Provider Registry\n",
		`class="provider-cards"`,
		`href="/example/"`,
		`class="provider-card"`,
		"internal/example",
		"latest 0.2.5",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	for _, banned := range []string{
		"favicon.svg", "All versions",
		"No auth", "OpenTofu Registry & Docs",
	} {
		if strings.Contains(s, banned) {
			t.Fatalf("unexpected %q in:\n%s", banned, s)
		}
	}
}

func TestWriteHomepage_CustomSiteCopy(t *testing.T) {
	cfg := Config{
		Site: Site{Title: "Internal Tofu Docs", Description: "Pick a provider below."},
		Providers: []Provider{{
			Slug: "example", Title: "Example",
			Registry: Registry{Namespace: "internal", Type: "example"},
		}},
	}
	dir := t.TempDir()
	if err := writeHomepage(dir, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{"# Internal Tofu Docs\n", "Pick a provider below.\n", `class="provider-cards"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
}

func TestValidateRequiresRegistry(t *testing.T) {
	err := (Config{Providers: []Provider{{
		Slug: "x", Title: "X",
		Docs: DocsSpec{API: "a", Owner: "o", Repo: "r"},
	}}}).validate()
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestValidateRejectsBadAuth(t *testing.T) {
	err := (Config{Providers: []Provider{{
		Slug: "x", Title: "X",
		Docs:     DocsSpec{API: "a", Owner: "o", Repo: "r", Auth: "pat"},
		Registry: Registry{Namespace: "n", Type: "t"},
	}}}).validate()
	if err == nil {
		t.Fatal("expected error")
	}
}
