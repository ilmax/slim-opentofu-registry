package main

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const defaultConfigPath = "/etc/slim-opentofu-registry/providers.yaml"

type Config struct {
	Site      Site       `yaml:"site"`
	Providers []Provider `yaml:"providers"`
}

// Site is homepage / Docsify chrome copy. Empty title → "Provider Registry";
// empty description omits the blurb under the title.
type Site struct {
	Title       string `yaml:"title"`
	Description string `yaml:"description"`
}

func (c Config) siteTitle() string {
	if t := strings.TrimSpace(c.Site.Title); t != "" {
		return t
	}
	return "Provider Registry"
}

type Provider struct {
	Slug     string   `yaml:"slug"`
	Title    string   `yaml:"title"`
	Docs     DocsSpec `yaml:"docs"`
	Registry Registry `yaml:"registry"`
	// MinVersion (e.g. "0.2.4") makes refresh cache every release >= it and
	// ignore older ones. Empty = every release the GitHub-style release API lists.
	MinVersion string `yaml:"min_version"`
}

type DocsSpec struct {
	API   string `yaml:"api"`
	Owner string `yaml:"owner"`
	Repo  string `yaml:"repo"`
	Auth  string `yaml:"auth"` // "" | "spiffe"
	// Source "" = <type>_<ver>_docs.zip release asset;
	// "github" = docs/ from the repo's tag archive (terraform-plugin-docs layout).
	Source string `yaml:"source"`
}

type Registry struct {
	Namespace string   `yaml:"namespace"`
	Type      string   `yaml:"type"`
	Protocols []string `yaml:"protocols"` // default ["6.0"]
	// MirrorHosts (e.g. registry.terraform.io, registry.opentofu.org — the
	// default source host differs per CLI) also publish the network mirror
	// protocol under /mirror/<host>/<namespace>/<type>/.
	MirrorHosts []string `yaml:"mirror_hosts"`
	// SigningKey is used for releases without a _registry.json (plain
	// goreleaser output: SHA256SUMS + .sig only).
	SigningKey SigningKey `yaml:"signing_key"`
}

type SigningKey struct {
	KeyID      string `yaml:"key_id"`
	AsciiArmor string `yaml:"ascii_armor"`
}

func (r Registry) protocols() []string {
	if len(r.Protocols) == 0 {
		return []string{"6.0"}
	}
	return r.Protocols
}

func loadConfig(path string) (Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return Config{}, err
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if len(c.Providers) == 0 {
		return fmt.Errorf("providers: empty")
	}
	seen := map[string]bool{}
	for i, p := range c.Providers {
		if p.Slug == "" {
			return fmt.Errorf("providers[%d]: slug required", i)
		}
		if seen[p.Slug] {
			return fmt.Errorf("providers: duplicate slug %q", p.Slug)
		}
		seen[p.Slug] = true
		if p.Title == "" {
			return fmt.Errorf("providers[%d]: title required", i)
		}
		d := p.Docs
		for _, field := range []struct {
			name, val string
		}{
			{"api", d.API}, {"owner", d.Owner}, {"repo", d.Repo},
		} {
			if field.val == "" {
				return fmt.Errorf("providers[%d].docs.%s required", i, field.name)
			}
		}
		switch d.Source {
		case "", "github":
		default:
			return fmt.Errorf("providers[%d].docs.source: want \"\"|github, got %q", i, d.Source)
		}
		switch d.Auth {
		case "", "spiffe":
		default:
			return fmt.Errorf("providers[%d].docs.auth: want \"\"|spiffe, got %q", i, d.Auth)
		}
		if p.MinVersion != "" && !looksLikeVersion(p.MinVersion) {
			return fmt.Errorf("providers[%d].min_version: want a plain version like 0.2.4, got %q", i, p.MinVersion)
		}
		if p.Registry.Namespace == "" || p.Registry.Type == "" {
			return fmt.Errorf("providers[%d].registry: namespace and type required", i)
		}
	}
	return nil
}

func (c Config) needsSPIFFE() bool {
	for _, p := range c.Providers {
		if p.Docs.Auth == "spiffe" {
			return true
		}
	}
	return false
}

func (p Provider) jwtFor(token string) string {
	if p.Docs.Auth == "spiffe" {
		return token
	}
	return ""
}

func (p Provider) sourceURL() string {
	base := strings.TrimSuffix(p.Docs.API, "/api/v1")
	if base == "https://api.github.com" {
		base = "https://github.com"
	}
	base = strings.TrimSuffix(base, "/")
	return fmt.Sprintf("%s/%s/%s", base, p.Docs.Owner, p.Docs.Repo)
}
