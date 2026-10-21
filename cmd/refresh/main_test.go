package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTitleCase(t *testing.T) {
	got := titleCase(strings.ReplaceAll("data-sources", "-", " "))
	if got != "Data Sources" {
		t.Fatalf("got %q want %q", got, "Data Sources")
	}
	if got := titleCase("branch protection"); got != "Branch Protection" {
		t.Fatalf("got %q", got)
	}
}

func TestCompareSemver(t *testing.T) {
	if compareSemver("0.2.0", "0.1.9") <= 0 {
		t.Fatal("0.2.0 should be > 0.1.9")
	}
	if compareSemver("0.1.0", "0.1.0") != 0 {
		t.Fatal("equal")
	}
	if compareSemver("0.1.0", "0.2.0") >= 0 {
		t.Fatal("0.1.0 should be < 0.2.0")
	}
}

func TestLooksLikeVersion(t *testing.T) {
	for _, v := range []string{"0.1.0", "1.2.3", "0.3.0"} {
		if !looksLikeVersion(v) {
			t.Fatalf("%q should look like a version", v)
		}
	}
	for _, v := range []string{"resources", "data-sources", "v0.1.0", "latest", ""} {
		if looksLikeVersion(v) {
			t.Fatalf("%q should not look like a version", v)
		}
	}
}

func TestWriteSidebarAndVersionsPage(t *testing.T) {
	root := t.TempDir()
	verDir := filepath.Join(root, "example", "0.2.0")
	if err := os.MkdirAll(filepath.Join(verDir, "resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "index.md"), []byte("# example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "resources", "repo.md"), []byte("# repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := writeSidebarFromTree(verDir, "/example/0.2.0", "Example"); err != nil {
		t.Fatal(err)
	}
	side, err := os.ReadFile(filepath.Join(verDir, "_sidebar.md"))
	if err != nil {
		t.Fatal(err)
	}
	ss := string(side)
	if strings.Contains(ss, "All versions") {
		t.Fatalf("sidebar still has All versions:\n%s", ss)
	}
	for _, want := range []string{
		"](/example/0.2.0/index.md)",
		"](/example/0.2.0/resources/repo.md)",
	} {
		if !strings.Contains(ss, want) {
			t.Fatalf("missing %q in sidebar:\n%s", want, ss)
		}
	}

	p := Provider{
		Slug: "example", Title: "Example",
		Registry: Registry{Namespace: "internal", Type: "example"},
	}
	infos := []versionInfo{
		{Version: "0.2.0", HasDocs: true, Platforms: []string{"linux_arm64"}},
		{Version: "0.1.0", HasDocs: false},
	}
	if err := writeVersionsPage(root, p, infos); err != nil {
		t.Fatal(err)
	}
	page, err := os.ReadFile(filepath.Join(root, "example", "versions.md"))
	if err != nil {
		t.Fatal(err)
	}
	ps := string(page)
	for _, want := range []string{"`0.2.0`", "[docs](/example/0.2.0/)", "`0.1.0`", "_unavailable_", "linux_arm64"} {
		if !strings.Contains(ps, want) {
			t.Fatalf("missing %q in versions page:\n%s", want, ps)
		}
	}

	if err := writeProviderMeta(root, p, infos); err != nil {
		t.Fatal(err)
	}
	metaRaw, err := os.ReadFile(filepath.Join(root, "example", "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	ms := string(metaRaw)
	for _, want := range []string{`"title":"Example"`, `"slug":"example"`, `"latest":"0.2.0"`, `"0.2.0"`} {
		if !strings.Contains(ms, want) {
			t.Fatalf("missing %q in meta:\n%s", want, ms)
		}
	}
	if strings.Contains(ms, "0.1.0") {
		t.Fatalf("meta should omit HasDocs=false versions:\n%s", ms)
	}
}

func TestSyncLatestDocs(t *testing.T) {
	root := t.TempDir()
	verDir := filepath.Join(root, "example", "0.3.0")
	if err := os.MkdirAll(filepath.Join(verDir, "data-sources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "index.md"), []byte("# latest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(verDir, "data-sources", "user.md"), []byte("# user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Older version must not be removed when syncing latest.
	old := filepath.Join(root, "example", "0.1.0")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "index.md"), []byte("# old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := Provider{Slug: "example", Title: "Example"}
	if err := syncLatestDocs(root, p, "0.3.0"); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(filepath.Join(root, "example", "index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "# latest") {
		t.Fatalf("root index: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "example", "data-sources", "user.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(old, "index.md")); err != nil {
		t.Fatal("old version removed")
	}
	side, err := os.ReadFile(filepath.Join(root, "example", "_sidebar.md"))
	if err != nil {
		t.Fatal(err)
	}
	ss := string(side)
	if strings.Contains(ss, "0.3.0") || strings.Contains(ss, "(latest)") || strings.Contains(ss, "- _") {
		t.Fatalf("sidebar should not show italic version label:\n%s", ss)
	}
	if !strings.Contains(ss, "Example overview") {
		t.Fatalf("sidebar missing overview:\n%s", ss)
	}
}

func TestRewriteDocsHeadings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "resources", "repo.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	in := "## Schema\n\n### Required\n\n- `name` (String)\n\n### Read-Only\n\n- `id` (String)\n\n### Nested Schema for `meta`\n\n(see [below for nested schema](#x))\n"
	if err := os.WriteFile(path, []byte(in), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := rewriteDocsHeadings(dir); err != nil {
		t.Fatal(err)
	}
	out, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{
		"## Argument Reference",
		"## Attributes Reference",
		"### Nested block for",
		"below for nested block",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q in:\n%s", want, s)
		}
	}
	for _, banned := range []string{"## Schema", "### Read-Only", "Nested Schema", "nested schema"} {
		if strings.Contains(s, banned) {
			t.Fatalf("still has %q in:\n%s", banned, s)
		}
	}
}

func TestUnzipSafe(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "docs.zip")
	if err := writeTestZip(zipPath, map[string]string{
		"index.md":          "# hi\n",
		"resources/repo.md": "# repo\n",
	}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "out")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unzipSafe(zipPath, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "index.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "resources", "repo.md")); err != nil {
		t.Fatal(err)
	}
}

func TestUnzipSafeRejectsSlip(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "bad.zip")
	if err := writeTestZip(zipPath, map[string]string{
		"../evil.md": "nope\n",
	}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "out")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unzipSafe(zipPath, dest); err == nil {
		t.Fatal("expected zip slip error")
	}
}

func writeTestZip(path string, files map[string]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			return err
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			return err
		}
	}
	return w.Close()
}

func TestParseSHA256SUMS(t *testing.T) {
	reg := Registry{Type: "technitium", SigningKey: SigningKey{KeyID: "K", AsciiArmor: "A"}}
	sums := "aa  terraform-provider-technitium_1.3.0_linux_arm64.zip\n" +
		"bb  terraform-provider-technitium_1.3.0_windows_amd64.zip\n\njunk\n"
	got := parseSHA256SUMS(sums, reg)
	if len(got) != 2 {
		t.Fatalf("got %d metas, want 2", len(got))
	}
	m := got[0]
	if m.OS != "linux" || m.Arch != "arm64" || m.Shasum != "aa" ||
		m.Filename != "terraform-provider-technitium_1.3.0_linux_arm64.zip" || m.KeyID != "K" {
		t.Fatalf("bad meta: %+v", m)
	}
}

func TestUnzipDocsDir(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "src.zip")
	if err := writeTestZip(zipPath, map[string]string{
		"repo-1.0.0/main.go":            "package main\n",
		"repo-1.0.0/docs/index.md":      "# hi\n",
		"repo-1.0.0/docs/guides/a.md":   "# a\n",
		"repo-1.0.0/templates/index.md": "no\n",
	}); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "out")
	if err := unzipDocsDir(zipPath, dest); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"index.md", "guides/a.md"} {
		if _, err := os.Stat(filepath.Join(dest, p)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "main.go")); err == nil {
		t.Fatal("extracted non-docs file")
	}
}

func TestWriteMirror(t *testing.T) {
	html := t.TempDir()
	outBase := filepath.Join(html, "v1", "providers", "ns", "t")
	dl := filepath.Join(outBase, "1.0.0", "download", "linux")
	if err := os.MkdirAll(dl, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"os":"linux","arch":"arm64","filename":"terraform-provider-t_1.0.0_linux_arm64.zip","shasum":"abc"}`
	if err := os.WriteFile(filepath.Join(dl, "arm64.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := Registry{Namespace: "ns", Type: "t", MirrorHosts: []string{"registry.terraform.io"}}
	if err := writeMirror(html, reg, outBase); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(html, "mirror", "registry.terraform.io", "ns", "t")
	idx, _ := os.ReadFile(filepath.Join(dir, "index.json"))
	if string(idx) != `{"versions":{"1.0.0":{}}}` {
		t.Fatalf("index: %s", idx)
	}
	ver, _ := os.ReadFile(filepath.Join(dir, "1.0.0.json"))
	want := `{"archives":{"linux_arm64":{"url":"/dl/t/1.0.0/terraform-provider-t_1.0.0_linux_arm64.zip","hashes":["zh:abc"]}}}`
	if string(ver) != want {
		t.Fatalf("version: %s", ver)
	}
}
