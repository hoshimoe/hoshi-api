package httpkit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIPExtractorTrustedProxySecurity(t *testing.T) {
	ext, err := NewIPExtractor([]string{"127.0.0.1/32", "10.0.0.0/8"})
	if err != nil {
		t.Fatalf("NewIPExtractor: %v", err)
	}

	// Untrusted peer attempting to spoof X-Forwarded-For must be ignored.
	r1 := httptest.NewRequest(http.MethodGet, "/", nil)
	r1.RemoteAddr = "203.0.113.50:54321"
	r1.Header.Set("X-Forwarded-For", "1.2.3.4")
	if got := ext.Extract(r1); got != "203.0.113.50" {
		t.Fatalf("untrusted spoofed XFF accepted: got %q, want 203.0.113.50", got)
	}

	// Trusted proxy chain: rightmost untrusted hop must win over attacker-prepended IP.
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.RemoteAddr = "127.0.0.1:12345"
	r2.Header.Set("X-Forwarded-For", "9.9.9.9, 198.51.100.77, 10.0.0.5")
	if got := ext.Extract(r2); got != "198.51.100.77" {
		t.Fatalf("rightmost untrusted hop failed: got %q, want 198.51.100.77", got)
	}

	// Trusted proxy with X-Real-IP fallback.
	r3 := httptest.NewRequest(http.MethodGet, "/", nil)
	r3.RemoteAddr = "10.1.2.3:443"
	r3.Header.Set("X-Real-IP", "198.51.100.88")
	if got := ext.Extract(r3); got != "198.51.100.88" {
		t.Fatalf("X-Real-IP failed: got %q, want 198.51.100.88", got)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	type payload struct {
		AfterID string `json:"after_id"`
	}
	cur, err := EncodeCursor(payload{AfterID: "abc123"})
	if err != nil {
		t.Fatalf("EncodeCursor: %v", err)
	}
	var got payload
	if err := DecodeCursor(cur, &got); err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if got.AfterID != "abc123" {
		t.Fatalf("cursor mismatch: %+v", got)
	}
	if err := DecodeCursor("%%%invalid%%%", &got); err == nil {
		t.Fatalf("expected error on corrupt cursor")
	}
}

func TestParseByteSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"", 0},
		{"512", 512},
		{"512b", 512},
		{"512byte", 512},
		{"512 bytes", 512},
		{"2kb", 2048},
		{"1.5MB", 1572864},
		{"1GB", 1073741824},
		{"1GiB", 1073741824},
	}
	for _, tc := range cases {
		got, err := ParseByteSize(tc.in)
		if err != nil {
			t.Fatalf("ParseByteSize(%q) err=%v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseByteSize(%q)=%d, want %d", tc.in, got, tc.want)
		}
	}
	if _, err := ParseByteSize("abc"); err == nil {
		t.Fatalf("expected error for invalid byte size")
	}
}

func TestErrorEnvelopeAndRequestID(t *testing.T) {
	h := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, http.StatusBadRequest, "bad_input", "missing field", false, map[string]any{"field": "text"})
	}))

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400", rr.Code)
	}
	reqID := rr.Header().Get("X-Request-ID")
	if reqID == "" {
		t.Fatalf("missing X-Request-ID header")
	}
	var env ErrorEnvelope
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope: %v", err)
	}
	if env.Error.Code != "bad_input" || env.Error.RequestID != reqID || env.Error.Retryable {
		t.Fatalf("unexpected envelope: %+v", env)
	}
}
