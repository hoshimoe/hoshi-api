// Package ratelimit implements a lightweight, goroutine-safe per-key token
// bucket limiter with automatic idle eviction and HTTP middleware support.
package ratelimit

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
)

// Config controls a token bucket rate limiter.
type Config struct {
	Enabled           bool `yaml:"enabled"`
	RequestsPerMinute int  `yaml:"requests_per_minute"`
	Burst             int  `yaml:"burst"`
}

// Decision captures the outcome of a single limiter check.
type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
}

type bucket struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

// Limiter enforces per-key token bucket limits.
type Limiter struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	perMin  int
	buckets map[string]*bucket
	stopCh  chan struct{}
	once    sync.Once
}

// New constructs a Limiter. Returns nil when cfg is disabled or invalid.
func New(cfg Config) *Limiter {
	if !cfg.Enabled || cfg.RequestsPerMinute <= 0 {
		return nil
	}
	burst := cfg.Burst
	if burst <= 0 {
		burst = cfg.RequestsPerMinute
		if burst > 30 {
			burst = 30
		}
		if burst < 1 {
			burst = 1
		}
	}
	l := &Limiter{
		rate:    float64(cfg.RequestsPerMinute) / 60.0,
		burst:   float64(burst),
		perMin:  cfg.RequestsPerMinute,
		buckets: make(map[string]*bucket),
		stopCh:  make(chan struct{}),
	}
	go l.sweepLoop()
	return l
}

// Allow consumes one token for key at the current time.
func (l *Limiter) Allow(key string) Decision {
	return l.allowAt(key, time.Now())
}

func (l *Limiter) allowAt(key string, now time.Time) Decision {
	if l == nil {
		return Decision{Allowed: true}
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{
			tokens:     l.burst,
			lastRefill: now,
			lastSeen:   now,
		}
		l.buckets[key] = b
	} else {
		elapsed := now.Sub(b.lastRefill).Seconds()
		if elapsed > 0 {
			b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
			b.lastRefill = now
		}
		b.lastSeen = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return Decision{
			Allowed:   true,
			Limit:     l.perMin,
			Remaining: int(math.Floor(b.tokens)),
		}
	}

	needed := 1.0 - b.tokens
	waitSec := needed / l.rate
	retryAfter := time.Duration(math.Ceil(waitSec)) * time.Second
	if retryAfter < time.Second {
		retryAfter = time.Second
	}
	return Decision{
		Allowed:    false,
		Limit:      l.perMin,
		Remaining:  0,
		RetryAfter: retryAfter,
	}
}

func (l *Limiter) sweepLoop() {
	ticker := time.NewTicker(3 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-l.stopCh:
			return
		case now := <-ticker.C:
			cutoff := now.Add(-5 * time.Minute)
			l.mu.Lock()
			for k, b := range l.buckets {
				if b.lastSeen.Before(cutoff) {
					delete(l.buckets, k)
				}
			}
			l.mu.Unlock()
		}
	}
}

// Stop terminates the background eviction goroutine.
func (l *Limiter) Stop() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		close(l.stopCh)
	})
}

// Middleware wraps next with per-IP rate limiting using extractor.
func (l *Limiter) Middleware(extractor *httpkit.IPExtractor, next http.Handler) http.Handler {
	if l == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := r.RemoteAddr
		if extractor != nil {
			ip = extractor.Extract(r)
		}
		d := l.Allow(ip)
		w.Header().Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
		w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(d.Remaining))
		if !d.Allowed {
			sec := int(math.Ceil(d.RetryAfter.Seconds()))
			w.Header().Set("Retry-After", strconv.Itoa(sec))
			httpkit.WriteError(w, r, http.StatusTooManyRequests, "rate_limit_exceeded",
				"Too many requests; please retry shortly.", true, map[string]any{
					"retry_after_sec": sec,
				})
			return
		}
		next.ServeHTTP(w, r)
	})
}
