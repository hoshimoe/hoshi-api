package outbound

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestOutboundSSRFAndRedirectBlock(t *testing.T) {
	pool, err := NewPool(Config{
		FallbackDirect:  true,
		DisableRedirect: true,
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	blockedURLs := []string{
		"http://127.0.0.1/admin",
		"http://localhost/secret",
		"http://169.254.169.254/latest/meta-data",
		"http://10.0.0.1/internal",
		"http://100.64.0.1/cgnat",
		"http://[::1]/loopback",
		"file:///etc/passwd",
	}
	for _, raw := range blockedURLs {
		u, _ := url.Parse(raw)
		if err := pool.ValidateTarget(u); err == nil {
			t.Fatalf("SSRF guard failed to block %q", raw)
		}
	}
}

func TestOutboundFallbackToDirectWhenProxyDown(t *testing.T) {
	directSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("DIRECT_OK"))
	}))
	defer directSrv.Close()

	du, _ := url.Parse(directSrv.URL)
	pool, err := NewPool(Config{
		Strategy:        "failover",
		FallbackDirect:  true,
		AllowLoopback:   true,
		AllowedHosts:    []string{du.Hostname()},
		DisableRedirect: true,
		TimeoutSec:      2,
		Proxies: []ProxyEntry{
			{Name: "dead-proxy", URL: "http://127.0.0.1:1"},
		},
	})
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	defer pool.Close()

	res, err := pool.Do(context.Background(), func(ctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(ctx, http.MethodGet, directSrv.URL, nil)
	}, nil)
	if err != nil {
		t.Fatalf("expected direct fallback to succeed, got err=%v", err)
	}
	defer res.Response.Body.Close()
	if !res.UsedFallback || res.ViaProxy {
		t.Fatalf("expected UsedFallback=true ViaProxy=false, got %+v", res)
	}
}
