// Package web serves the embedded data-driven modern frontend for hoshi-api.
package web

import (
	"bytes"
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed assets/*
var assetFS embed.FS

// Handler returns an HTTP handler serving the embedded frontend with apiPrefix
// injected into index.html so the SPA works cleanly under any configured prefix.
func Handler(apiPrefix string) http.Handler {
	sub, err := fs.Sub(assetFS, "assets")
	if err != nil {
		panic(err)
	}
	rawIndex, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		panic(err)
	}
	prefix := strings.TrimRight(strings.TrimSpace(apiPrefix), "/")
	if prefix == "" {
		prefix = "/api/v1"
	}
	renderedIndex := bytes.ReplaceAll(rawIndex, []byte("__HOSHI_API_PREFIX__"), []byte(prefix))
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
			w.Header().Set("Cache-Control", "public, max-age=3600")
			fileServer.ServeHTTP(w, r2)
			return
		}
		// Clean 404 for unknown paths rather than silently serving index.html on typos.
		http.NotFound(w, r)
	})
}
