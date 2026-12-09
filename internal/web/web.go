// Package web serves the embedded data-driven modern frontend for hoshi-api
// with automatic content-hash asset versioning so upgrades never serve stale CSS/JS.
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"net/http"
	"sort"
	"strings"
)

//go:embed assets/*
var assetFS embed.FS

// Handler returns an HTTP handler serving the embedded frontend with apiPrefix
// and an automatic content hash injected into index.html.
func Handler(apiPrefix string) http.Handler {
	sub, err := fs.Sub(assetFS, "assets")
	if err != nil {
		panic(err)
	}
	rawIndex, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		panic(err)
	}
	assetVer := computeAssetVersion(sub)
	prefix := strings.TrimRight(strings.TrimSpace(apiPrefix), "/")
	if prefix == "" {
		prefix = "/api/v1"
	}
	renderedIndex := bytes.ReplaceAll(rawIndex, []byte("__HOSHI_API_PREFIX__"), []byte(prefix))
	renderedIndex = bytes.ReplaceAll(renderedIndex, []byte("__HOSHI_ASSET_VER__"), []byte(assetVer))

	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		p := r.URL.Path
		if p == "/" || p == "/index.html" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			_, _ = w.Write(renderedIndex)
			return
		}
		if p == "/favicon.ico" {
			data, _ := fs.ReadFile(sub, "favicon.svg")
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if r.Method != http.MethodHead {
				_, _ = w.Write(data)
			}
			return
		}
		if strings.HasPrefix(p, "/assets/") {
			r2 := r.Clone(r.Context())
			r2.URL.Path = strings.TrimPrefix(p, "/assets")
			if r.URL.Query().Get("v") == assetVer {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fileServer.ServeHTTP(w, r2)
			return
		}
		http.NotFound(w, r)
	})
}

func computeAssetVersion(sub fs.FS) string {
	entries, err := fs.ReadDir(sub, ".")
	if err != nil {
		return "v1"
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	h := sha256.New()
	for _, name := range names {
		h.Write([]byte(name))
		if data, err := fs.ReadFile(sub, name); err == nil {
			h.Write(data)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:10]
}
