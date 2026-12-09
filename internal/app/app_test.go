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

	// 1. Embedded portal renders HTML with injected prefix.
	rrRoot := httptest.NewRecorder()
	h.ServeHTTP(rrRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if rrRoot.Code != http.StatusOK || !strings.Contains(rrRoot.Body.String(), `"/api/v1"`) {
		t.Fatalf("root portal failed: status=%d", rrRoot.Code)
	}

	// 2. /api/v1/meta advertises all 4 modules.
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
}
