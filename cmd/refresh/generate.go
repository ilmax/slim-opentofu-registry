package main

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
)

func writeDocsifyConfig(htmlRoot string, cfg Config) error {
	var aliases []string
	for _, p := range cfg.Providers {
		// Docsify loadSidebar:true fetches _sidebar.md relative to the current
		// page (e.g. /example/resources/_sidebar.md). Map those back to the
		// real sidebar at the provider root or version root.
		// Directory routes → index.md (Docsify defaults to README.md).
		aliases = append(aliases,
			fmt.Sprintf("    '/%s/?': '/%s/index.md',", p.Slug, p.Slug),
			fmt.Sprintf("    '/%s/(\\\\d+\\\\.\\\\d+(?:\\\\.\\\\d+)?)/': '/%s/$1/index.md',", p.Slug, p.Slug),
			fmt.Sprintf("    '/%s/(\\\\d+\\\\.\\\\d+(?:\\\\.\\\\d+)?)/.*/_sidebar\\\\.md': '/%s/$1/_sidebar.md',", p.Slug, p.Slug),
			fmt.Sprintf("    '/%s/.*/_sidebar\\\\.md': '/%s/_sidebar.md',", p.Slug, p.Slug),
		)
	}

	var b strings.Builder
	b.WriteString("window.$docsify = {\n")
	fmt.Fprintf(&b, "  name: '%s',\n", strings.ReplaceAll(cfg.siteTitle(), `'`, `\'`))
	b.WriteString("  loadSidebar: true,\n")
	b.WriteString("  subMaxLevel: 1,\n")
	b.WriteString("  homepage: 'README.md',\n")
	b.WriteString("  routerMode: 'history',\n")
	b.WriteString("  relativePath: true,\n")
	b.WriteString("  notFoundPage: true,\n")
	b.WriteString("  alias: {\n")
	b.WriteString(strings.Join(aliases, "\n"))
	b.WriteString("\n  },\n")
	b.WriteString("};\n")
	return atomicWrite(filepath.Join(htmlRoot, "docsify-config.js"), []byte(b.String()))
}

func writeHomepage(htmlRoot string, cfg Config) error {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", cfg.siteTitle())
	if desc := strings.TrimSpace(cfg.Site.Description); desc != "" {
		b.WriteString(desc)
		b.WriteString("\n\n")
	}
	b.WriteString(`<div class="provider-cards">` + "\n")
	for _, p := range cfg.Providers {
		latest := ""
		if raw, err := os.ReadFile(filepath.Join(htmlRoot, p.Slug, "meta.json")); err == nil {
			var meta providerMeta
			if json.Unmarshal(raw, &meta) == nil {
				latest = meta.Latest
			}
		}
		title := html.EscapeString(p.Title)
		nsType := html.EscapeString(p.Registry.Namespace + "/" + p.Registry.Type)
		fmt.Fprintf(&b, `  <a class="provider-card" href="/%s/">`, p.Slug)
		b.WriteByte('\n')
		fmt.Fprintf(&b, `    <div class="provider-card__title">%s</div>`+"\n", title)
		fmt.Fprintf(&b, `    <div class="provider-card__id"><code>%s</code></div>`+"\n", nsType)
		if latest != "" {
			fmt.Fprintf(&b, `    <div class="provider-card__badge">latest %s</div>`+"\n", html.EscapeString(latest))
		}
		b.WriteString("  </a>\n")
	}
	b.WriteString("</div>\n")
	return atomicWrite(filepath.Join(htmlRoot, "README.md"), []byte(b.String()))
}
