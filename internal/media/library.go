// Package media provides unified logical catalog loading, Local (os.Root) /
// Remote / Hybrid source resolution, weighted selection, Range-capable local
// serving, and pooled streaming proxy with passive source circuit breaking.
package media

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/httpkit"
)

const (
	SourceLocal  = "local"
	SourceRemote = "remote"
	SourceHybrid = "hybrid"

	sourceErrThreshold = 3
	sourceErrWindow    = 1 * time.Minute
	sourceCooldown     = 2 * time.Minute
)

// CatalogItem is a source-independent logical media entry identified by RelPath.
type CatalogItem struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Name        string `json:"name"`
	RelPath     string `json:"rel_path"`
	Size        int64  `json:"size"`
	Album       string `json:"album,omitempty"`
	DurationSec int    `json:"duration_sec,omitempty"`
}

// SourceConfig configures how a media source resolves catalog items.
type SourceConfig struct {
	Name         string `yaml:"name"`
	Type         string `yaml:"type"` // local | remote | hybrid
	RootDir      string `yaml:"root_dir"`
	BaseURL      string `yaml:"base_url"`
	Weight       int    `yaml:"weight"`
	XAccelPrefix string `yaml:"x_accel_prefix"`
}

// LibraryConfig is embedded by media modules (image, music).
type LibraryConfig struct {
	CatalogFiles   []string       `yaml:"catalog_files"`
	MinSize        string         `yaml:"min_size"`
	MaxSize        string         `yaml:"max_size"`
	AllowedFormats []string       `yaml:"allowed_formats"`
	Sources        []SourceConfig `yaml:"sources"`
}

// PublicSourceInfo is the sanitized source view exposed on public endpoints.
// Internal root directories and X-Accel prefixes are never exposed.
type PublicSourceInfo struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Weight      int    `json:"weight"`
	Healthy     bool   `json:"healthy"`
	ItemCount   int    `json:"item_count"`
	LocalCount  int    `json:"local_count"`
	RemoteReady bool   `json:"remote_ready"`
}

// Selection represents a concrete item bound to a chosen source.
type Selection struct {
	Item       CatalogItem
	Source     string
	SourceType string
	LocalHit   bool
	PublicURL  string
	RemoteURL  string
}

type sourceRuntime struct {
	cfg      SourceConfig
	root     *os.Root
	localIDs map[string]bool
	items    []CatalogItem

	hcMu        sync.Mutex
	errCount    int
	windowStart time.Time
	coolUntil   time.Time
}

func (sr *sourceRuntime) isHealthy(now time.Time) bool {
	sr.hcMu.Lock()
	defer sr.hcMu.Unlock()
	return sr.coolUntil.IsZero() || !now.Before(sr.coolUntil)
}

func (sr *sourceRuntime) markErr() {
	now := time.Now()
	sr.hcMu.Lock()
	defer sr.hcMu.Unlock()
	if sr.windowStart.IsZero() || now.Sub(sr.windowStart) > sourceErrWindow {
		sr.errCount = 0
		sr.windowStart = now
	}
	sr.errCount++
	if sr.errCount >= sourceErrThreshold {
		sr.coolUntil = now.Add(sourceCooldown)
	}
}

func (sr *sourceRuntime) markOK() {
	sr.hcMu.Lock()
	sr.errCount = 0
	sr.windowStart = time.Time{}
	sr.coolUntil = time.Time{}
	sr.hcMu.Unlock()
}

// Library manages a module's catalog items and configured local/remote/hybrid sources.
type Library struct {
	moduleID    string
	apiPrefix   string
	publicURL   string
	logger      *slog.Logger
	proxyClient *http.Client

	mu       sync.RWMutex
	catalog  []CatalogItem
	byID     map[string]CatalogItem
	sources  []*sourceRuntime
	bySource map[string]*sourceRuntime
}

// NewLibrary loads catalog files and binds configured sources.
func NewLibrary(moduleID, apiPrefix, publicURL, baseDir string, cfg LibraryConfig, logger *slog.Logger) (*Library, error) {
	if logger == nil {
		logger = slog.Default()
	}
	minSize, err := httpkit.ParseByteSize(cfg.MinSize)
	if err != nil {
		return nil, fmt.Errorf("%s.min_size: %w", moduleID, err)
	}
	maxSize, err := httpkit.ParseByteSize(cfg.MaxSize)
	if err != nil {
		return nil, fmt.Errorf("%s.max_size: %w", moduleID, err)
	}
	allowedExt := makeExtSet(cfg.AllowedFormats)

	var catalog []CatalogItem
	byID := make(map[string]CatalogItem)
	for _, f := range cfg.CatalogFiles {
		resolved := config.ResolvePath(baseDir, f)
		items, err := LoadCatalogFile(resolved)
		if err != nil {
			return nil, fmt.Errorf("load catalog %s: %w", f, err)
		}
		for _, it := range items {
			it.RelPath = cleanRelPath(it.RelPath)
			if it.RelPath == "" {
				continue
			}
			if !withinSize(it.Size, minSize, maxSize) {
				continue
			}
			if !allowExt(it.RelPath, allowedExt) {
				continue
			}
			if it.ID == "" {
				it.ID = ComputeItemID(it.Category, it.RelPath)
			}
			if _, dup := byID[it.ID]; dup {
				continue
			}
			byID[it.ID] = it
			catalog = append(catalog, it)
		}
	}

	sources := make([]*sourceRuntime, 0, len(cfg.Sources))
	bySource := make(map[string]*sourceRuntime, len(cfg.Sources))

	cleanupRoots := func() {
		for _, s := range sources {
			if s.root != nil {
				_ = s.root.Close()
			}
		}
	}

	for _, rawSrc := range cfg.Sources {
		sc := rawSrc
		sc.Name = strings.TrimSpace(sc.Name)
		sc.Type = strings.ToLower(strings.TrimSpace(sc.Type))
		sc.BaseURL = strings.TrimRight(strings.TrimSpace(sc.BaseURL), "/")
		sc.XAccelPrefix = strings.TrimRight(strings.TrimSpace(sc.XAccelPrefix), "/")
		if sc.Name == "" {
			cleanupRoots()
			return nil, fmt.Errorf("%s.sources: source name is required", moduleID)
		}
		if _, dup := bySource[sc.Name]; dup {
			cleanupRoots()
			return nil, fmt.Errorf("%s.sources: duplicate source name %q", moduleID, sc.Name)
		}
		if sc.Weight <= 0 {
			sc.Weight = 1
		}

		sr := &sourceRuntime{
			cfg:      sc,
			localIDs: make(map[string]bool),
		}

		switch sc.Type {
		case SourceLocal:
			if strings.TrimSpace(sc.RootDir) == "" {
				cleanupRoots()
				return nil, fmt.Errorf("%s.sources.%s: root_dir is required for type=local", moduleID, sc.Name)
			}
			rootPath := config.ResolvePath(baseDir, sc.RootDir)
			root, err := os.OpenRoot(rootPath)
			if err != nil {
				cleanupRoots()
				return nil, fmt.Errorf("%s.sources.%s: open root_dir %q: %w", moduleID, sc.Name, rootPath, err)
			}
			sr.root = root
			for _, it := range catalog {
				if fi, err := root.Stat(it.RelPath); err == nil && !fi.IsDir() {
					sr.localIDs[it.ID] = true
					if it.Size == 0 {
						it.Size = fi.Size()
					}
					sr.items = append(sr.items, it)
				}
			}

		case SourceRemote:
			if sc.BaseURL == "" {
				cleanupRoots()
				return nil, fmt.Errorf("%s.sources.%s: base_url is required for type=remote", moduleID, sc.Name)
			}
			if err := validateBaseURL(sc.BaseURL); err != nil {
				cleanupRoots()
				return nil, fmt.Errorf("%s.sources.%s: %w", moduleID, sc.Name, err)
			}
			sr.items = append(sr.items, catalog...)

		case SourceHybrid:
			if sc.BaseURL == "" {
				cleanupRoots()
				return nil, fmt.Errorf("%s.sources.%s: base_url is required for type=hybrid", moduleID, sc.Name)
			}
			if err := validateBaseURL(sc.BaseURL); err != nil {
				cleanupRoots()
				return nil, fmt.Errorf("%s.sources.%s: %w", moduleID, sc.Name, err)
			}
			if strings.TrimSpace(sc.RootDir) != "" {
				rootPath := config.ResolvePath(baseDir, sc.RootDir)
				if root, err := os.OpenRoot(rootPath); err == nil {
					sr.root = root
					for _, it := range catalog {
						if fi, statErr := root.Stat(it.RelPath); statErr == nil && !fi.IsDir() {
							sr.localIDs[it.ID] = true
						}
					}
				} else {
					logger.Info("hybrid source local root unavailable; serving via remote fallback",
						"module", moduleID, "source", sc.Name)
				}
			}
			sr.items = append(sr.items, catalog...)

		default:
			cleanupRoots()
			return nil, fmt.Errorf("%s.sources.%s: unsupported type %q (want local, remote, or hybrid)", moduleID, sc.Name, sc.Type)
		}

		sources = append(sources, sr)
		bySource[sc.Name] = sr
	}

	// Pooled transport without a whole-body Timeout so 40MB+ FLAC streams are never cut off.
	tr := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          64,
		MaxIdleConnsPerHost:   16,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
	}

	return &Library{
		moduleID:    moduleID,
		apiPrefix:   strings.TrimRight(apiPrefix, "/"),
		publicURL:   strings.TrimRight(publicURL, "/"),
		logger:      logger,
		proxyClient: &http.Client{Transport: tr},
		catalog:     catalog,
		byID:        byID,
		sources:     sources,
		bySource:    bySource,
	}, nil
}

// Close releases all os.Root handles and idle proxy connections.
func (l *Library) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, s := range l.sources {
		if s.root != nil {
			_ = s.root.Close()
			s.root = nil
		}
	}
	if l.proxyClient != nil {
		l.proxyClient.CloseIdleConnections()
	}
	return nil
}

// TotalCatalog returns total logical items loaded into the catalog.
func (l *Library) TotalCatalog() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.catalog)
}

// Sources returns sanitized public information for all configured sources.
func (l *Library) Sources() []PublicSourceInfo {
	now := time.Now()
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]PublicSourceInfo, 0, len(l.sources))
	for _, s := range l.sources {
		healthy := s.isHealthy(now)
		if s.cfg.Type == SourceLocal && len(s.items) == 0 {
			healthy = false
		}
		out = append(out, PublicSourceInfo{
			Name:        s.cfg.Name,
			Type:        s.cfg.Type,
			Weight:      s.cfg.Weight,
			Healthy:     healthy,
			ItemCount:   len(s.items),
			LocalCount:  len(s.localIDs),
			RemoteReady: s.cfg.BaseURL != "",
		})
	}
	return out
}

// Categories returns sorted category counts across all catalog items.
type CategoryCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func (l *Library) Categories() []CategoryCount {
	l.mu.RLock()
	defer l.mu.RUnlock()
	counts := make(map[string]int)
	for _, it := range l.catalog {
		if c := strings.TrimSpace(it.Category); c != "" {
			counts[c]++
		}
	}
	out := make([]CategoryCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, CategoryCount{Name: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// PickOptions specifies filtering constraints for random selection.
type PickOptions struct {
	Categories []string
	Sources    []string
	MinSize    int64
	MaxSize    int64
	Count      int
}

// PickRandom selects 1..Count unique items using source weights and health filtering.
func (l *Library) PickRandom(opts PickOptions) ([]Selection, error) {
	count := opts.Count
	if count <= 0 {
		count = 1
	}

	now := time.Now()
	l.mu.RLock()
	defer l.mu.RUnlock()

	if len(l.sources) == 0 {
		return nil, errors.New("no media sources configured")
	}

	chosenSources := l.selectSourcesLocked(opts.Sources, now)
	if len(chosenSources) == 0 {
		return nil, errors.New("no matching source found")
	}

	catSet := toLowerSet(opts.Categories)

	var pools []weightedPool
	totalWeight := 0

	for _, sr := range chosenSources {
		filtered := make([]CatalogItem, 0, len(sr.items))
		for _, it := range sr.items {
			if len(catSet) > 0 {
				if _, ok := catSet[strings.ToLower(it.Category)]; !ok {
					continue
				}
			}
			if !withinSize(it.Size, opts.MinSize, opts.MaxSize) {
				continue
			}
			filtered = append(filtered, it)
		}
		if len(filtered) > 0 {
			pools = append(pools, weightedPool{src: sr, items: filtered})
			totalWeight += sr.cfg.Weight
		}
	}

	if len(pools) == 0 {
		return nil, errors.New("no items matched constraints")
	}

	if count == 1 {
		pickedPool := pickWeightedPool(pools, totalWeight)
		it := pickedPool.items[rand.IntN(len(pickedPool.items))]
		return []Selection{l.buildSelectionLocked(pickedPool.src, it)}, nil
	}

	// For batch selection (count > 1), pick source by weight once, then sample distinct items.
	pickedPool := pickWeightedPool(pools, totalWeight)
	n := len(pickedPool.items)
	if count > n {
		count = n
	}
	perm := rand.Perm(n)
	out := make([]Selection, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, l.buildSelectionLocked(pickedPool.src, pickedPool.items[perm[i]]))
	}
	return out, nil
}

// ListFiltered returns deterministically sorted items matching optional filters
// (for cursor-paginated listing endpoints such as /api/v1/music/tracks).
func (l *Library) ListFiltered(categories []string, sourceName, query string) []Selection {
	now := time.Now()
	l.mu.RLock()
	defer l.mu.RUnlock()

	var targetSrc *sourceRuntime
	if sourceName != "" && !strings.EqualFold(sourceName, "all") {
		targetSrc = l.bySource[sourceName]
	} else {
		cands := l.selectSourcesLocked(nil, now)
		if len(cands) > 0 {
			targetSrc = cands[0]
		}
	}
	if targetSrc == nil {
		return nil
	}

	catSet := toLowerSet(categories)
	q := strings.ToLower(strings.TrimSpace(query))

	out := make([]Selection, 0, len(targetSrc.items))
	for _, it := range targetSrc.items {
		if len(catSet) > 0 {
			if _, ok := catSet[strings.ToLower(it.Category)]; !ok {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(it.Category + " " + it.Name + " " + it.Album)
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, l.buildSelectionLocked(targetSrc, it))
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Item.Category != out[j].Item.Category {
			return out[i].Item.Category < out[j].Item.Category
		}
		if out[i].Item.Name != out[j].Item.Name {
			return out[i].Item.Name < out[j].Item.Name
		}
		return out[i].Item.ID < out[j].Item.ID
	})
	return out
}

func (l *Library) selectSourcesLocked(requested []string, now time.Time) []*sourceRuntime {
	if len(requested) > 0 {
		reqSet := toLowerSet(requested)
		if _, all := reqSet["all"]; !all {
			var out []*sourceRuntime
			for _, s := range l.sources {
				if _, ok := reqSet[strings.ToLower(s.cfg.Name)]; ok {
					out = append(out, s)
				}
			}
			return out
		}
	}
	var healthy []*sourceRuntime
	for _, s := range l.sources {
		if s.isHealthy(now) {
			healthy = append(healthy, s)
		}
	}
	if len(healthy) > 0 {
		return healthy
	}
	return l.sources // fail-open if all sources are cooling
}

func (l *Library) buildSelectionLocked(sr *sourceRuntime, it CatalogItem) Selection {
	localHit := sr.root != nil && sr.localIDs[it.ID]
	var remoteURL string
	if sr.cfg.BaseURL != "" {
		remoteURL = joinRemoteURL(sr.cfg.BaseURL, it.RelPath)
	}
	pubURL := remoteURL
	if localHit {
		pubURL = fmt.Sprintf("%s%s/res/%s/%s/%s",
			l.publicURL, l.apiPrefix, l.moduleID, url.PathEscape(sr.cfg.Name), url.PathEscape(it.ID))
	}
	return Selection{
		Item:       it,
		Source:     sr.cfg.Name,
		SourceType: sr.cfg.Type,
		LocalHit:   localHit,
		PublicURL:  pubURL,
		RemoteURL:  remoteURL,
	}
}

// ServeLocal delivers a catalog-verified local file via os.Root with full Range/ETag support.
func (l *Library) ServeLocal(w http.ResponseWriter, r *http.Request, sourceName, itemID string) {
	l.mu.RLock()
	sr, ok := l.bySource[sourceName]
	var it CatalogItem
	var hasLocal bool
	if ok {
		it, hasLocal = l.byID[itemID]
		if hasLocal {
			hasLocal = sr.root != nil && sr.localIDs[itemID]
		}
	}
	l.mu.RUnlock()

	if !ok || !hasLocal {
		httpkit.WriteError(w, r, http.StatusNotFound, "resource_not_found", "requested local resource does not exist", false, nil)
		return
	}

	if sr.cfg.XAccelPrefix != "" {
		if ct := guessContentType(it.RelPath); ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
		w.Header().Set("X-Accel-Redirect", sr.cfg.XAccelPrefix+"/"+escapeRelPath(it.RelPath))
		w.WriteHeader(http.StatusOK)
		return
	}

	f, err := sr.root.Open(it.RelPath)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusNotFound, "resource_unavailable", "local resource could not be opened", false, nil)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || info.IsDir() {
		httpkit.WriteError(w, r, http.StatusNotFound, "resource_unavailable", "local resource is not a file", false, nil)
		return
	}

	if ct := guessContentType(it.RelPath); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("ETag", `"`+it.ID+`"`)
	w.Header().Set("Cache-Control", "public, max-age=86400, immutable")
	http.ServeContent(w, r, it.Name, info.ModTime(), f)
}

var streamHeaderAllowlist = []string{
	"Content-Type", "Content-Length", "Content-Disposition", "Content-Range",
	"Accept-Ranges", "Cache-Control", "ETag", "Last-Modified", "Expires",
}

// Deliver responds according to delivery ("redirect" | "stream") for a Selection.
func (l *Library) Deliver(w http.ResponseWriter, r *http.Request, sel Selection, delivery string) {
	switch delivery {
	case "stream":
		if sel.LocalHit {
			l.ServeLocal(w, r, sel.Source, sel.Item.ID)
			return
		}
		l.streamRemote(w, r, sel.RemoteURL, sel.Source, sel.Item.RelPath)
	default: // "redirect"
		if sel.PublicURL == "" {
			httpkit.WriteError(w, r, http.StatusBadGateway, "delivery_unavailable", "no delivery URL available for selected item", true, nil)
			return
		}
		http.Redirect(w, r, sel.PublicURL, http.StatusFound)
	}
}

func (l *Library) streamRemote(w http.ResponseWriter, r *http.Request, remoteURL, sourceName, relPath string) {
	if remoteURL == "" {
		httpkit.WriteError(w, r, http.StatusBadGateway, "upstream_unavailable", "remote URL unavailable", true, nil)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, remoteURL, nil)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadGateway, "upstream_invalid", "invalid upstream URL", false, nil)
		return
	}
	for _, h := range []string{"Range", "If-None-Match", "If-Modified-Since"} {
		if v := r.Header.Get(h); v != "" {
			req.Header.Set(h, v)
		}
	}

	resp, err := l.proxyClient.Do(req)
	if err != nil {
		l.markSourceErr(sourceName)
		httpkit.WriteError(w, r, http.StatusBadGateway, "upstream_fetch_failed", "failed to fetch upstream resource", true, nil)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusInternalServerError {
		l.markSourceErr(sourceName)
	} else {
		l.markSourceOK(sourceName)
	}

	for _, k := range streamHeaderAllowlist {
		for _, v := range resp.Header.Values(k) {
			w.Header().Add(k, v)
		}
	}
	if w.Header().Get("Content-Type") == "" {
		if ct := guessContentType(relPath); ct != "" {
			w.Header().Set("Content-Type", ct)
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (l *Library) markSourceErr(name string) {
	l.mu.RLock()
	sr := l.bySource[name]
	l.mu.RUnlock()
	if sr != nil {
		sr.markErr()
	}
}

func (l *Library) markSourceOK(name string) {
	l.mu.RLock()
	sr := l.bySource[name]
	l.mu.RUnlock()
	if sr != nil {
		sr.markOK()
	}
}

// ComputeItemID builds a stable 12-hex-char identifier from category and relative path.
func ComputeItemID(category, relPath string) string {
	sum := sha256.Sum256([]byte(category + "\x00" + cleanRelPath(relPath)))
	return hex.EncodeToString(sum[:6])
}

// LoadCatalogFile parses our v1 CatalogItem JSON array (and also accepts legacy formats).
func LoadCatalogFile(filePath string) ([]CatalogItem, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	var items []CatalogItem
	if err := json.Unmarshal(raw, &items); err == nil {
		return items, nil
	}
	return nil, errors.New("unsupported catalog JSON format: expected array of catalog items")
}

type weightedPool struct {
	src   *sourceRuntime
	items []CatalogItem
}

func pickWeightedPool(pools []weightedPool, totalWeight int) weightedPool {
	if len(pools) == 1 || totalWeight <= 0 {
		return pools[rand.IntN(len(pools))]
	}
	target := rand.IntN(totalWeight)
	acc := 0
	for _, p := range pools {
		acc += p.src.cfg.Weight
		if target < acc {
			return p
		}
	}
	return pools[len(pools)-1]
}

// cleanRelPath normalizes a logical relative path and rejects traversal attempts.
func cleanRelPath(p string) string {
	s := strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	s = strings.TrimLeft(s, "/")
	if s == "" {
		return ""
	}
	cleaned := path.Clean("/" + s)
	cleaned = strings.TrimLeft(cleaned, "/")
	if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "..") {
		return ""
	}
	return cleaned
}

func escapeRelPath(rel string) string {
	parts := strings.Split(cleanRelPath(rel), "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}

func joinRemoteURL(baseURL, relPath string) string {
	return strings.TrimRight(baseURL, "/") + "/" + escapeRelPath(relPath)
}

func validateBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("invalid base_url %q", raw)
	}
	return nil
}

func withinSize(size, minSize, maxSize int64) bool {
	if minSize > 0 && (size == 0 || size < minSize) {
		return false
	}
	if maxSize > 0 && size > maxSize {
		return false
	}
	return true
}

func makeExtSet(formats []string) map[string]struct{} {
	if len(formats) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(formats))
	for _, f := range formats {
		f = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(f)), ".")
		if f != "" {
			set[f] = struct{}{}
		}
	}
	return set
}

func allowExt(relPath string, allowed map[string]struct{}) bool {
	if len(allowed) == 0 {
		return true
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(relPath)), ".")
	_, ok := allowed[ext]
	return ok
}

func toLowerSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(values))
	for _, v := range values {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" {
			set[v] = struct{}{}
		}
	}
	return set
}

func guessContentType(relPath string) string {
	ext := strings.ToLower(filepath.Ext(relPath))
	switch ext {
	case ".webp":
		return "image/webp"
	case ".avif":
		return "image/avif"
	case ".flac":
		return "audio/flac"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".opus":
		return "audio/ogg"
	}
	return mime.TypeByExtension(ext)
}
