package main

import (
	"encoding/json"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

const defaultListen = "127.0.0.1:8081"

// runServe exposes GET /version and POST /refresh, plus the hourly refresh loop.
// Intended to run behind nginx on loopback only. POST /refresh is anonymous —
// network isolation is the access control.
func runServe(htmlRoot, cfgPath string) {
	info := loadVersionInfo()
	if err := writeVersionJSON(htmlRoot, info); err != nil {
		log.Printf("version.json write failed: %v", err)
	}

	var mu sync.Mutex
	listen := envOr("REFRESH_LISTEN", defaultListen)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, info)
	})
	mux.HandleFunc("POST /refresh", func(w http.ResponseWriter, r *http.Request) {
		if !mu.TryLock() {
			// ponytail: skip overlapping refreshes; queue if ops need wait-for-done
			writeJSON(w, http.StatusConflict, map[string]any{
				"ok": false, "error": "refresh already running",
			})
			return
		}
		go func() {
			defer mu.Unlock()
			cfg, err := loadConfig(cfgPath)
			if err != nil {
				log.Printf("refresh: load config: %v", err)
				return
			}
			log.Print("refresh: started (HTTP)")
			refreshAll(htmlRoot, cfg)
			log.Print("refresh: finished (HTTP)")
		}()
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
	})

	go hourlyLoop(htmlRoot, cfgPath, &mu)

	log.Printf("refresh serve listening on %s", listen)
	srv := &http.Server{
		Addr:              listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		log.Fatal(err)
	}
	if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatal(err)
	}
}

func hourlyLoop(htmlRoot, cfgPath string, mu *sync.Mutex) {
	sec, _ := strconv.Atoi(envOr("REFRESH_SECONDS", "3600"))
	if sec <= 0 {
		sec = 3600
	}
	t := time.NewTicker(time.Duration(sec) * time.Second)
	defer t.Stop()
	for range t.C {
		if !mu.TryLock() {
			log.Print("refresh: skipped hourly (already running)")
			continue
		}
		cfg, err := loadConfig(cfgPath)
		if err != nil {
			mu.Unlock()
			log.Printf("refresh: load config: %v", err)
			continue
		}
		log.Print("refresh: started (hourly)")
		refreshAll(htmlRoot, cfg)
		log.Print("refresh: finished (hourly)")
		mu.Unlock()
	}
}

type versionInfoJSON struct {
	Chart    string `json:"chart"`
	Version  string `json:"version"`
	Created  string `json:"created"`
	Revision string `json:"revision"`
}

func loadVersionInfo() versionInfoJSON {
	return versionInfoJSON{
		Chart:    envOr("CHART_VERSION", envOr("IMAGE_VERSION", "dev")),
		Version:  envOr("IMAGE_VERSION", "dev"),
		Created:  envOr("CREATED", ""),
		Revision: envOr("REVISION", ""),
	}
}

func writeVersionJSON(htmlRoot string, info versionInfoJSON) error {
	raw, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(htmlRoot, "version.json"), raw)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
