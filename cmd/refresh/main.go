// refresh caches Docsify sidebars, per-release provider docs, and registry
// metadata/assets under HTML_ROOT from a YAML providers config.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spiffe/go-spiffe/v2/svid/jwtsvid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"
)

const (
	defaultHTMLRoot = "/usr/share/nginx/html"
	defaultSocket   = "unix:///spiffe-workload-api/spire-agent.sock"
)

func main() {
	htmlRoot := envOr("HTML_ROOT", defaultHTMLRoot)
	cfgPath := envOr("PROVIDERS_CONFIG", defaultConfigPath)
	if err := os.Setenv("SPIFFE_ENDPOINT_SOCKET", envOr("SPIFFE_ENDPOINT_SOCKET", defaultSocket)); err != nil {
		log.Fatal(err)
	}

	if len(os.Args) > 1 && os.Args[1] == "serve" {
		runServe(htmlRoot, cfgPath)
		return
	}

	cfg, err := loadConfig(cfgPath)
	if err != nil {
		log.Fatalf("load config %s: %v", cfgPath, err)
	}
	refreshWithRetry(htmlRoot, cfg, []time.Duration{10 * time.Second, 30 * time.Second, 60 * time.Second})
}

// refreshAll reports whether every provider refreshed cleanly (the config
// pages are written regardless).
func refreshAll(htmlRoot string, cfg Config) bool {
	ok := true
	var jwt string
	if cfg.needsSPIFFE() {
		audience := os.Getenv("JWT_AUDIENCE")
		if audience == "" {
			log.Print("JWT_AUDIENCE unset; providers with auth: spiffe will be skipped")
		} else {
			var err error
			jwt, err = spiffeJWT(audience)
			if err != nil {
				log.Printf("SPIFFE JWT fetch failed, keeping last-good cache: %v", err)
				ok = false
			}
		}
	}

	for _, p := range cfg.Providers {
		token := p.jwtFor(jwt)
		if p.Docs.Auth == "spiffe" && token == "" {
			log.Printf("%s: skipping (no SPIFFE JWT)", p.Slug)
			ok = false
			continue
		}
		if err := refreshProvider(htmlRoot, p, token); err != nil {
			log.Printf("%s refresh failed, keeping last-good cache: %v", p.Slug, err)
			ok = false
		}
	}

	if err := writeDocsifyConfig(htmlRoot, cfg); err != nil {
		log.Printf("docsify-config.js write failed: %v", err)
	}
	if err := writeHomepage(htmlRoot, cfg); err != nil {
		log.Printf("README.md write failed: %v", err)
	}
	return ok
}

// refreshWithRetry is the start-up refresh: the pod's content dir is empty and
// nginx waits for it, so a transient failure (server 401/5xx, SPIFFE agent
// not ready) must not leave the registry empty until the next hourly run.
// Re-running is cheap — cached assets are skipped.
func refreshWithRetry(htmlRoot string, cfg Config, backoff []time.Duration) {
	for i := 0; ; i++ {
		if refreshAll(htmlRoot, cfg) || i >= len(backoff) {
			return
		}
		log.Printf("refresh incomplete, retrying in %s (%d/%d)", backoff[i], i+1, len(backoff))
		time.Sleep(backoff[i])
	}
}

func spiffeJWT(audience string) (string, error) {
	var last error
	for try := 0; try < 30; try++ {
		token, err := fetchJWT(audience)
		if err == nil {
			return token, nil
		}
		last = err
		time.Sleep(time.Second)
	}
	return "", last
}

func fetchJWT(audience string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, err := workloadapi.New(ctx, workloadapi.WithAddr(socketAddr()))
	if err != nil {
		return "", fmt.Errorf("workloadapi client: %w", err)
	}
	defer client.Close()

	svid, err := client.FetchJWTSVID(ctx, jwtsvid.Params{Audience: audience})
	if err != nil {
		return "", fmt.Errorf("fetch jwt-svid: %w", err)
	}
	return svid.Marshal(), nil
}

func socketAddr() string {
	return envOr("SPIFFE_ENDPOINT_SOCKET", defaultSocket)
}

type release struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

type registryMeta struct {
	OS         string `json:"os"`
	Arch       string `json:"arch"`
	Filename   string `json:"filename"`
	Shasum     string `json:"shasum"`
	KeyID      string `json:"key_id"`
	AsciiArmor string `json:"ascii_armor"`
}

type versionInfo struct {
	Version   string
	HasDocs   bool
	Platforms []string // "os_arch"
}

func refreshProvider(htmlRoot string, p Provider, jwt string) error {
	ns, typeName := p.Registry.Namespace, p.Registry.Type
	outBase := filepath.Join(htmlRoot, "v1", "providers", ns, typeName)
	dlBase := filepath.Join(htmlRoot, "dl", typeName)
	if err := os.MkdirAll(outBase, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(dlBase, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(htmlRoot, p.Slug), 0o755); err != nil {
		return err
	}

	releases, err := listReleases(p.Docs.API, p.Docs.Owner, p.Docs.Repo, jwt)
	if err != nil {
		return err
	}

	failed := 0
	for _, rel := range releases {
		version := strings.TrimPrefix(rel.TagName, "v")
		if version == "" || !looksLikeVersion(version) {
			continue
		}
		if p.MinVersion != "" && compareSemver(version, p.MinVersion) < 0 {
			continue
		}

		var err error
		if metaURLs := registryMetaURLs(rel, typeName, version); len(metaURLs) > 0 {
			err = cacheRegistryVersion(outBase, dlBase, p.Registry, version, metaURLs, rel, jwt)
		} else if p.Registry.SigningKey.AsciiArmor != "" {
			err = cacheSumsVersion(outBase, dlBase, p.Registry, version, rel, jwt)
		} else if hasBinaryAsset(rel, typeName, version) {
			// A docs-only release is fine; one with binaries but no way to
			// publish them is a misconfigured release — don't stay silent.
			err = fmt.Errorf("release has binaries but no _registry.json and no signing_key configured; nothing published")
		}
		if err != nil {
			log.Printf("%s %s registry assets: %v", p.Slug, version, err)
			failed++
		}

		docsName := fmt.Sprintf("terraform-provider-%s_%s_docs.zip", typeName, version)
		docsURL := assetURL(rel, docsName)
		if p.Docs.Source == "github" {
			docsURL = fmt.Sprintf("%s/archive/refs/tags/%s.zip", p.sourceURL(), rel.TagName)
		}
		if docsURL == "" {
			continue
		}
		if err := cacheVersionDocs(htmlRoot, p, version, docsURL, jwt); err != nil {
			log.Printf("%s %s docs.zip: %v", p.Slug, version, err)
			failed++
		}
	}

	if err := writeVersionsJSON(outBase, p.Registry.protocols()); err != nil {
		return err
	}
	if err := writeMirror(htmlRoot, p.Registry, outBase); err != nil {
		log.Printf("%s mirror: %v", p.Slug, err)
	}
	if err := materializeProviderDocs(htmlRoot, p, outBase); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d release asset(s) failed (see above)", failed)
	}
	return nil
}

// registryMetaURLs finds the release's registry metadata: the single
// terraform-provider-<type>_<ver>_registry.json, and/or one
// ..._<ver>_<os>_<arch>_registry.json per platform (each file is the same
// single-platform shape, so both layouts are cached the same way).
func registryMetaURLs(rel release, typeName, version string) []string {
	prefix := fmt.Sprintf("terraform-provider-%s_%s_", typeName, version)
	var urls []string
	for _, a := range rel.Assets {
		if a.Name == prefix+"registry.json" ||
			(strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, "_registry.json")) {
			urls = append(urls, a.BrowserDownloadURL)
		}
	}
	return urls
}

func hasBinaryAsset(rel release, typeName, version string) bool {
	prefix := fmt.Sprintf("terraform-provider-%s_%s_", typeName, version)
	for _, a := range rel.Assets {
		if strings.HasPrefix(a.Name, prefix) && strings.HasSuffix(a.Name, ".zip") && !strings.HasSuffix(a.Name, "_docs.zip") {
			return true
		}
	}
	return false
}

func cacheRegistryVersion(outBase, dlBase string, reg Registry, version string, metaURLs []string, rel release, jwt string) error {
	var errs []error
	for _, u := range metaURLs {
		var meta registryMeta
		if err := getJSON(u, jwt, &meta); err != nil {
			errs = append(errs, err)
			continue
		}
		errs = append(errs, cachePlatform(outBase, dlBase, reg, version, meta, rel, jwt))
	}
	return errors.Join(errs...)
}

// cacheSumsVersion handles plain goreleaser releases: one download JSON per
// zip listed in SHA256SUMS, signed with the key from the provider config.
func cacheSumsVersion(outBase, dlBase string, reg Registry, version string, rel release, jwt string) error {
	sumsURL := assetURL(rel, shasumsName(reg.Type, version))
	if sumsURL == "" {
		return nil
	}
	var raw bytes.Buffer
	if err := getTo(sumsURL, jwt, &raw); err != nil {
		return err
	}
	metas := parseSHA256SUMS(raw.String(), reg)
	var errs []error
	for _, m := range metas {
		errs = append(errs, cachePlatform(outBase, dlBase, reg, version, m, rel, jwt))
	}
	return errors.Join(errs...)
}

func shasumsName(typeName, version string) string {
	return fmt.Sprintf("terraform-provider-%s_%s_SHA256SUMS", typeName, version)
}

// parseSHA256SUMS turns "<sha>  terraform-provider-<type>_<ver>_<os>_<arch>.zip" lines into per-platform metas.
func parseSHA256SUMS(sums string, reg Registry) []registryMeta {
	var metas []registryMeta
	for _, line := range strings.Split(sums, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasSuffix(f[1], ".zip") {
			continue
		}
		parts := strings.Split(strings.TrimSuffix(f[1], ".zip"), "_")
		if len(parts) < 4 {
			continue
		}
		metas = append(metas, registryMeta{
			OS: parts[len(parts)-2], Arch: parts[len(parts)-1],
			Filename: f[1], Shasum: f[0],
			KeyID: reg.SigningKey.KeyID, AsciiArmor: reg.SigningKey.AsciiArmor,
		})
	}
	return metas
}

func cachePlatform(outBase, dlBase string, reg Registry, version string, meta registryMeta, rel release, jwt string) error {
	typeName := reg.Type
	verDL := filepath.Join(dlBase, version)
	if err := os.MkdirAll(verDL, 0o755); err != nil {
		return err
	}
	zipURL := assetURL(rel, meta.Filename)
	if zipURL == "" {
		return fmt.Errorf("missing binary asset %s", meta.Filename)
	}
	if err := downloadFileAtomic(zipURL, jwt, filepath.Join(verDL, meta.Filename)); err != nil {
		return err
	}

	shasumsName := shasumsName(typeName, version)
	if u := assetURL(rel, shasumsName); u != "" {
		_ = downloadFileAtomic(u, jwt, filepath.Join(verDL, shasumsName))
	}
	if u := assetURL(rel, shasumsName+".sig"); u != "" {
		_ = downloadFileAtomic(u, jwt, filepath.Join(verDL, shasumsName+".sig"))
	}

	dlDir := filepath.Join(outBase, version, "download", meta.OS)
	if err := os.MkdirAll(dlDir, 0o755); err != nil {
		return err
	}
	payload := map[string]any{
		"protocols":             reg.protocols(),
		"os":                    meta.OS,
		"arch":                  meta.Arch,
		"filename":              meta.Filename,
		"download_url":          fmt.Sprintf("/dl/%s/%s/%s", typeName, version, meta.Filename),
		"shasums_url":           fmt.Sprintf("/dl/%s/%s/%s", typeName, version, shasumsName),
		"shasums_signature_url": fmt.Sprintf("/dl/%s/%s/%s.sig", typeName, version, shasumsName),
		"shasum":                meta.Shasum,
		"signing_keys": map[string]any{
			"gpg_public_keys": []map[string]string{{
				"key_id":      meta.KeyID,
				"ascii_armor": meta.AsciiArmor,
			}},
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(dlDir, meta.Arch+".json"), raw)
}

func cacheVersionDocs(htmlRoot string, p Provider, version, zipURL, jwt string) error {
	destRoot := filepath.Join(htmlRoot, p.Slug, version)
	staging := destRoot + ".staging"
	_ = os.RemoveAll(staging)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}

	zipPath := filepath.Join(staging, "docs.zip")
	if err := downloadFile(zipURL, jwt, zipPath); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	unzip := unzipSafe
	if p.Docs.Source == "github" {
		unzip = unzipDocsDir
	}
	if err := unzip(zipPath, staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	_ = os.Remove(zipPath)
	if err := rewriteDocsHeadings(staging); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}

	indexPath := filepath.Join(staging, "index.md")
	if _, err := os.Stat(indexPath); os.IsNotExist(err) {
		body := fmt.Sprintf("# %s provider\n\nSee the sidebar for data sources and resources.\n", p.Title)
		if err := os.WriteFile(indexPath, []byte(body), 0o644); err != nil {
			_ = os.RemoveAll(staging)
			return err
		}
	}

	linkPrefix := fmt.Sprintf("/%s/%s", p.Slug, version)
	if err := writeSidebarFromTree(staging, linkPrefix, p.Title); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}

	prev := destRoot + ".prev"
	_ = os.RemoveAll(prev)
	if _, err := os.Stat(destRoot); err == nil {
		if err := os.Rename(destRoot, prev); err != nil {
			_ = os.RemoveAll(staging)
			return err
		}
	}
	if err := os.Rename(staging, destRoot); err != nil {
		_ = os.RemoveAll(staging)
		return err
	}
	_ = os.RemoveAll(prev)
	return nil
}

func materializeProviderDocs(htmlRoot string, p Provider, outBase string) error {
	infos := collectVersionInfos(htmlRoot, p.Slug, outBase)
	sort.Slice(infos, func(i, j int) bool {
		return compareSemver(infos[i].Version, infos[j].Version) > 0
	})

	if err := writeVersionsPage(htmlRoot, p, infos); err != nil {
		return err
	}
	if err := writeProviderMeta(htmlRoot, p, infos); err != nil {
		return err
	}

	var latestWithDocs string
	for _, info := range infos {
		if info.HasDocs {
			latestWithDocs = info.Version
			break
		}
	}
	if latestWithDocs == "" {
		return nil
	}
	return syncLatestDocs(htmlRoot, p, latestWithDocs)
}

type providerMeta struct {
	Title    string   `json:"title"`
	Slug     string   `json:"slug"`
	Latest   string   `json:"latest"`
	Versions []string `json:"versions"`
}

func writeProviderMeta(htmlRoot string, p Provider, infos []versionInfo) error {
	meta := providerMeta{Title: p.Title, Slug: p.Slug}
	for _, info := range infos {
		if !info.HasDocs {
			continue
		}
		meta.Versions = append(meta.Versions, info.Version)
		if meta.Latest == "" {
			meta.Latest = info.Version
		}
	}
	if meta.Versions == nil {
		meta.Versions = []string{}
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	outDir := filepath.Join(htmlRoot, p.Slug)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	return atomicWrite(filepath.Join(outDir, "meta.json"), raw)
}

func collectVersionInfos(htmlRoot, slug, outBase string) []versionInfo {
	seen := map[string]bool{}
	var infos []versionInfo

	entries, err := os.ReadDir(outBase)
	if err == nil {
		for _, e := range entries {
			if !e.IsDir() || !looksLikeVersion(e.Name()) {
				continue
			}
			seen[e.Name()] = true
			_, docsErr := os.Stat(filepath.Join(htmlRoot, slug, e.Name(), "index.md"))
			infos = append(infos, versionInfo{
				Version:   e.Name(),
				HasDocs:   docsErr == nil,
				Platforms: platformsForVersion(filepath.Join(outBase, e.Name())),
			})
		}
	}

	slugEntries, err := os.ReadDir(filepath.Join(htmlRoot, slug))
	if err != nil {
		return infos
	}
	for _, e := range slugEntries {
		if !e.IsDir() || !looksLikeVersion(e.Name()) || seen[e.Name()] {
			continue
		}
		_, docsErr := os.Stat(filepath.Join(htmlRoot, slug, e.Name(), "index.md"))
		if docsErr != nil {
			continue
		}
		infos = append(infos, versionInfo{Version: e.Name(), HasDocs: true})
	}
	return infos
}

func platformsForVersion(verDir string) []string {
	downloadDir := filepath.Join(verDir, "download")
	osDirs, err := os.ReadDir(downloadDir)
	if err != nil {
		return nil
	}
	var platforms []string
	for _, osDir := range osDirs {
		if !osDir.IsDir() {
			continue
		}
		files, err := filepath.Glob(filepath.Join(downloadDir, osDir.Name(), "*.json"))
		if err != nil {
			continue
		}
		for _, f := range files {
			arch := strings.TrimSuffix(filepath.Base(f), ".json")
			platforms = append(platforms, osDir.Name()+"_"+arch)
		}
	}
	sort.Strings(platforms)
	return platforms
}

func writeVersionsPage(htmlRoot string, p Provider, infos []versionInfo) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s provider versions\n\n", p.Title)
	fmt.Fprintf(&b, "Install source: `%s/%s`\n\n", p.Registry.Namespace, p.Registry.Type)
	b.WriteString("| Version | Docs | Platforms |\n")
	b.WriteString("| --- | --- | --- |\n")
	for _, info := range infos {
		docsCell := "_unavailable_"
		if info.HasDocs {
			docsCell = fmt.Sprintf("[docs](/%s/%s/)", p.Slug, info.Version)
		}
		platforms := strings.Join(info.Platforms, ", ")
		if platforms == "" {
			platforms = "—"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", info.Version, docsCell, platforms)
	}
	outDir := filepath.Join(htmlRoot, p.Slug)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	return atomicWrite(filepath.Join(outDir, "versions.md"), []byte(b.String()))
}

func syncLatestDocs(htmlRoot string, p Provider, version string) error {
	src := filepath.Join(htmlRoot, p.Slug, version)
	dst := filepath.Join(htmlRoot, p.Slug)

	for _, name := range []string{"index.md", "resources", "data-sources", "guides"} {
		srcPath := filepath.Join(src, name)
		dstPath := filepath.Join(dst, name)
		_ = os.RemoveAll(dstPath)
		if _, err := os.Stat(srcPath); err != nil {
			continue
		}
		if err := copyPath(srcPath, dstPath); err != nil {
			return err
		}
	}

	linkPrefix := "/" + p.Slug
	return writeSidebarFromTree(dst, linkPrefix, p.Title)
}

func writeSidebarFromTree(docsRoot, linkPrefix, title string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "- [%s overview](%s/index.md)\n", title, linkPrefix)

	entries, err := os.ReadDir(docsRoot)
	if err != nil {
		return err
	}
	var sections []string
	for _, e := range entries {
		if !e.IsDir() || looksLikeVersion(e.Name()) {
			continue
		}
		if hasMarkdown(filepath.Join(docsRoot, e.Name())) {
			sections = append(sections, e.Name())
		}
	}
	// Guides first, then alphabetical.
	sort.Slice(sections, func(i, j int) bool {
		gi, gj := sections[i] == "guides", sections[j] == "guides"
		if gi != gj {
			return gi
		}
		return sections[i] < sections[j]
	})

	for _, dir := range sections {
		fmt.Fprintf(&b, "- %s\n", titleCase(strings.ReplaceAll(dir, "-", " ")))
		files, err := os.ReadDir(filepath.Join(docsRoot, dir))
		if err != nil {
			continue
		}
		var names []string
		for _, f := range files {
			if !f.IsDir() && strings.HasSuffix(f.Name(), ".md") {
				names = append(names, f.Name())
			}
		}
		sort.Strings(names)
		for _, file := range names {
			name := strings.TrimSuffix(file, ".md")
			fmt.Fprintf(&b, "  - [%s](%s/%s/%s)\n", name, linkPrefix, dir, file)
		}
	}
	return atomicWrite(filepath.Join(docsRoot, "_sidebar.md"), []byte(b.String()))
}

func hasMarkdown(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			return true
		}
	}
	return false
}

func writeVersionsJSON(outBase string, protocols []string) error {
	type platform struct {
		OS   string `json:"os"`
		Arch string `json:"arch"`
	}
	type versionEntry struct {
		Version   string     `json:"version"`
		Protocols []string   `json:"protocols"`
		Platforms []platform `json:"platforms"`
	}

	entries, err := os.ReadDir(outBase)
	if err != nil {
		return err
	}
	var versions []versionEntry
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		downloadDir := filepath.Join(outBase, e.Name(), "download")
		osDirs, err := os.ReadDir(downloadDir)
		if err != nil {
			continue
		}
		var platforms []platform
		for _, osDir := range osDirs {
			if !osDir.IsDir() {
				continue
			}
			files, err := filepath.Glob(filepath.Join(downloadDir, osDir.Name(), "*.json"))
			if err != nil {
				continue
			}
			for _, f := range files {
				arch := strings.TrimSuffix(filepath.Base(f), ".json")
				platforms = append(platforms, platform{OS: osDir.Name(), Arch: arch})
			}
		}
		versions = append(versions, versionEntry{
			Version:   e.Name(),
			Protocols: protocols,
			Platforms: platforms,
		})
	}
	raw, err := json.Marshal(map[string]any{"versions": versions})
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(outBase, "versions.json"), raw)
}

func listReleases(apiBase, owner, repo, jwt string) ([]release, error) {
	// Follow every page: the server may cap page size below what we ask for
	// (some servers cap limit, others read per_page), so stop on an empty page,
	// or one that repeats the previous page (server ignoring `page`).
	var all []release
	for page, prevFirst := 1, ""; ; page++ {
		url := fmt.Sprintf("%s/repos/%s/%s/releases?limit=50&per_page=50&page=%d", apiBase, owner, repo, page)
		var batch []release
		if err := getJSON(url, jwt, &batch); err != nil {
			return nil, err
		}
		if len(batch) == 0 || batch[0].TagName == prevFirst {
			return all, nil
		}
		prevFirst = batch[0].TagName
		all = append(all, batch...)
	}
}

func assetURL(rel release, name string) string {
	for _, a := range rel.Assets {
		if a.Name == name {
			return a.BrowserDownloadURL
		}
	}
	return ""
}

func getJSON(url, jwt string, dest any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s: %s (%s)", url, resp.Status, bytesPreview(body))
	}
	return json.NewDecoder(resp.Body).Decode(dest)
}

func downloadFile(url, jwt, dest string) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

// getTo streams a GET response body into w.
func getTo(url, jwt string, w io.Writer) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if jwt != "" {
		req.Header.Set("Authorization", "Bearer "+jwt)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// downloadFileAtomic skips files already cached: release assets are immutable.
func downloadFileAtomic(url, jwt, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	tmp := dest + ".tmp"
	if err := downloadFile(url, jwt, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dest)
}

func unzipSafe(zipPath, destDir string) error {
	return unzipMapped(zipPath, destDir, func(name string) (string, bool) { return name, true })
}

// unzipDocsDir extracts only <topdir>/docs/** (GitHub tag archive), stripping the prefix.
func unzipDocsDir(zipPath, destDir string) error {
	return unzipMapped(zipPath, destDir, func(name string) (string, bool) {
		parts := strings.SplitN(name, "/", 3)
		if len(parts) == 3 && parts[1] == "docs" && parts[2] != "" {
			return parts[2], true
		}
		return "", false
	})
}

func unzipMapped(zipPath, destDir string, mapName func(string) (string, bool)) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	destAbs, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}

	for _, f := range r.File {
		name, ok := mapName(f.Name)
		if !ok {
			continue
		}
		target := filepath.Join(destDir, name)
		targetAbs, err := filepath.Abs(target)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(targetAbs, destAbs+string(os.PathSeparator)) && targetAbs != destAbs {
			return fmt.Errorf("zip slip: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := extractZipFile(f, target); err != nil {
			return err
		}
	}
	return nil
}

func extractZipFile(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, rc)
	return err
}

// rewriteDocsHeadings maps terraform-plugin-docs "## Schema" pages onto registry-style
// Argument / Attributes Reference headings (also covers older docs.zip until DocsGen ships).
func rewriteDocsHeadings(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".md") || d.Name() == "_sidebar.md" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		s := string(raw)
		next := s
		next = strings.ReplaceAll(next, "## Schema\n", "## Argument Reference\n")
		next = strings.ReplaceAll(next, "\n### Read-Only\n", "\n## Attributes Reference\n")
		next = strings.ReplaceAll(next, "### Nested Schema for", "### Nested block for")
		next = strings.ReplaceAll(next, "below for nested schema", "below for nested block")
		if next == s {
			return nil
		}
		return os.WriteFile(path, []byte(next), 0o644)
	})
}

func copyPath(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		return copyDir(src, dst)
	}
	return copyFile(src, dst)
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			if err := copyDir(s, d); err != nil {
				return err
			}
		} else {
			if err := copyFile(s, d); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func titleCase(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

func looksLikeVersion(s string) bool {
	if s == "" {
		return false
	}
	parts := strings.Split(s, ".")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, c := range p {
			if c < '0' || c > '9' {
				// allow pre-release suffix on last segment like 1.0.0-rc1 — reject for simplicity
				return false
			}
		}
	}
	return true
}

// compareSemver returns >0 if a>b, <0 if a<b, 0 if equal (numeric dot parts).
func compareSemver(a, b string) int {
	ap := strings.Split(a, ".")
	bp := strings.Split(b, ".")
	n := len(ap)
	if len(bp) > n {
		n = len(bp)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(ap) {
			ai, _ = strconv.Atoi(ap[i])
		}
		if i < len(bp) {
			bi, _ = strconv.Atoi(bp[i])
		}
		if ai != bi {
			return ai - bi
		}
	}
	return 0
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func bytesPreview(b []byte) string {
	s := string(b)
	if len(s) > 120 {
		return s[:120] + "…"
	}
	return s
}
