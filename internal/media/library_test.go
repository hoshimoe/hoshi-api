package media

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalAndHybridMediaDeliveryAndSandbox(t *testing.T) {
	tmp := t.TempDir()
	resDir := filepath.Join(tmp, "res")
	if err := os.MkdirAll(filepath.Join(resDir, "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	localContent := []byte("0123456789abcdef_LOCAL_PNG_BYTES")
	if err := os.WriteFile(filepath.Join(resDir, "desktop", "a.png"), localContent, 0o644); err != nil {
		t.Fatal(err)
	}

	// Create a secret file outside resDir and a symlink inside resDir pointing to it.
	secretFile := filepath.Join(tmp, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("TOP_SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(secretFile, filepath.Join(resDir, "desktop", "escape.png"))

	// Remote upstream mock serving fallback item + unsafe Set-Cookie header.
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Set-Cookie", "evil=1")
		if r.Header.Get("Range") == "bytes=0-3" {
			w.Header().Set("Content-Range", "bytes 0-3/12")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("REMO"))
			return
		}
		_, _ = w.Write([]byte("REMOTE_BYTES"))
	}))
	defer remoteSrv.Close()

	catItems := []CatalogItem{
		{ID: ComputeItemID("desktop", "desktop/a.png"), Category: "desktop", Name: "a.png", RelPath: "desktop/a.png", Size: int64(len(localContent))},
		{ID: ComputeItemID("desktop", "desktop/b.png"), Category: "desktop", Name: "b.png", RelPath: "desktop/b.png", Size: 12},
		{ID: ComputeItemID("desktop", "desktop/escape.png"), Category: "desktop", Name: "escape.png", RelPath: "desktop/escape.png", Size: 10},
	}
	catFile := filepath.Join(tmp, "catalog.json")
	rawCat, _ := json.Marshal(catItems)
	if err := os.WriteFile(catFile, rawCat, 0o644); err != nil {
		t.Fatal(err)
	}

	lib, err := NewLibrary("image", "/api/v1", "", tmp, LibraryConfig{
		CatalogFiles:   []string{catFile},
		AllowedFormats: []string{"png"},
		Sources: []SourceConfig{
			{Name: "disk", Type: SourceLocal, RootDir: resDir, Weight: 1},
			{Name: "hyb", Type: SourceHybrid, RootDir: resDir, BaseURL: remoteSrv.URL, Weight: 1},
		},
	}, nil)
	if err != nil {
		t.Fatalf("NewLibrary: %v", err)
	}
	defer lib.Close()

	// 1. Local source must serve catalog item with Range support (206 Partial Content).
	req := httptest.NewRequest(http.MethodGet, "/api/v1/res/image/disk/"+catItems[0].ID, nil)
	req.Header.Set("Range", "bytes=0-9")
	rr := httptest.NewRecorder()
	lib.ServeLocal(rr, req, "disk", catItems[0].ID)
	if rr.Code != http.StatusPartialContent {
		t.Fatalf("local range status=%d, want 206; body=%s", rr.Code, rr.Body.String())
	}
	if rr.Body.String() != "0123456789" {
		t.Fatalf("local range body=%q, want 0123456789", rr.Body.String())
	}
	if rr.Header().Get("ETag") == "" {
		t.Fatalf("expected ETag header on local delivery")
	}

	// 2. Symlink escaping os.Root must NEVER be readable!
	reqEsc := httptest.NewRequest(http.MethodGet, "/api/v1/res/image/disk/"+catItems[2].ID, nil)
	rrEsc := httptest.NewRecorder()
	lib.ServeLocal(rrEsc, reqEsc, "disk", catItems[2].ID)
	if rrEsc.Code == http.StatusOK || strings.Contains(rrEsc.Body.String(), "TOP_SECRET") {
		t.Fatalf("SECURITY FAILURE: symlink escaped os.Root! code=%d body=%q", rrEsc.Code, rrEsc.Body.String())
	}

	// 3. Hybrid source: item a.png hits local disk; item b.png falls back to remote & strips Set-Cookie.
	listed := lib.ListFiltered(nil, "hyb", "")
	var selA, selB Selection
	for _, s := range listed {
		switch s.Item.Name {
		case "a.png":
			selA = s
		case "b.png":
			selB = s
		}
	}
	if !selA.LocalHit || !strings.HasPrefix(selA.PublicURL, "/api/v1/res/image/hyb/") {
		t.Fatalf("expected a.png to be local hit on hybrid source, got %+v", selA)
	}
	if selB.LocalHit || !strings.HasPrefix(selB.PublicURL, remoteSrv.URL) {
		t.Fatalf("expected b.png to fall back to remote on hybrid source, got %+v", selB)
	}

	// Stream remote fallback with Range header & verify Set-Cookie is stripped.
	reqRem := httptest.NewRequest(http.MethodGet, "/api/v1/image/random?delivery=stream", nil)
	reqRem.Header.Set("Range", "bytes=0-3")
	rrRem := httptest.NewRecorder()
	lib.Deliver(rrRem, reqRem, selB, "stream")
	if rrRem.Code != http.StatusPartialContent || rrRem.Body.String() != "REMO" {
		t.Fatalf("remote stream range failed: code=%d body=%q", rrRem.Code, rrRem.Body.String())
	}
	if rrRem.Header().Get("Set-Cookie") != "" {
		t.Fatalf("upstream Set-Cookie leaked through stream proxy!")
	}
}

func TestScanLocalDir(t *testing.T) {
	tmp := t.TempDir()
	_ = os.MkdirAll(filepath.Join(tmp, "desktop"), 0o755)
	_ = os.MkdirAll(filepath.Join(tmp, "mobile"), 0o755)
	_ = os.WriteFile(filepath.Join(tmp, "desktop", "one.webp"), []byte("1234"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "mobile", "two.jpg"), []byte("567890"), 0o644)
	_ = os.WriteFile(filepath.Join(tmp, "desktop", "ignore.txt"), []byte("nope"), 0o644)

	outFile := filepath.Join(tmp, "out.json")
	n, err := ScanLocalDir(tmp, outFile, []string{"webp", "jpg"})
	if err != nil {
		t.Fatalf("ScanLocalDir: %v", err)
	}
	if n != 2 {
		t.Fatalf("scanned=%d, want 2", n)
	}
	items, err := LoadCatalogFile(outFile)
	if err != nil || len(items) != 2 {
		t.Fatalf("LoadCatalogFile: len=%d err=%v", len(items), err)
	}
}
