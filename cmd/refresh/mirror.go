package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// writeMirror emits the provider network mirror protocol files
// (<html>/mirror/<host>/<ns>/<type>/{index.json,<ver>.json}) from the
// per-platform download JSONs already written for the registry protocol.
// Archives point at the cached zips under /dl/ with zh: (zip SHA-256) hashes.
func writeMirror(htmlRoot string, reg Registry, outBase string) error {
	if len(reg.MirrorHosts) == 0 {
		return nil
	}

	type archive struct {
		URL    string   `json:"url"`
		Hashes []string `json:"hashes"`
	}
	versions := map[string]struct{}{}
	perVersion := map[string][]byte{}
	entries, err := os.ReadDir(outBase)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || !looksLikeVersion(e.Name()) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(outBase, e.Name(), "download", "*", "*.json"))
		archives := map[string]archive{}
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				return err
			}
			var d struct {
				OS, Arch, Filename, Shasum string
			}
			if err := json.Unmarshal(raw, &d); err != nil || d.Shasum == "" {
				continue
			}
			archives[d.OS+"_"+d.Arch] = archive{
				URL:    "/dl/" + reg.Type + "/" + e.Name() + "/" + d.Filename,
				Hashes: []string{"zh:" + d.Shasum},
			}
		}
		if len(archives) == 0 {
			continue
		}
		raw, _ := json.Marshal(map[string]any{"archives": archives})
		perVersion[e.Name()] = raw
		versions[e.Name()] = struct{}{}
	}

	index, _ := json.Marshal(map[string]any{"versions": versions})
	for _, host := range reg.MirrorHosts {
		dir := filepath.Join(htmlRoot, "mirror", host, reg.Namespace, reg.Type)
		for v, raw := range perVersion {
			if err := atomicWrite(filepath.Join(dir, v+".json"), raw); err != nil {
				return err
			}
		}
		if err := atomicWrite(filepath.Join(dir, "index.json"), index); err != nil {
			return err
		}
	}
	return nil
}
