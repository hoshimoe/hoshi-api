package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
)

func TestLimiterBurstRefillAndMiddleware(t *testing.T) {
	lim := New(Config{Enabled: true, RequestsPerMinute: 60, Burst: 2})
	defer lim.Stop()

	base := time.Now()
	if d := lim.allowAt("1.2.3.4", base); !d.Allowed || d.Remaining != 1 {
		t.Fatalf("req 1 unexpected: %+v", d)
	}
	if d := lim.allowAt("1.2.3.4", base); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("req 2 unexpected: %+v", d)
	}
	if d := lim.allowAt("1.2.3.4", base); d.Allowed || d.RetryAfter <= 0 {
		t.Fatalf("req 3 should be blocked: %+v", d)
	}
	// After 1.1s at 60/min (1/sec), one token refills.
	if d := lim.allowAt("1.2.3.4", base.Add(1100*time.Millisecond)); !d.Allowed {
		t.Fatalf("req after refill should pass: %+v", d)
	}

	// Verify HTTP middleware emits 429 + Retry-After header.
	ext, _ := httpkit.NewIPExtractor(nil)
	mw := lim.Middleware(ext, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = "198.51.100.10:1111"
		rr := httptest.NewRecorder()
		mw.ServeHTTP(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("req %d expected 200, got %d", i, rr.Code)
		}
	}
	reqBlocked := httptest.NewRequest(http.MethodGet, "/", nil)
	reqBlocked.RemoteAddr = "198.51.100.10:1111"
	rrBlocked := httptest.NewRecorder()
	mw.ServeHTTP(rrBlocked, reqBlocked)
	if rrBlocked.Code != http.StatusTooManyRequests || rrBlocked.Header().Get("Retry-After") == "" {
		t.Fatalf("expected 429 with Retry-After, got code=%d retry=%q", rrBlocked.Code, rrBlocked.Header().Get("Retry-After"))
	}
}
