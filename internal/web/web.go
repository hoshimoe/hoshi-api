// Package web serves the embedded data-driven modern frontend for Hoshi API
// with automatic content-hash asset versioning and built-in SEO endpoints
// (/robots.txt, /sitemap.xml, /site.webmanifest, canonical & Open Graph tags).
package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io/fs"
	"net/http"
	"sort"
	"strings"
)

//go:embed assets/*
var assetFS embed.FS

// Options configures the embedded portal HTTP handler.
type Options struct {
	APIPrefix string
	PublicURL string
}

// Handler returns an HTTP handler serving the embedded frontend with apiPrefix.
func Handler(apiPrefix string) http.Handler {
	return HandlerWithOptions(Options{APIPrefix: apiPrefix})
}

// HandlerWithOptions returns an HTTP handler serving the embedded frontend,
// content-hashed assets, and SEO metadata endpoints (/robots.txt, /sitemap.xml,
// /site.webmanifest).
func HandlerWithOptions(opts Options) http.Handler {
	sub, err := fs.Sub(assetFS, "assets")
	if err != nil {
		panic(err)
	}
	rawIndex, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		panic(err)
	}
	assetVer := computeAssetVersion(sub)
	prefix := strings.TrimRight(strings.TrimSpace(opts.APIPrefix), "/")
	if prefix == "" {
		prefix = "/api/v1"
	}
	publicURL := strings.TrimRight(strings.TrimSpace(opts.PublicURL), "/")

	var canonicalTag string
	ogImage := "/assets/og-card.png?v=" + assetVer
	jsonLDURL := "/"
	if publicURL != "" {
		escapedRoot := html.EscapeString(publicURL + "/")
		canonicalTag = fmt.Sprintf("<link rel=\"canonical\" href=\"%s\">\n  <meta property=\"og:url\" content=\"%s\">", escapedRoot, escapedRoot)
		ogImage = publicURL + ogImage
		jsonLDURL = publicURL + "/"
	}
	jsonLDURLRaw, _ := json.Marshal(jsonLDURL)
	apiPrefixRaw, _ := json.Marshal(prefix)

	renderedIndex := bytes.ReplaceAll(rawIndex, []byte(`"__HOSHI_API_PREFIX__"`), apiPrefixRaw)
	renderedIndex = bytes.ReplaceAll(renderedIndex, []byte("__HOSHI_ASSET_VER__"), []byte(assetVer))
	renderedIndex = bytes.ReplaceAll(renderedIndex, []byte("__HOSHI_CANONICAL_TAG__"), []byte(canonicalTag))
	renderedIndex = bytes.ReplaceAll(renderedIndex, []byte("__HOSHI_OG_IMAGE__"), []byte(html.EscapeString(ogImage)))
	renderedIndex = bytes.ReplaceAll(renderedIndex, []byte("\"__HOSHI_PUBLIC_URL__\""), jsonLDURLRaw)

	robotsBody := buildRobotsTxt(prefix, publicURL)
	manifestBody := buildManifest(assetVer)
	faviconICO, _ := fs.ReadFile(sub, "favicon.ico")
	appleIconPNG, _ := fs.ReadFile(sub, "apple-touch-icon.png")

	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		p := r.URL.Path
		switch p {
		case "/", "/index.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-cache")
			if r.Method != http.MethodHead {
				_, _ = w.Write(renderedIndex)
			}
			return
		case "/favicon.ico":
			w.Header().Set("Content-Type", "image/x-icon")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if r.Method != http.MethodHead {
				_, _ = w.Write(faviconICO)
			}
			return
		case "/apple-touch-icon.png":
			w.Header().Set("Content-Type", "image/png")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if r.Method != http.MethodHead {
				_, _ = w.Write(appleIconPNG)
			}
			return
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			if r.Method != http.MethodHead {
				_, _ = w.Write(robotsBody)
			}
			return
		case "/sitemap.xml":
			base := publicURL
			if base == "" {
				base = inferSafeOrigin(r)
			}
			body := buildSitemapXML(base)
			w.Header().Set("Content-Type", "application/xml; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=3600")
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
			return
		case "/site.webmanifest":
			w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			if r.Method != http.MethodHead {
				_, _ = w.Write(manifestBody)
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

func buildRobotsTxt(apiPrefix, publicURL string) []byte {
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	b.WriteString("Allow: /\n")
	b.WriteString("Allow: /assets/\n")
	b.WriteString("Disallow: ")
	b.WriteString(apiPrefix)
	b.WriteString("/\n")
	if publicURL != "" {
		b.WriteString("\nSitemap: ")
		b.WriteString(publicURL)
		b.WriteString("/sitemap.xml\n")
	}
	return []byte(b.String())
}

func buildSitemapXML(baseURL string) []byte {
	loc := strings.TrimRight(baseURL, "/") + "/"
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(loc))
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url>
    <loc>%s</loc>
    <changefreq>daily</changefreq>
    <priority>1.0</priority>
  </url>
</urlset>
`, escaped.String()))
}

func buildManifest(assetVer string) []byte {
	m := map[string]any{
		"name":             "Hoshi API",
		"short_name":       "Hoshi API",
		"description":      "Open API for random imagery, lossless music, multilingual trivia, and instant translation.",
		"start_url":        "/",
		"display":          "standalone",
		"background_color": "#f6f2ea",
		"theme_color":      "#f6f2ea",
		"icons": []map[string]any{
			{
				"src":     "/assets/favicon.svg?v=" + assetVer,
				"sizes":   "any",
				"type":    "image/svg+xml",
				"purpose": "any",
			},
			{
				"src":     "/assets/apple-touch-icon.png?v=" + assetVer,
				"sizes":   "180x180",
				"type":    "image/png",
				"purpose": "any",
			},
		},
	}
	raw, _ := json.MarshalIndent(m, "", "  ")
	return append(raw, '\n')
}

func inferSafeOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\<>\"'") {
		return "http://localhost"
	}
	return scheme + "://" + host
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
