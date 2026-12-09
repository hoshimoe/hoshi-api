// Package outbound implements a pooled HTTP/SOCKS5 outbound proxy manager with
// SSRF protection, host allowlisting, circuit-breaker cooldowns, and fallback.
// It generalizes the local-proxy pattern from Hoshiki for high-concurrency APIs.
package outbound

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/proxy"
)

var (
	ErrBlockedTarget   = errors.New("target address is blocked by outbound SSRF policy")
	ErrRedirectBlocked = errors.New("outbound redirect is disabled by policy")
	ErrNoUpstream      = errors.New("no outbound transport available")
	ErrUpstreamLimited = errors.New("upstream rate-limited or blocked")
)

var (
	cgnatNet     = mustCIDR("100.64.0.0/10")
	benchmarkNet = mustCIDR("198.18.0.0/15")
	docNet1      = mustCIDR("192.0.2.0/24")
	docNet2      = mustCIDR("198.51.100.0/24")
	docNet3      = mustCIDR("203.0.113.0/24")
	docNet6      = mustCIDR("2001:db8::/32")
)

func mustCIDR(raw string) *net.IPNet {
	_, n, err := net.ParseCIDR(raw)
	if err != nil {
		panic(err)
	}
	return n
}

// ProxyEntry defines a single outbound proxy endpoint.
type ProxyEntry struct {
	Name   string `yaml:"name"`
	URL    string `yaml:"url"`
	Weight int    `yaml:"weight"`
}

// Config configures an outbound Pool.
type Config struct {
	Proxies         []ProxyEntry `yaml:"proxies"`
	Strategy        string       `yaml:"strategy"` // "round_robin" | "random" | "failover"
	FallbackDirect  bool         `yaml:"fallback_direct"`
	TimeoutSec      int          `yaml:"timeout_sec"`
	MaxAttempts     int          `yaml:"max_attempts"`
	CooldownSec     int          `yaml:"cooldown_sec"`
	AllowedHosts    []string     `yaml:"-"` // set by caller module
	DisableRedirect bool         `yaml:"-"`
	AllowLoopback   bool         `yaml:"-"` // strictly for unit tests
}

// PublicSummary is a sanitized telemetry summary containing zero proxy URLs or secrets.
type PublicSummary struct {
	Strategy          string `json:"strategy"`
	ConfiguredProxies int    `json:"configured_proxies"`
	HealthyProxies    int    `json:"healthy_proxies"`
	FallbackDirect    bool   `json:"fallback_direct"`
}

type slot struct {
	name      string
	isDirect  bool
	transport *http.Transport
	client    *http.Client

	mu        sync.Mutex
	failures  int
	coolUntil time.Time
}

func (s *slot) isHealthy(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.coolUntil.IsZero() || !now.Before(s.coolUntil)
}

func (s *slot) markOK() {
	s.mu.Lock()
	s.failures = 0
	s.coolUntil = time.Time{}
	s.mu.Unlock()
}

func (s *slot) markFail(baseCooldown time.Duration, immediate bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failures++
	if !immediate && s.failures < 2 {
		return
	}
	exp := s.failures - 1
	if exp > 4 {
		exp = 4
	}
	cd := baseCooldown << exp
	if cd > 5*time.Minute {
		cd = 5 * time.Minute
	}
	s.coolUntil = time.Now().Add(cd)
}

// Pool routes outbound HTTP requests across pooled proxies with health tracking.
type Pool struct {
	strategy       string
	proxies        []*slot
	direct         *slot
	fallbackDirect bool
	timeout        time.Duration
	maxAttempts    int
	baseCooldown   time.Duration
	allowedHosts   map[string]struct{}
	allowLoopback  bool
	rrCounter      atomic.Uint64
}

// NewPool validates cfg and builds persistent pooled HTTP transports.
func NewPool(cfg Config) (*Pool, error) {
	strategy := strings.ToLower(strings.TrimSpace(cfg.Strategy))
	if strategy == "" {
		strategy = "round_robin"
	}
	switch strategy {
	case "round_robin", "random", "failover":
	default:
		return nil, fmt.Errorf("unsupported outbound strategy %q (want round_robin, random, or failover)", strategy)
	}

	timeout := time.Duration(cfg.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	cooldown := time.Duration(cfg.CooldownSec) * time.Second
	if cooldown <= 0 {
		cooldown = 20 * time.Second
	}
	maxAttempts := cfg.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = 3
	}

	allowed := make(map[string]struct{}, len(cfg.AllowedHosts))
	for _, h := range cfg.AllowedHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h != "" {
			allowed[h] = struct{}{}
		}
	}

	p := &Pool{
		strategy:       strategy,
		fallbackDirect: cfg.FallbackDirect,
		timeout:        timeout,
		maxAttempts:    maxAttempts,
		baseCooldown:   cooldown,
		allowedHosts:   allowed,
		allowLoopback:  cfg.AllowLoopback,
	}

	for i, entry := range cfg.Proxies {
		rawURL := strings.TrimSpace(entry.URL)
		if rawURL == "" {
			continue
		}
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			name = fmt.Sprintf("proxy-%d", i+1)
		}
		tr, err := buildProxyTransport(rawURL)
		if err != nil {
			p.Close()
			return nil, fmt.Errorf("proxy %q: %w", name, err)
		}
		weight := entry.Weight
		if weight <= 0 {
			weight = 1
		}
		if weight > 10 {
			weight = 10
		}
		s := &slot{
			name:      name,
			transport: tr,
			client:    p.wrapClient(tr, cfg.DisableRedirect),
		}
		// Duplicate references proportionally only for round_robin/random weight selection;
		// health state is shared on the underlying slot pointer.
		for w := 0; w < weight; w++ {
			p.proxies = append(p.proxies, s)
		}
	}

	if len(p.proxies) == 0 || cfg.FallbackDirect {
		directTr := buildDirectTransport(cfg.AllowLoopback)
		p.direct = &slot{
			name:      "direct",
			isDirect:  true,
			transport: directTr,
			client:    p.wrapClient(directTr, cfg.DisableRedirect),
		}
	}

	return p, nil
}

func (p *Pool) wrapClient(tr *http.Transport, disableRedirect bool) *http.Client {
	return &http.Client{
		Transport: tr,
		Timeout:   p.timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if disableRedirect {
				return ErrRedirectBlocked
			}
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if err := p.ValidateTarget(req.URL); err != nil {
				return err
			}
			return nil
		},
	}
}

// ValidateTarget enforces scheme, host allowlist, and SSRF rules on u.
func (p *Pool) ValidateTarget(u *url.URL) error {
	if u == nil {
		return ErrBlockedTarget
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ErrBlockedTarget
	}
	if u.User != nil {
		return ErrBlockedTarget
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return ErrBlockedTarget
	}
	if len(p.allowedHosts) > 0 {
		if _, ok := p.allowedHosts[host]; !ok {
			return ErrBlockedTarget
		}
		return nil
	}
	if !p.allowLoopback {
		if isBlockedHost(host) {
			return ErrBlockedTarget
		}
		if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
			return ErrBlockedTarget
		}
	}
	return nil
}

// Outcome classifies an HTTP response for circuit-breaker and retry decisions.
type Outcome int

const (
	OutcomeSuccess   Outcome = iota
	OutcomeThrottled         // 429 / 403 / CAPTCHA -> immediate cooldown & rotate
	OutcomeTransient         // 5xx -> retryable upstream failure
	OutcomeTerminal          // 4xx client error -> do not retry
)

// AttemptResult holds the final HTTP response and sanitized metadata.
type AttemptResult struct {
	Response     *http.Response
	ViaProxy     bool
	UsedFallback bool
	Attempts     int
}

// Do runs buildReq across available healthy proxies and optional direct fallback.
// The caller is responsible for closing result.Response.Body on success.
func (p *Pool) Do(ctx context.Context, buildReq func(ctx context.Context) (*http.Request, error), classify func(*http.Response) Outcome) (AttemptResult, error) {
	candidates := p.planCandidates()
	if len(candidates) == 0 {
		return AttemptResult{}, ErrNoUpstream
	}

	limit := p.maxAttempts
	if limit > len(candidates) {
		limit = len(candidates)
	}

	var lastErr error
	var lastResp *http.Response
	for idx := 0; idx < limit; idx++ {
		cand := candidates[idx]
		req, err := buildReq(ctx)
		if err != nil {
			return AttemptResult{}, err
		}
		if err := p.ValidateTarget(req.URL); err != nil {
			return AttemptResult{}, err
		}

		resp, err := cand.client.Do(req)
		if err != nil {
			if errors.Is(err, ErrBlockedTarget) || errors.Is(err, ErrRedirectBlocked) {
				if errors.Is(err, ErrRedirectBlocked) {
					// Redirects on locked APIs (e.g. Google sorry page) signal IP throttling.
					cand.markFail(p.baseCooldown, true)
					lastErr = ErrUpstreamLimited
					continue
				}
				return AttemptResult{}, err
			}
			cand.markFail(p.baseCooldown, false)
			lastErr = err
			if ctx.Err() != nil {
				return AttemptResult{}, ctx.Err()
			}
			continue
		}

		outcome := OutcomeSuccess
		if classify != nil {
			outcome = classify(resp)
		} else if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
			outcome = OutcomeThrottled
		} else if resp.StatusCode >= http.StatusInternalServerError {
			outcome = OutcomeTransient
		}

		switch outcome {
		case OutcomeSuccess, OutcomeTerminal:
			cand.markOK()
			return AttemptResult{
				Response:     resp,
				ViaProxy:     !cand.isDirect,
				UsedFallback: cand.isDirect && len(p.proxies) > 0,
				Attempts:     idx + 1,
			}, nil
		case OutcomeThrottled:
			cand.markFail(p.baseCooldown, true)
			if lastResp != nil {
				_ = lastResp.Body.Close()
			}
			lastResp = resp
			lastErr = ErrUpstreamLimited
		case OutcomeTransient:
			cand.markFail(p.baseCooldown, false)
			if lastResp != nil {
				_ = lastResp.Body.Close()
			}
			lastResp = resp
			lastErr = fmt.Errorf("upstream status %d", resp.StatusCode)
		}
	}

	if lastResp != nil {
		_ = lastResp.Body.Close()
	}
	if lastErr == nil {
		lastErr = ErrNoUpstream
	}
	return AttemptResult{Attempts: limit}, lastErr
}

func (p *Pool) planCandidates() []*slot {
	now := time.Now()
	unique := p.uniqueProxies()
	var healthy, cooling []*slot

	if len(unique) > 0 {
		ordered := p.orderProxies(unique)
		for _, s := range ordered {
			if s.isHealthy(now) {
				healthy = append(healthy, s)
			} else {
				cooling = append(cooling, s)
			}
		}
	}

	out := make([]*slot, 0, len(healthy)+len(cooling)+1)
	out = append(out, healthy...)

	if len(p.proxies) == 0 && p.direct != nil {
		out = append(out, p.direct)
		return out
	}
	if p.fallbackDirect && p.direct != nil {
		out = append(out, p.direct)
	}
	// Fail-open fallback: if every proxy is cooling and direct is disabled,
	// still try cooling proxies rather than hard-failing forever.
	if len(out) == 0 {
		out = append(out, cooling...)
	}
	return out
}

func (p *Pool) uniqueProxies() []*slot {
	seen := make(map[*slot]struct{}, len(p.proxies))
	out := make([]*slot, 0, len(p.proxies))
	for _, s := range p.proxies {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	return out
}

func (p *Pool) orderProxies(unique []*slot) []*slot {
	n := len(unique)
	if n <= 1 {
		return unique
	}
	switch p.strategy {
	case "failover":
		return unique
	case "random":
		cp := slices.Clone(unique)
		rand.Shuffle(len(cp), func(i, j int) { cp[i], cp[j] = cp[j], cp[i] })
		return cp
	default: // round_robin over weighted slice, deduplicated into candidate order
		start := int(p.rrCounter.Add(1)-1) % len(p.proxies)
		ordered := make([]*slot, 0, n)
		seen := make(map[*slot]struct{}, n)
		for i := 0; i < len(p.proxies); i++ {
			cand := p.proxies[(start+i)%len(p.proxies)]
			if _, ok := seen[cand]; !ok {
				seen[cand] = struct{}{}
				ordered = append(ordered, cand)
				if len(ordered) == n {
					break
				}
			}
		}
		return ordered
	}
}

// PublicSummary returns a safe, non-sensitive view of pool health.
func (p *Pool) PublicSummary() PublicSummary {
	now := time.Now()
	unique := p.uniqueProxies()
	healthy := 0
	for _, s := range unique {
		if s.isHealthy(now) {
			healthy++
		}
	}
	return PublicSummary{
		Strategy:          p.strategy,
		ConfiguredProxies: len(unique),
		HealthyProxies:    healthy,
		FallbackDirect:    p.fallbackDirect,
	}
}

// Close releases idle connections across all pooled transports.
func (p *Pool) Close() {
	for _, s := range p.uniqueProxies() {
		s.transport.CloseIdleConnections()
	}
	if p.direct != nil {
		p.direct.transport.CloseIdleConnections()
	}
}

func buildDirectTransport(allowLoopback bool) *http.Transport {
	baseDialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	return &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return SafeDialContext(ctx, baseDialer, network, addr, allowLoopback)
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

func buildProxyTransport(proxyRaw string) (*http.Transport, error) {
	pu, err := url.Parse(proxyRaw)
	if err != nil || pu.Host == "" {
		return nil, errors.New("invalid proxy URL")
	}
	baseDialer := &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}
	tr := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 12 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}

	switch strings.ToLower(pu.Scheme) {
	case "http", "https":
		tr.Proxy = http.ProxyURL(pu)
		tr.DialContext = baseDialer.DialContext
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if pu.User != nil {
			pass, _ := pu.User.Password()
			auth = &proxy.Auth{User: pu.User.Username(), Password: pass}
		}
		socksDialer, err := proxy.SOCKS5("tcp", pu.Host, auth, baseDialer)
		if err != nil {
			return nil, fmt.Errorf("create socks5 dialer: %w", err)
		}
		if ctxDialer, ok := socksDialer.(proxy.ContextDialer); ok {
			tr.DialContext = ctxDialer.DialContext
		} else {
			tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				return socksDialer.Dial(network, addr)
			}
		}
	default:
		return nil, fmt.Errorf("unsupported proxy scheme %q (want http, https, socks5, or socks5h)", pu.Scheme)
	}
	return tr, nil
}

// SafeDialContext resolves host and rejects non-public IPs before dialing.
func SafeDialContext(ctx context.Context, dialer *net.Dialer, network, addr string, allowLoopback bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	normHost := strings.ToLower(strings.TrimSuffix(host, "."))
	if !allowLoopback && isBlockedHost(normHost) {
		return nil, ErrBlockedTarget
	}
	if ip := net.ParseIP(host); ip != nil {
		if !allowLoopback && isBlockedIP(ip) {
			return nil, ErrBlockedTarget
		}
		return dialer.DialContext(ctx, network, addr)
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errors.New("dns returned no addresses")
	}
	for _, a := range addrs {
		if !allowLoopback && isBlockedIP(a.IP) {
			return nil, ErrBlockedTarget
		}
	}
	var lastErr error
	for _, a := range addrs {
		conn, dErr := dialer.DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
		if dErr == nil {
			return conn, nil
		}
		lastErr = dErr
	}
	return nil, lastErr
}

func isBlockedHost(host string) bool {
	if host == "" || host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa") ||
		strings.HasSuffix(host, ".lan") {
		return true
	}
	if net.ParseIP(host) == nil && !strings.Contains(host, ".") {
		return true
	}
	return false
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, blocked := range []*net.IPNet{cgnatNet, benchmarkNet, docNet1, docNet2, docNet3, docNet6} {
		if blocked.Contains(ip) {
			return true
		}
	}
	return false
}
