// Package httpkit provides shared HTTP response envelopes, request IDs,
// cursor encoding, trusted proxy IP extraction, and baseline middlewares.
package httpkit

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
)

type requestIDKey struct{}

// ErrorBody matches the machine-readable error envelope from hoshi-standards.
type ErrorBody struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	RequestID string         `json:"request_id"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details,omitempty"`
}

// ErrorEnvelope wraps ErrorBody under top-level "error".
type ErrorEnvelope struct {
	Error ErrorBody `json:"error"`
}

// RequestID returns the request ID stored in ctx, or empty string if absent.
func RequestID(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey{}).(string); ok {
		return v
	}
	return ""
}

// WithRequestID returns a derived context carrying id.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func generateRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "req_fallback"
	}
	return "req_" + hex.EncodeToString(b[:])
}

var validReqIDRe = regexp.MustCompile(`^[A-Za-z0-9._-]{4,64}$`)

// RequestIDMiddleware attaches a unique X-Request-ID to every request/response.
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if !validReqIDRe.MatchString(id) {
			id = generateRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(WithRequestID(r.Context(), id)))
	})
}

// SecurityHeaders adds baseline response hardening headers.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		next.ServeHTTP(w, r)
	})
}

// CORSMiddleware sets permissive or allowlisted CORS headers for API routes.
func CORSMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowAll := len(allowedOrigins) == 0
	set := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		o = strings.TrimSpace(o)
		if o == "*" {
			allowAll = true
		} else if o != "" {
			set[o] = struct{}{}
		}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if allowAll {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else if origin != "" {
				if _, ok := set[origin]; ok {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Add("Vary", "Origin")
				}
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-Request-ID")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-ID, Retry-After, X-RateLimit-Limit, X-RateLimit-Remaining")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// WriteJSON encodes payload as UTF-8 JSON with the given HTTP status.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(payload)
}

// WriteError emits a unified machine-readable error envelope.
func WriteError(w http.ResponseWriter, r *http.Request, status int, code, message string, retryable bool, details map[string]any) {
	reqID := ""
	if r != nil {
		reqID = RequestID(r.Context())
	}
	WriteJSON(w, status, ErrorEnvelope{
		Error: ErrorBody{
			Code:      code,
			Message:   message,
			RequestID: reqID,
			Retryable: retryable,
			Details:   details,
		},
	})
}

// IPExtractor resolves the real client IP while preventing spoofed X-Forwarded-For
// headers from untrusted peers.
type IPExtractor struct {
	trusted []netip.Prefix
}

// NewIPExtractor parses CIDR strings (or single IP literals) into an extractor.
// An empty list means only RemoteAddr is trusted (safest default).
func NewIPExtractor(cidrs []string) (*IPExtractor, error) {
	prefixes := make([]netip.Prefix, 0, len(cidrs))
	for _, raw := range cidrs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted_proxies CIDR %q: %w", raw, err)
			}
			prefixes = append(prefixes, p.Masked())
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted_proxies IP %q: %w", raw, err)
		}
		addr = addr.Unmap()
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return &IPExtractor{trusted: prefixes}, nil
}

func (e *IPExtractor) isTrusted(addr netip.Addr) bool {
	if e == nil || len(e.trusted) == 0 || !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range e.trusted {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// Extract returns the canonical client IP for r.
// Forwarded headers are honored only when the immediate TCP peer is trusted,
// walking X-Forwarded-For from right to left to find the first untrusted hop.
func (e *IPExtractor) Extract(r *http.Request) string {
	remoteHost := r.RemoteAddr
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		remoteHost = host
	}
	remoteAddr, err := netip.ParseAddr(strings.TrimSpace(remoteHost))
	if err != nil {
		return remoteHost
	}
	remoteAddr = remoteAddr.Unmap()
	if !e.isTrusted(remoteAddr) {
		return remoteAddr.String()
	}

	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		for i := len(parts) - 1; i >= 0; i-- {
			cand, parseErr := netip.ParseAddr(strings.TrimSpace(parts[i]))
			if parseErr != nil {
				break
			}
			cand = cand.Unmap()
			if !e.isTrusted(cand) {
				return cand.String()
			}
		}
	}

	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if cand, parseErr := netip.ParseAddr(xri); parseErr == nil {
			return cand.Unmap().String()
		}
	}

	return remoteAddr.String()
}

// EncodeCursor serializes an opaque pagination payload into URL-safe base64.
func EncodeCursor(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeCursor deserializes an opaque pagination cursor created by EncodeCursor.
func DecodeCursor(cursor string, dst any) error {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(cursor))
	if err != nil {
		return errors.New("invalid cursor encoding")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("invalid cursor payload")
	}
	return nil
}

var byteSizeRe = regexp.MustCompile(`(?i)^\s*([0-9]+(?:\.[0-9]+)?)\s*(bytes?|[kmgt]?i?b)?\s*$`)

// ParseByteSize parses human byte limits such as "512b", "512byte", "512kb", "2mb", "1gb", "1048576".
// Empty input returns 0, nil.
func ParseByteSize(input string) (int64, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return 0, nil
	}
	m := byteSizeRe.FindStringSubmatch(s)
	if len(m) != 3 {
		return 0, fmt.Errorf("expected <number>[b|byte|kb|mb|gb|tb], got %q", input)
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("invalid numeric value %q", m[1])
	}
	unit := strings.ToLower(m[2])
	var mult float64
	switch unit {
	case "", "b", "byte", "bytes":
		mult = 1
	case "kb", "kib":
		mult = 1024
	case "mb", "mib":
		mult = 1024 * 1024
	case "gb", "gib":
		mult = 1024 * 1024 * 1024
	case "tb", "tib":
		mult = 1024 * 1024 * 1024 * 1024
	default:
		return 0, fmt.Errorf("unknown size unit %q", unit)
	}
	return int64(val * mult), nil
}

// SplitCSV trims and splits comma-separated query arguments.
func SplitCSV(input string) []string {
	if strings.TrimSpace(input) == "" {
		return nil
	}
	parts := strings.Split(input, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// ParseBoundedInt parses a query integer bounded to [minVal, maxVal].
func ParseBoundedInt(raw string, def, minVal, maxVal int) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("expected integer, got %q", raw)
	}
	if n < minVal || n > maxVal {
		return 0, fmt.Errorf("must be between %d and %d", minVal, maxVal)
	}
	return n, nil
}
