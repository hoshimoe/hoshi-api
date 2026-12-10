package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hoshimoe/hoshi-api/internal/app"
	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/modules/image"
	"github.com/hoshimoe/hoshi-api/modules/music"
	"github.com/hoshimoe/hoshi-api/modules/tidbit"
	"github.com/hoshimoe/hoshi-api/modules/translate"
)

func TestStrictConfigRejectsUnknownKeys(t *testing.T) {
	badYAML := []byte("server:\n  listen: ':8080'\n  unknown_bogus_key: true\n")
	if _, err := config.ParseBytes(badYAML); err == nil {
		t.Fatalf("expected strict YAML parser to reject unknown_bogus_key")
	}
}

func TestFullServerEndToEndAndConcurrency(t *testing.T) {
	tmp := t.TempDir()

	// Seed minimal local image, music, and tidbit files.
	_ = os.MkdirAll(filepath.Join(tmp, "res", "image", "desktop"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "res", "image", "desktop", "star.png"), []byte("PNGDATA123456"), 0o644)
	_ = os.MkdirAll(filepath.Join(tmp, "res", "music"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "res", "music", "song.mp3"), []byte("MP3DATA1234567890"), 0o644)

	_ = os.WriteFile(filepath.Join(tmp, "images.json"), []byte(`[
		{"id":"img001","category":"desktop","name":"star.png","rel_path":"desktop/star.png","size":13}
	]`), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "music.json"), []byte(`[
		{"id":"trk001","category":"Hoshi","name":"Starlight","album":"Night","rel_path":"song.mp3","size":17,"duration_sec":180},
		{"id":"trk002","category":"Hoshi","name":"Dawn","album":"Morning","rel_path":"song.mp3","size":17,"duration_sec":210}
	]`), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "tidbit.json"), []byte(`[
		{"category":"科學","content":"中子星密度極高。","source":"天文學","lang":"zh-TW"},
		{"category":"編程","content":"Go 1.24 引入 os.Root 沙盒。","source":"Go","lang":"zh-TW"}
	]`), 0o644)

	cfgYAML := []byte(`
server:
  listen: "127.0.0.1:0"
  api_prefix: "/api/v1"
  public_url: "https://api.example.com"
cluster:
  mode: "standalone"
  node_id: "test-node"
  sqlite_path: "./test.db"
rate_limit:
  enabled: false
modules:
  image:
    enabled: true
    catalog_files: ["./images.json"]
    allowed_formats: ["png"]
    sources:
      - name: "local-disk"
        type: "local"
        root_dir: "./res/image"
        weight: 1
  music:
    enabled: true
    catalog_files: ["./music.json"]
    allowed_formats: ["mp3"]
    sources:
      - name: "local-disk"
        type: "local"
        root_dir: "./res/music"
        weight: 1
  tidbit:
    enabled: true
    data_files: ["./tidbit.json"]
  translate:
    enabled: true
    outbound:
      fallback_direct: true
`)
	cfg, err := config.ParseBytes(cfgYAML)
	if err != nil {
		t.Fatalf("ParseBytes: %v", err)
	}

	reg := module.NewRegistry()
	for _, m := range []module.Module{image.New(), music.New(), tidbit.New(), translate.New()} {
		if err := reg.Register(m); err != nil {
			t.Fatal(err)
		}
	}

	ctx := context.Background()
	srv, err := app.New(ctx, cfg, tmp, "v1.0.0-test", reg)
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer srv.Shutdown(ctx)

	h := srv.Handler()

	// 1. Embedded portal renders HTML with injected prefix and SEO metadata.
	rrRoot := httptest.NewRecorder()
	h.ServeHTTP(rrRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	rootHTML := rrRoot.Body.String()
	if rrRoot.Code != http.StatusOK ||
		!strings.Contains(rootHTML, `window.__HOSHI_API_PREFIX__ = "/api/v1";`) ||
		strings.Contains(rootHTML, `window./api/v1`) ||
		!strings.Contains(rootHTML, `<title>Hoshi API</title>`) ||
		!strings.Contains(rootHTML, `<link rel="canonical" href="https://api.example.com/">`) ||
		!strings.Contains(rootHTML, `"@type": "WebAPI"`) ||
		!strings.Contains(rootHTML, `https://api.example.com/assets/og-card.png`) {
		t.Fatalf("root portal SEO/HTML check failed: status=%d", rrRoot.Code)
	}

	// 1b. SEO & webmanifest crawler endpoints.
	rrRobots := httptest.NewRecorder()
	h.ServeHTTP(rrRobots, httptest.NewRequest(http.MethodGet, "/robots.txt", nil))
	if rrRobots.Code != http.StatusOK || !strings.Contains(rrRobots.Body.String(), "Disallow: /api/v1/") || !strings.Contains(rrRobots.Body.String(), "Sitemap: https://api.example.com/sitemap.xml") {
		t.Fatalf("robots.txt failed: status=%d body=%q", rrRobots.Code, rrRobots.Body.String())
	}

	rrSitemap := httptest.NewRecorder()
	h.ServeHTTP(rrSitemap, httptest.NewRequest(http.MethodGet, "/sitemap.xml", nil))
	if rrSitemap.Code != http.StatusOK || !strings.Contains(rrSitemap.Body.String(), "<loc>https://api.example.com/</loc>") {
		t.Fatalf("sitemap.xml failed: status=%d body=%q", rrSitemap.Code, rrSitemap.Body.String())
	}

	rrManifest := httptest.NewRecorder()
	h.ServeHTTP(rrManifest, httptest.NewRequest(http.MethodGet, "/site.webmanifest", nil))
	if rrManifest.Code != http.StatusOK || !strings.Contains(rrManifest.Body.String(), `"Hoshi API"`) {
		t.Fatalf("site.webmanifest failed: status=%d", rrManifest.Code)
	}

	rrFav := httptest.NewRecorder()
	h.ServeHTTP(rrFav, httptest.NewRequest(http.MethodGet, "/favicon.ico", nil))
	if rrFav.Code != http.StatusOK || rrFav.Header().Get("Content-Type") != "image/x-icon" || rrFav.Body.Len() < 100 {
		t.Fatalf("favicon.ico failed: status=%d ct=%q len=%d", rrFav.Code, rrFav.Header().Get("Content-Type"), rrFav.Body.Len())
	}

	rrApple := httptest.NewRecorder()
	h.ServeHTTP(rrApple, httptest.NewRequest(http.MethodGet, "/apple-touch-icon.png", nil))
	if rrApple.Code != http.StatusOK || rrApple.Header().Get("Content-Type") != "image/png" || rrApple.Body.Len() < 100 {
		t.Fatalf("apple-touch-icon.png failed: status=%d ct=%q len=%d", rrApple.Code, rrApple.Header().Get("Content-Type"), rrApple.Body.Len())
	}

	// 2. /api/v1/meta advertises all 4 modules with live data-driven param options.
	rrMeta := httptest.NewRecorder()
	h.ServeHTTP(rrMeta, httptest.NewRequest(http.MethodGet, "/api/v1/meta", nil))
	if rrMeta.Code != http.StatusOK {
		t.Fatalf("meta status=%d", rrMeta.Code)
	}
	var metaResp struct {
		Modules []module.Descriptor `json:"modules"`
	}
	if err := json.Unmarshal(rrMeta.Body.Bytes(), &metaResp); err != nil || len(metaResp.Modules) != 4 {
		t.Fatalf("unexpected meta modules=%d err=%v", len(metaResp.Modules), err)
	}
	findParam := func(modID, epID, paramName string) *module.ParamSpec {
		for _, m := range metaResp.Modules {
			if m.ID != modID {
				continue
			}
			for _, ep := range m.Endpoints {
				if ep.ID != epID {
					continue
				}
				for i := range ep.Params {
					if ep.Params[i].Name == paramName {
						return &ep.Params[i]
					}
				}
			}
		}
		return nil
	}
	hasOpt := func(p *module.ParamSpec, val string, minCount int) bool {
		if p == nil {
			return false
		}
		for _, o := range p.Options {
			if o.Value == val && o.Count >= minCount {
				return true
			}
		}
		return false
	}

	if p := findParam("image", "image_random", "source"); p == nil || p.Type != "select" || !hasOpt(p, "local-disk", 1) {
		t.Fatalf("expected image source select with local-disk option, got %+v", p)
	}
	if p := findParam("image", "image_random", "category"); p == nil || p.Type != "select" || !hasOpt(p, "desktop", 1) {
		t.Fatalf("expected image category select with desktop count, got %+v", p)
	}
	if p := findParam("image", "image_random", "min_size"); p == nil || len(p.Description) == 0 {
		t.Fatalf("expected image min_size param with unit hint description, got %+v", p)
	}
	if p := findParam("image", "image_random", "max_size"); p == nil || len(p.Description) == 0 {
		t.Fatalf("expected image max_size param with unit hint description, got %+v", p)
	}
	if p := findParam("music", "music_random", "artist"); p == nil || p.Type != "combobox" || !hasOpt(p, "Hoshi", 2) {
		t.Fatalf("expected music artist combobox with Hoshi(2), got %+v", p)
	}
	if p := findParam("music", "music_random", "min_size"); p == nil || len(p.Description) == 0 {
		t.Fatalf("expected music min_size param with unit hint description, got %+v", p)
	}
	if p := findParam("music", "music_tracks", "source"); p == nil || p.Type != "select" || !hasOpt(p, "local-disk", 2) {
		t.Fatalf("expected music_tracks source select with local-disk(2), got %+v", p)
	}
	// Reject inverted min_size > max_size range with HTTP 400.
	rrBadSize := httptest.NewRecorder()
	h.ServeHTTP(rrBadSize, httptest.NewRequest(http.MethodGet, "/api/v1/image/random?min_size=5mb&max_size=1mb&delivery=json", nil))
	if rrBadSize.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when min_size > max_size, got %d", rrBadSize.Code)
	}
	if p := findParam("tidbit", "tidbit_items", "category"); p == nil || p.Type != "select" || !hasOpt(p, "科學", 1) || !hasOpt(p, "編程", 1) {
		t.Fatalf("expected tidbit_items category select with loaded categories, got %+v", p)
	}
	if p := findParam("tidbit", "tidbit_items", "lang"); p == nil || p.Type != "select" || !hasOpt(p, "zh-TW", 2) {
		t.Fatalf("expected tidbit_items lang select with zh-TW(2), got %+v", p)
	}
	if p := findParam("translate", "translate_post", "source"); p == nil || p.Type != "select" || len(p.Options) < 20 {
		t.Fatalf("expected translate source select with >=20 languages, got %+v", p)
	}

	// 3. Music cursor pagination walks across page 1 -> page 2.
	rrP1 := httptest.NewRecorder()
	h.ServeHTTP(rrP1, httptest.NewRequest(http.MethodGet, "/api/v1/music/tracks?limit=1", nil))
	var p1 struct {
		Items      []map[string]any `json:"items"`
		NextCursor string           `json:"next_cursor"`
		Total      int              `json:"total"`
	}
	_ = json.Unmarshal(rrP1.Body.Bytes(), &p1)
	if len(p1.Items) != 1 || p1.Total != 2 || p1.NextCursor == "" {
		t.Fatalf("unexpected music page 1: %+v", p1)
	}
	rrP2 := httptest.NewRecorder()
	h.ServeHTTP(rrP2, httptest.NewRequest(http.MethodGet, "/api/v1/music/tracks?limit=1&cursor="+p1.NextCursor, nil))
	var p2 struct {
		Items      []map[string]any `json:"items"`
		NextCursor string           `json:"next_cursor"`
	}
	_ = json.Unmarshal(rrP2.Body.Bytes(), &p2)
	if len(p2.Items) != 1 || p2.NextCursor != "" {
		t.Fatalf("unexpected music page 2: %+v", p2)
	}

	// 4. Concurrent stress test under -race across image/music/tidbit + stats flush.
	var wg sync.WaitGroup
	paths := []string{
		"/api/v1/image/random?delivery=json",
		"/api/v1/music/random?delivery=json",
		"/api/v1/tidbit/random?lang=zh-TW",
		"/api/v1/health",
	}
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, paths[idx%len(paths)], nil))
			if rr.Code != http.StatusOK {
				t.Errorf("concurrent req %s failed: %d %s", paths[idx%len(paths)], rr.Code, rr.Body.String())
			}
		}(i)
	}
	wg.Wait()

	// Flush & verify stats reflect all 15 module calls.
	if err := srv.Coordinator().Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	rrStats := httptest.NewRecorder()
	h.ServeHTTP(rrStats, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))
	var st struct {
		TotalCalls int64 `json:"total_calls"`
		TodayCalls int64 `json:"today_calls"`
	}
	_ = json.Unmarshal(rrStats.Body.Bytes(), &st)
	if st.TotalCalls != 15 || st.TodayCalls != 15 {
		t.Fatalf("expected 15 total/today calls, got %+v", st)
	}

	// 5. Verify paginated and searchable /api/v1/recent history.
	type recentResp struct {
		Items []struct {
			ID       int64  `json:"id"`
			Module   string `json:"module"`
			Category string `json:"category"`
			Label    string `json:"label"`
			RefURL   string `json:"ref_url"`
		} `json:"items"`
		Count      int    `json:"count"`
		Total      int64  `json:"total"`
		HasMore    bool   `json:"has_more"`
		NextCursor string `json:"next_cursor"`
	}
	seenIDs := make(map[int64]bool)
	cursor := ""
	pages := 0
	for {
		u := "/api/v1/recent?limit=6"
		if cursor != "" {
			u += "&cursor=" + cursor
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, u, nil))
		if rr.Code != http.StatusOK {
			t.Fatalf("recent page %d failed: %d %s", pages, rr.Code, rr.Body.String())
		}
		var rp recentResp
		if err := json.Unmarshal(rr.Body.Bytes(), &rp); err != nil {
			t.Fatalf("decode recent: %v", err)
		}
		if rp.Total != 15 {
			t.Fatalf("expected total=15, got %d", rp.Total)
		}
		for _, it := range rp.Items {
			if seenIDs[it.ID] {
				t.Fatalf("duplicate recent ID %d across cursor pages", it.ID)
			}
			seenIDs[it.ID] = true
		}
		pages++
		if !rp.HasMore {
			if rp.NextCursor != "" {
				t.Fatalf("expected empty next_cursor when has_more=false")
			}
			break
		}
		if rp.NextCursor == "" || pages > 5 {
			t.Fatalf("pagination stuck: pages=%d cursor=%q", pages, rp.NextCursor)
		}
		cursor = rp.NextCursor
	}
	if len(seenIDs) != 15 {
		t.Fatalf("expected 15 unique recent items across pages, got %d", len(seenIDs))
	}

	// Search & module filter on /api/v1/recent.
	rrSearch := httptest.NewRecorder()
	h.ServeHTTP(rrSearch, httptest.NewRequest(http.MethodGet, "/api/v1/recent?module=image&q=star.png&limit=10", nil))
	var sr recentResp
	_ = json.Unmarshal(rrSearch.Body.Bytes(), &sr)
	if sr.Total != 5 || sr.Count != 5 || sr.HasMore {
		t.Fatalf("expected 5 matching image calls for q=star.png, got %+v", sr)
	}
}
