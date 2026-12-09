package translate

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/outbound"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

func TestTranslateProxyFailoverCacheAndZeroLeak(t *testing.T) {
	var proxy1Hits, proxy2Hits atomic.Int32

	// Proxy 1 simulates a Google 429 rate-limited exit IP.
	proxy1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy1Hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("rate limited"))
	}))
	defer proxy1.Close()

	// Proxy 2 returns valid Google gtx JSON.
	proxy2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxy2Hits.Add(1)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write([]byte(`[[["你好，星空","Hello, starry sky",null,null,10]],null,"en",null,null,[["Hello",null,[["哈囉",0,true]]]]]`))
	}))
	defer proxy2.Close()

	mod := New()
	err := mod.InitWithConfig(module.RuntimeDeps{APIPrefix: "/api/v1"}, Config{
		Enabled:       true,
		EndpointURL:   "http://127.0.0.1:9999/translate_a/single", // routed via HTTP proxies
		AllowLoopback: true,
		MaxChars:      100,
		MaxBatch:      5,
		RateLimit:     ratelimit.Config{Enabled: true, RequestsPerMinute: 120, Burst: 20},
		Outbound: outbound.Config{
			Strategy:       "failover",
			FallbackDirect: false,
			MaxAttempts:    3,
			CooldownSec:    30,
			Proxies: []outbound.ProxyEntry{
				{Name: "p1-secret-name", URL: proxy1.URL, Weight: 1},
				{Name: "p2-secret-name", URL: proxy2.URL, Weight: 1},
			},
		},
	})
	if err != nil {
		t.Fatalf("InitWithConfig: %v", err)
	}
	defer mod.Close(t.Context())

	mux := http.NewServeMux()
	ipExt, _ := httpkit.NewIPExtractor(nil)
	mod.RegisterRoutes(module.NewRouter(mux, "/api/v1", ipExt))

	// First request: hits proxy1 (429 -> cooldown) -> transparently fails over to proxy2 (200).
	body := `{"text":"Hello, starry sky","source":"auto","target":"zh-TW"}`
	req1 := httptest.NewRequest(http.MethodPost, "/api/v1/translate", strings.NewReader(body))
	req1.Header.Set("Content-Type", "application/json")
	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, req1)

	if rr1.Code != http.StatusOK {
		t.Fatalf("first translate status=%d body=%s", rr1.Code, rr1.Body.String())
	}
	var res1 translateResult
	if err := json.Unmarshal(rr1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if res1.TranslatedText != "你好，星空" || res1.DetectedSource != "en" || res1.Cached {
		t.Fatalf("unexpected res1: %+v", res1)
	}
	if proxy1Hits.Load() != 1 || proxy2Hits.Load() != 1 {
		t.Fatalf("expected failover p1=1 p2=1, got p1=%d p2=%d", proxy1Hits.Load(), proxy2Hits.Load())
	}

	// Second identical request: must hit LRU cache with zero upstream calls.
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/translate", strings.NewReader(body))
	req2.Header.Set("Content-Type", "application/json")
	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, req2)

	var res2 translateResult
	_ = json.Unmarshal(rr2.Body.Bytes(), &res2)
	if !res2.Cached || proxy2Hits.Load() != 1 {
		t.Fatalf("expected LRU cache hit, got res2=%+v p2Hits=%d", res2, proxy2Hits.Load())
	}

	// Verify anti-abuse max_chars enforcement.
	longBody, _ := json.Marshal(map[string]any{"text": strings.Repeat("a", 150), "target": "en"})
	reqLong := httptest.NewRequest(http.MethodPost, "/api/v1/translate", bytes.NewReader(longBody))
	rrLong := httptest.NewRecorder()
	mux.ServeHTTP(rrLong, reqLong)
	if rrLong.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for overlong text, got %d", rrLong.Code)
	}

	// Verify Health() NEVER leaks proxy URLs or names.
	healthBytes, _ := json.Marshal(mod.Health(t.Context()))
	healthStr := string(healthBytes)
	for _, secret := range []string{proxy1.URL, proxy2.URL, "p1-secret-name", "p2-secret-name"} {
		if strings.Contains(healthStr, secret) {
			t.Fatalf("SECURITY FAILURE: health leaked proxy secret %q in %s", secret, healthStr)
		}
	}
}
