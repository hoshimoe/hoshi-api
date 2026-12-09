// Package translate implements a free, zero-barrier Google Translate reverse
// proxy API backed by an outbound HTTP/SOCKS5 proxy pool, semantic 429/403
// circuit breaking, direct fallback, LRU result caching, and anti-abuse guards.
package translate

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/outbound"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

const (
	ModuleID           = "translate"
	defaultEndpointURL = "https://translate.googleapis.com/translate_a/single"
	maxResponseBytes   = 256 << 10 // 256 KiB
)

// Config defines YAML configuration for modules.translate.
type Config struct {
	Enabled       bool             `yaml:"enabled"`
	EndpointURL   string           `yaml:"endpoint_url"` // optional override (e.g. for tests); host is strictly locked
	Outbound      outbound.Config  `yaml:"outbound"`
	RateLimit     ratelimit.Config `yaml:"rate_limit"`
	MaxChars      int              `yaml:"max_chars"`
	MaxBatch      int              `yaml:"max_batch"`
	MaxBodyBytes  int64            `yaml:"max_body_bytes"`
	MaxInflight   int              `yaml:"max_inflight"`
	CacheSize     int              `yaml:"cache_size"`
	CacheTTLSec   int              `yaml:"cache_ttl_sec"`
	UserAgent     string           `yaml:"user_agent"`
	AllowLoopback bool             `yaml:"-"` // strictly for unit tests
}

// Language describes a supported ISO language code.
type Language struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	NativeName string `json:"native_name"`
}

var supportedLanguages = []Language{
	{Code: "auto", Name: "Auto Detect", NativeName: "自動偵測"},
	{Code: "zh-TW", Name: "Chinese (Traditional)", NativeName: "繁體中文"},
	{Code: "zh-CN", Name: "Chinese (Simplified)", NativeName: "简体中文"},
	{Code: "en", Name: "English", NativeName: "English"},
	{Code: "ja", Name: "Japanese", NativeName: "日本語"},
	{Code: "ko", Name: "Korean", NativeName: "한국어"},
	{Code: "fr", Name: "French", NativeName: "Français"},
	{Code: "de", Name: "German", NativeName: "Deutsch"},
	{Code: "es", Name: "Spanish", NativeName: "Español"},
	{Code: "pt", Name: "Portuguese", NativeName: "Português"},
	{Code: "ru", Name: "Russian", NativeName: "Русский"},
	{Code: "it", Name: "Italian", NativeName: "Italiano"},
	{Code: "nl", Name: "Dutch", NativeName: "Nederlands"},
	{Code: "pl", Name: "Polish", NativeName: "Polski"},
	{Code: "tr", Name: "Turkish", NativeName: "Türkçe"},
	{Code: "vi", Name: "Vietnamese", NativeName: "Tiếng Việt"},
	{Code: "th", Name: "Thai", NativeName: "ไทย"},
	{Code: "id", Name: "Indonesian", NativeName: "Bahasa Indonesia"},
	{Code: "ar", Name: "Arabic", NativeName: "العربية"},
	{Code: "hi", Name: "Hindi", NativeName: "हिन्दी"},
	{Code: "uk", Name: "Ukrainian", NativeName: "Українська"},
}

// Module implements module.Module for Google Translate proxying.
type Module struct {
	deps module.RuntimeDeps

	mu          sync.RWMutex
	cfg         Config
	endpointURL string
	pool        *outbound.Pool
	limiter     *ratelimit.Limiter
	cache       *lruCache
	sem         chan struct{}
}

// New constructs an uninitialized translate Module.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return ModuleID }

func (m *Module) Describe() module.Descriptor {
	langOpts := []module.ParamOption{
		{Value: "auto", Label: module.LocalizedText{"zh-TW": "自動偵測", "zh-CN": "自动检测", "en": "Auto Detect", "ja": "自動検出"}},
		{Value: "zh-TW", Label: module.LocalizedText{"zh-TW": "繁體中文", "zh-CN": "繁体中文", "en": "Traditional Chinese", "ja": "繁体字中国語"}},
		{Value: "zh-CN", Label: module.LocalizedText{"zh-TW": "簡體中文", "zh-CN": "简体中文", "en": "Simplified Chinese", "ja": "簡体字中国語"}},
		{Value: "en", Label: module.LocalizedText{"zh-TW": "English", "zh-CN": "English", "en": "English", "ja": "英語"}},
		{Value: "ja", Label: module.LocalizedText{"zh-TW": "日本語", "zh-CN": "日本語", "en": "Japanese", "ja": "日本語"}},
		{Value: "ko", Label: module.LocalizedText{"zh-TW": "韓文", "zh-CN": "韩语", "en": "Korean", "ja": "韓国語"}},
		{Value: "fr", Label: module.LocalizedText{"zh-TW": "法文", "zh-CN": "法语", "en": "French", "ja": "フランス語"}},
		{Value: "de", Label: module.LocalizedText{"zh-TW": "德文", "zh-CN": "德语", "en": "German", "ja": "ドイツ語"}},
		{Value: "es", Label: module.LocalizedText{"zh-TW": "西班牙文", "zh-CN": "西班牙语", "en": "Spanish", "ja": "スペイン語"}},
	}
	targetOpts := langOpts[1:] // target cannot be "auto"

	return module.Descriptor{
		ID:          ModuleID,
		Version:     "1.0.0",
		Category:    "utility",
		MountPrefix: "/translate",
		Title: module.LocalizedText{
			"zh-TW": "Google 翻譯反代",
			"zh-CN": "Google 翻译反代",
			"en":    "Google Translate Proxy",
			"ja":    "Google 翻訳プロキシ",
		},
		Summary: module.LocalizedText{
			"zh-TW": "免費零門檻文字翻譯中繼，支援多本機出口代理池輪換、風控熔斷回退與熱門語句結果快取。",
			"zh-CN": "免费零门槛文本翻译中继，支持多本机出口代理池轮换、风控熔断回退与热门语句结果缓存。",
			"en":    "Zero-barrier translation relay featuring local proxy pool rotation, throttle circuit-breaking, and LRU caching.",
			"ja":    "ローカルプロキシプール切替・制限回避フォールバック・LRU キャッシュを備えた無料翻訳プロキシ API。",
		},
		Endpoints: []module.EndpointSpec{
			{
				ID:      "translate_post",
				Method:  http.MethodPost,
				Path:    "/translate",
				Preview: "translate",
				Title: module.LocalizedText{
					"zh-TW": "文字翻譯（POST）", "zh-CN": "文本翻译（POST）", "en": "Translate Text (POST)", "ja": "テキスト翻訳（POST）",
				},
				Description: module.LocalizedText{
					"zh-TW": "支援單段 text 或批次 texts JSON 翻譯、自動語言偵測與快取命中標記。",
					"zh-CN": "支持单段 text 或批量 texts JSON 翻译、自动语言检测与缓存命中标记。",
					"en":    "Translate single text or a batch of strings with automatic source language detection.",
					"ja":    "単一テキストまたは複数テキストの翻訳と自動言語検出を行います。",
				},
				Params: []module.ParamSpec{
					{
						Name:    "source",
						In:      "body",
						Type:    "select",
						Default: "auto",
						Label:   module.LocalizedText{"zh-TW": "來源語言", "zh-CN": "源语言", "en": "Source Language", "ja": "翻訳元"},
						Options: langOpts,
					},
					{
						Name:     "target",
						In:       "body",
						Type:     "select",
						Required: true,
						Default:  "zh-TW",
						Label:    module.LocalizedText{"zh-TW": "目標語言", "zh-CN": "目标语言", "en": "Target Language", "ja": "翻訳先"},
						Options:  targetOpts,
					},
					{
						Name:        "text",
						In:          "body",
						Type:        "textarea",
						Required:    true,
						Default:     "Stars shine brightest when observed in quiet darkness.",
						Placeholder: "Enter text to translate...",
						Label:       module.LocalizedText{"zh-TW": "待翻譯文字", "zh-CN": "待翻译文本", "en": "Text", "ja": "翻訳するテキスト"},
					},
				},
			},
			{
				ID:      "translate_get",
				Method:  http.MethodGet,
				Path:    "/translate",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "快速查詢翻譯（GET）", "zh-CN": "快速查询翻译（GET）", "en": "Quick Translate (GET)", "ja": "クイック翻訳（GET）",
				},
				Description: module.LocalizedText{
					"zh-TW": "以 Query 參數快速翻譯短句，適合腳本或命令列直呼。",
					"zh-CN": "以 Query 参数快速翻译短句，适合脚本或命令行直呼。",
					"en":    "Lightweight GET translation endpoint for short phrases and CLI scripts.",
					"ja":    "クエリパラメータで短文を素早く翻訳する軽量エンドポイントです。",
				},
				Params: []module.ParamSpec{
					{Name: "q", In: "query", Type: "string", Required: true, Default: "Hello, starry sky!", Label: module.LocalizedText{"zh-TW": "文字", "zh-CN": "文本", "en": "Query Text", "ja": "テキスト"}},
					{Name: "source", In: "query", Type: "select", Default: "auto", Label: module.LocalizedText{"zh-TW": "來源語言", "zh-CN": "源语言", "en": "Source", "ja": "翻訳元"}, Options: langOpts},
					{Name: "target", In: "query", Type: "select", Default: "zh-TW", Label: module.LocalizedText{"zh-TW": "目標語言", "zh-CN": "目标语言", "en": "Target", "ja": "翻訳先"}, Options: targetOpts},
				},
			},
			{
				ID:      "translate_languages",
				Method:  http.MethodGet,
				Path:    "/translate/languages",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "支援語種清單", "zh-CN": "支持语种清单", "en": "Supported Languages", "ja": "対応言語一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "回傳常用語言代碼與原生名稱。", "zh-CN": "返回常用语言代码与原生名称。",
					"en": "Return curated language codes and native labels.", "ja": "主要言語コードとネイティブ表記を返します。",
				},
			},
		},
	}
}

func (m *Module) Init(_ context.Context, deps module.RuntimeDeps, rawCfg module.RawConfig) error {
	m.deps = deps
	var cfg Config
	if err := rawCfg.DecodeStrictly(&cfg); err != nil {
		return err
	}
	return m.InitWithConfig(deps, cfg)
}

// InitWithConfig configures the translate module directly (also used in tests).
func (m *Module) InitWithConfig(deps module.RuntimeDeps, cfg Config) error {
	m.deps = deps
	endpoint := strings.TrimSpace(cfg.EndpointURL)
	if endpoint == "" {
		endpoint = defaultEndpointURL
	}
	eu, err := url.Parse(endpoint)
	if err != nil || (eu.Scheme != "http" && eu.Scheme != "https") || eu.Hostname() == "" {
		return fmt.Errorf("translate.endpoint_url: invalid URL %q", endpoint)
	}

	if cfg.MaxChars <= 0 {
		cfg.MaxChars = 5000
	}
	if cfg.MaxBatch <= 0 {
		cfg.MaxBatch = 20
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 32 << 10
	}
	if cfg.MaxInflight <= 0 {
		cfg.MaxInflight = 32
	}
	if cfg.CacheSize <= 0 {
		cfg.CacheSize = 2048
	}
	if cfg.CacheTTLSec <= 0 {
		cfg.CacheTTLSec = 900
	}
	if strings.TrimSpace(cfg.UserAgent) == "" {
		cfg.UserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	}

	// Lock outbound pool strictly to the configured Google Translate host and block redirects.
	outCfg := cfg.Outbound
	outCfg.AllowedHosts = []string{strings.ToLower(eu.Hostname())}
	outCfg.DisableRedirect = true
	outCfg.AllowLoopback = cfg.AllowLoopback

	pool, err := outbound.NewPool(outCfg)
	if err != nil {
		return fmt.Errorf("translate.outbound: %w", err)
	}

	// Default anti-abuse guard if operator omitted rate_limit section.
	rlCfg := cfg.RateLimit
	if !rlCfg.Enabled && rlCfg.RequestsPerMinute == 0 {
		rlCfg = ratelimit.Config{Enabled: true, RequestsPerMinute: 60, Burst: 15}
	}
	lim := ratelimit.New(rlCfg)

	m.mu.Lock()
	oldPool := m.pool
	oldLim := m.limiter
	m.cfg = cfg
	m.endpointURL = endpoint
	m.pool = pool
	m.limiter = lim
	m.cache = newLRUCache(cfg.CacheSize, time.Duration(cfg.CacheTTLSec)*time.Second)
	m.sem = make(chan struct{}, cfg.MaxInflight)
	m.mu.Unlock()

	if oldPool != nil {
		oldPool.Close()
	}
	if oldLim != nil {
		oldLim.Stop()
	}
	return nil
}

func (m *Module) RegisterRoutes(r *module.Router) {
	m.mu.RLock()
	lim := m.limiter
	m.mu.RUnlock()

	sub := r.WithLimiter(lim)
	sub.HandleFunc(http.MethodPost, "/translate", m.handlePost)
	sub.HandleFunc(http.MethodGet, "/translate", m.handleGet)
	r.HandleFunc(http.MethodGet, "/translate/languages", m.handleLanguages)
}

func (m *Module) Health(_ context.Context) module.HealthReport {
	m.mu.RLock()
	pool := m.pool
	cache := m.cache
	cfg := m.cfg
	m.mu.RUnlock()

	if pool == nil {
		return module.HealthReport{Status: "down", Summary: "translate outbound pool not initialized"}
	}
	sum := pool.PublicSummary()
	status := "ok"
	if sum.ConfiguredProxies > 0 && sum.HealthyProxies == 0 && !sum.FallbackDirect {
		status = "degraded"
	}
	cacheEntries := 0
	if cache != nil {
		cacheEntries = cache.Len()
	}
	// Never expose proxy URLs, credentials, or internal addresses.
	return module.HealthReport{
		Status:  status,
		Summary: "zero-barrier Google Translate relay",
		Details: map[string]any{
			"outbound":      sum,
			"cache_entries": cacheEntries,
			"max_chars":     cfg.MaxChars,
			"max_inflight":  cfg.MaxInflight,
		},
	}
}

func (m *Module) Close(_ context.Context) error {
	m.mu.Lock()
	pool := m.pool
	lim := m.limiter
	m.pool = nil
	m.limiter = nil
	m.mu.Unlock()
	if lim != nil {
		lim.Stop()
	}
	if pool != nil {
		pool.Close()
	}
	return nil
}

type postRequest struct {
	Text   string   `json:"text"`
	Texts  []string `json:"texts"`
	Source string   `json:"source"`
	Target string   `json:"target"`
}

type translateResult struct {
	TranslatedText string   `json:"translated_text"`
	DetectedSource string   `json:"detected_source"`
	Target         string   `json:"target"`
	Alternatives   []string `json:"alternatives,omitempty"`
	Cached         bool     `json:"cached"`
}

func (m *Module) handleLanguages(w http.ResponseWriter, _ *http.Request) {
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"languages": supportedLanguages,
		"total":     len(supportedLanguages),
	})
}

func (m *Module) handleGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	text := q.Get("q")
	if text == "" {
		text = q.Get("text")
	}
	source := normalizeLang(q.Get("source"), "auto")
	target := normalizeLang(q.Get("target"), "")
	if target == "" {
		target = normalizeLang(q.Get("to"), "")
	}
	m.executeSingle(w, r, text, source, target)
}

func (m *Module) handlePost(w http.ResponseWriter, r *http.Request) {
	m.mu.RLock()
	maxBody := m.cfg.MaxBodyBytes
	maxBatch := m.cfg.MaxBatch
	maxChars := m.cfg.MaxChars
	m.mu.RUnlock()

	var req postRequest
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_body", "failed to read request body", false, nil)
		return
	}
	if int64(len(body)) > maxBody {
		httpkit.WriteError(w, r, http.StatusRequestEntityTooLarge, "payload_too_large",
			fmt.Sprintf("request body exceeds %d bytes", maxBody), false, nil)
		return
	}
	if err := json.Unmarshal(body, &req); err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_json", "malformed JSON request body", false, nil)
		return
	}

	source := normalizeLang(req.Source, "auto")
	target := normalizeLang(req.Target, "")

	if len(req.Texts) > 0 {
		if len(req.Texts) > maxBatch {
			httpkit.WriteError(w, r, http.StatusBadRequest, "batch_too_large",
				fmt.Sprintf("batch size exceeds maximum of %d items", maxBatch), false,
				map[string]any{"field_errors": map[string]string{"texts": fmt.Sprintf("max %d items", maxBatch)}})
			return
		}
		if err := validateLangPair(source, target); err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_language", err.Error(), false, nil)
			return
		}
		totalRunes := 0
		for _, t := range req.Texts {
			totalRunes += utf8.RuneCountInString(t)
		}
		if totalRunes == 0 {
			httpkit.WriteError(w, r, http.StatusBadRequest, "empty_text", "texts must contain non-empty text", false, nil)
			return
		}
		if totalRunes > maxChars {
			httpkit.WriteError(w, r, http.StatusBadRequest, "text_too_long",
				fmt.Sprintf("total text length exceeds maximum of %d characters", maxChars), false, nil)
			return
		}

		results := make([]translateResult, 0, len(req.Texts))
		for _, segment := range req.Texts {
			if strings.TrimSpace(segment) == "" {
				results = append(results, translateResult{TranslatedText: "", DetectedSource: source, Target: target})
				continue
			}
			res, err := m.translateOne(r.Context(), segment, source, target)
			if err != nil {
				m.writeTranslateError(w, r, err)
				return
			}
			results = append(results, res)
		}
		m.recordCall(target, fmt.Sprintf("batch(%d) -> %s", len(results), target))
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{
			"items": results,
			"count": len(results),
		})
		return
	}

	m.executeSingle(w, r, req.Text, source, target)
}

func (m *Module) executeSingle(w http.ResponseWriter, r *http.Request, text, source, target string) {
	m.mu.RLock()
	maxChars := m.cfg.MaxChars
	m.mu.RUnlock()

	if strings.TrimSpace(text) == "" {
		httpkit.WriteError(w, r, http.StatusBadRequest, "empty_text", "text is required", false,
			map[string]any{"field_errors": map[string]string{"text": "required"}})
		return
	}
	if utf8.RuneCountInString(text) > maxChars {
		httpkit.WriteError(w, r, http.StatusBadRequest, "text_too_long",
			fmt.Sprintf("text exceeds maximum of %d characters", maxChars), false,
			map[string]any{"field_errors": map[string]string{"text": fmt.Sprintf("max %d characters", maxChars)}})
		return
	}
	if err := validateLangPair(source, target); err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_language", err.Error(), false, nil)
		return
	}

	res, err := m.translateOne(r.Context(), text, source, target)
	if err != nil {
		m.writeTranslateError(w, r, err)
		return
	}
	m.recordCall(target, fmt.Sprintf("%s -> %s", res.DetectedSource, target))
	httpkit.WriteJSON(w, http.StatusOK, res)
}

func (m *Module) writeTranslateError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errServerBusy):
		w.Header().Set("Retry-After", "2")
		httpkit.WriteError(w, r, http.StatusTooManyRequests, "upstream_concurrency_limit",
			"translation relay is temporarily at capacity; retry shortly", true, map[string]any{"retry_after_sec": 2})
	case errors.Is(err, outbound.ErrUpstreamLimited):
		w.Header().Set("Retry-After", "10")
		httpkit.WriteError(w, r, http.StatusTooManyRequests, "upstream_rate_limited",
			"upstream translation service temporarily rate-limited this route; retry shortly", true, map[string]any{"retry_after_sec": 10})
	case errors.Is(err, outbound.ErrBlockedTarget):
		httpkit.WriteError(w, r, http.StatusBadGateway, "upstream_policy_blocked",
			"translation upstream blocked by outbound security policy", false, nil)
	default:
		// Never leak raw proxy URLs or internal network details in client errors.
		httpkit.WriteError(w, r, http.StatusBadGateway, "upstream_unavailable",
			"translation upstream failed; please retry shortly", true, nil)
	}
}

var errServerBusy = errors.New("translate inflight capacity reached")

func (m *Module) translateOne(ctx context.Context, text, source, target string) (translateResult, error) {
	m.mu.RLock()
	pool := m.pool
	cache := m.cache
	endpoint := m.endpointURL
	ua := m.cfg.UserAgent
	sem := m.sem
	m.mu.RUnlock()

	if pool == nil {
		return translateResult{}, errors.New("translate module not initialized")
	}

	key := cacheKey(source, target, text)
	if cache != nil {
		if hit, ok := cache.Get(key); ok {
			hit.Cached = true
			return hit, nil
		}
	}

	// Acquire bounded upstream concurrency slot to protect local proxy exits.
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return translateResult{}, ctx.Err()
	default:
		return translateResult{}, errServerBusy
	}

	baseURL, err := url.Parse(endpoint)
	if err != nil {
		return translateResult{}, err
	}

	buildReq := func(rctx context.Context) (*http.Request, error) {
		u := *baseURL
		q := u.Query()
		q.Set("client", "gtx")
		q.Set("sl", source)
		q.Set("tl", target)
		q.Set("ie", "UTF-8")
		q.Set("oe", "UTF-8")
		q.Add("dt", "t")
		q.Add("dt", "at")
		u.RawQuery = q.Encode()

		form := url.Values{}
		form.Set("q", text)
		req, err := http.NewRequestWithContext(rctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Accept", "application/json, text/plain, */*")
		return req, nil
	}

	classify := func(resp *http.Response) outbound.Outcome {
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
			return outbound.OutcomeThrottled
		}
		if resp.StatusCode >= http.StatusInternalServerError {
			return outbound.OutcomeTransient
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return outbound.OutcomeTerminal
		}
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/html") {
			// Google CAPTCHA / consent challenge pages return 200 HTML -> treat as throttled.
			return outbound.OutcomeThrottled
		}
		return outbound.OutcomeSuccess
	}

	attempt, err := pool.Do(ctx, buildReq, classify)
	if err != nil {
		return translateResult{}, err
	}
	defer attempt.Response.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(attempt.Response.Body, maxResponseBytes))
	if err != nil {
		return translateResult{}, err
	}
	if attempt.Response.StatusCode < 200 || attempt.Response.StatusCode >= 300 {
		return translateResult{}, fmt.Errorf("upstream status %d", attempt.Response.StatusCode)
	}

	translated, detected, alts, err := parseGTXResponse(raw)
	if err != nil {
		return translateResult{}, err
	}
	if detected == "" {
		detected = source
	}
	res := translateResult{
		TranslatedText: translated,
		DetectedSource: detected,
		Target:         target,
		Alternatives:   alts,
		Cached:         false,
	}
	if cache != nil {
		cache.Put(key, res)
	}
	return res, nil
}

// parseGTXResponse parses the nested JSON array format returned by Google's gtx endpoint.
func parseGTXResponse(raw []byte) (translated, detected string, alternatives []string, err error) {
	var root []any
	if err := json.Unmarshal(raw, &root); err != nil || len(root) == 0 {
		return "", "", nil, errors.New("unexpected upstream response format")
	}

	// root[0] is an array of translation segments: [[translatedSegment, origSegment, ...], ...]
	if segs, ok := root[0].([]any); ok {
		var sb strings.Builder
		for _, s := range segs {
			pair, ok := s.([]any)
			if !ok || len(pair) == 0 {
				continue
			}
			if chunk, ok := pair[0].(string); ok {
				sb.WriteString(chunk)
			}
		}
		translated = sb.String()
	}

	// root[2] typically contains the detected source language code.
	if len(root) > 2 {
		if lang, ok := root[2].(string); ok {
			detected = strings.TrimSpace(lang)
		}
	}

	// root[5] optionally contains alternative translations (from dt=at).
	if len(root) > 5 {
		if altGroups, ok := root[5].([]any); ok {
			seen := map[string]struct{}{translated: {}}
			for _, g := range altGroups {
				group, ok := g.([]any)
				if !ok || len(group) < 3 {
					continue
				}
				cands, ok := group[2].([]any)
				if !ok {
					continue
				}
				for _, c := range cands {
					entry, ok := c.([]any)
					if !ok || len(entry) == 0 {
						continue
					}
					if alt, ok := entry[0].(string); ok && alt != "" {
						if _, dup := seen[alt]; !dup && len(alternatives) < 4 {
							seen[alt] = struct{}{}
							alternatives = append(alternatives, alt)
						}
					}
				}
			}
		}
	}

	if translated == "" {
		return "", "", nil, errors.New("empty translation returned by upstream")
	}
	return translated, detected, alternatives, nil
}

func (m *Module) recordCall(category, label string) {
	if m.deps.Stats == nil {
		return
	}
	m.deps.Stats.Record(module.StatsEvent{
		Module:   ModuleID,
		Category: category,
		Label:    label,
	})
}

func normalizeLang(raw, fallback string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallback
	}
	return s
}

func isValidLangCode(code string) bool {
	if code == "" || len(code) > 16 {
		return false
	}
	for _, r := range code {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func validateLangPair(source, target string) error {
	if !isValidLangCode(source) {
		return fmt.Errorf("invalid source language code %q", source)
	}
	if target == "" || strings.EqualFold(target, "auto") || !isValidLangCode(target) {
		return fmt.Errorf("valid target language code is required (got %q)", target)
	}
	return nil
}

func cacheKey(source, target, text string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + target + "\x00" + text))
	return hex.EncodeToString(sum[:16])
}

// ── Thread-safe bounded LRU + TTL cache ──────────────────────────────

type cacheEntry struct {
	key       string
	value     translateResult
	expiresAt time.Time
}

type lruCache struct {
	mu    sync.Mutex
	cap   int
	ttl   time.Duration
	ll    *list.List
	index map[string]*list.Element
}

func newLRUCache(capacity int, ttl time.Duration) *lruCache {
	return &lruCache{
		cap:   capacity,
		ttl:   ttl,
		ll:    list.New(),
		index: make(map[string]*list.Element, capacity),
	}
}

func (c *lruCache) Get(key string) (translateResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.index[key]
	if !ok {
		return translateResult{}, false
	}
	entry := el.Value.(*cacheEntry)
	if time.Now().After(entry.expiresAt) {
		c.ll.Remove(el)
		delete(c.index, key)
		return translateResult{}, false
	}
	c.ll.MoveToFront(el)
	return entry.value, true
}

func (c *lruCache) Put(key string, val translateResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	exp := time.Now().Add(c.ttl)
	if el, ok := c.index[key]; ok {
		entry := el.Value.(*cacheEntry)
		entry.value = val
		entry.expiresAt = exp
		c.ll.MoveToFront(el)
		return
	}
	if c.ll.Len() >= c.cap {
		back := c.ll.Back()
		if back != nil {
			old := back.Value.(*cacheEntry)
			delete(c.index, old.key)
			c.ll.Remove(back)
		}
	}
	el := c.ll.PushFront(&cacheEntry{key: key, value: val, expiresAt: exp})
	c.index[key] = el
}

func (c *lruCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}
