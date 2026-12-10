// Package cluster implements single-binary standalone, Hub, and Edge mTLS 1.3
// statistics synchronization with idempotent batch push, offline spooling, and
// singleflight read-through caching.
package cluster

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/pki"
	"github.com/hoshimoe/hoshi-api/internal/stats"
)

const (
	maxPendingBatches = 128
	nodeStaleWindow   = 90 * time.Second
)

// Coordinator manages statistics recording, querying, and Hub-Edge mTLS sync.
type Coordinator struct {
	cfg     config.ClusterConfig
	baseDir string
	version string
	modules []string
	logger  *slog.Logger

	agg   *stats.Aggregator
	store *stats.SQLiteStore

	// Hub mTLS listener
	hubServer   *http.Server
	hubListener net.Listener

	// Edge mTLS client & offline buffer
	edgeClient *http.Client
	hubURL     string
	spoolPath  string
	pendMu     sync.Mutex
	pending    []stats.Batch

	// Read-through snapshot cache (used by all modes to protect SQLite/Hub)
	cacheMu    sync.RWMutex
	cachedSnap stats.SyncSnapshot
	cacheTime  time.Time
	sfGroup    singleflight.Group

	// Sync telemetry
	syncMu     sync.RWMutex
	lastSyncAt time.Time
	lastErr    string

	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New initializes a Coordinator for standalone, hub, or edge mode.
func New(cfg config.ClusterConfig, baseDir, version string, enabledModules []string, logger *slog.Logger) (*Coordinator, error) {
	if logger == nil {
		logger = slog.Default()
	}
	c := &Coordinator{
		cfg:     cfg,
		baseDir: baseDir,
		version: version,
		modules: append([]string{}, enabledModules...),
		logger:  logger,
		agg:     stats.NewAggregator(cfg.NodeID, 256),
	}

	switch cfg.Mode {
	case "standalone", "hub":
		dbPath := config.ResolvePath(baseDir, cfg.SQLitePath)
		st, err := stats.OpenSQLite(dbPath)
		if err != nil {
			return nil, fmt.Errorf("open stats sqlite: %w", err)
		}
		c.store = st
	}

	if cfg.Mode == "hub" {
		caFile := config.ResolvePath(baseDir, cfg.Hub.CAFile)
		certFile := config.ResolvePath(baseDir, cfg.Hub.CertFile)
		keyFile := config.ResolvePath(baseDir, cfg.Hub.KeyFile)
		tlsCfg, err := pki.ServerTLSConfig(caFile, certFile, keyFile)
		if err != nil {
			_ = c.store.Close()
			return nil, fmt.Errorf("configure hub mTLS: %w", err)
		}
		ln, err := tls.Listen("tcp", cfg.Hub.Listen, tlsCfg)
		if err != nil {
			_ = c.store.Close()
			return nil, fmt.Errorf("listen hub mTLS on %s: %w", cfg.Hub.Listen, err)
		}
		c.hubListener = ln
		c.hubServer = &http.Server{
			Handler:           c.hubHandler(),
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       20 * time.Second,
			WriteTimeout:      20 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	if cfg.Mode == "edge" {
		caFile := config.ResolvePath(baseDir, cfg.Edge.CAFile)
		certFile := config.ResolvePath(baseDir, cfg.Edge.CertFile)
		keyFile := config.ResolvePath(baseDir, cfg.Edge.KeyFile)
		tlsCfg, err := pki.ClientTLSConfig(caFile, certFile, keyFile, cfg.Edge.ServerName)
		if err != nil {
			return nil, fmt.Errorf("configure edge mTLS: %w", err)
		}
		c.hubURL = strings.TrimRight(strings.TrimSpace(cfg.Edge.HubURL), "/")
		c.edgeClient = &http.Client{
			Timeout: 10 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig:     tlsCfg,
				ForceAttemptHTTP2:   true,
				MaxIdleConns:        8,
				IdleConnTimeout:     60 * time.Second,
				TLSHandshakeTimeout: 8 * time.Second,
			},
		}
		if sp := strings.TrimSpace(cfg.Edge.SpoolFile); sp != "" {
			c.spoolPath = config.ResolvePath(baseDir, sp)
			c.loadSpool()
		}
	}

	return c, nil
}

// HubAddr returns the bound hub mTLS address (useful in tests with ":0").
func (c *Coordinator) HubAddr() string {
	if c.hubListener == nil {
		return ""
	}
	return c.hubListener.Addr().String()
}

// Start launches background flush, cleanup, and (in hub mode) the mTLS server.
func (c *Coordinator) Start(parent context.Context) {
	ctx, cancel := context.WithCancel(parent)
	c.cancel = cancel

	// Initial heartbeat registration so node is visible immediately.
	if c.store != nil {
		_, _ = c.store.ApplyBatch(ctx, stats.Batch{
			NodeID:    c.cfg.NodeID,
			Heartbeat: c.heartbeat(),
		})
	}

	if c.hubServer != nil && c.hubListener != nil {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			c.logger.Info("cluster hub mTLS server listening", "addr", c.hubListener.Addr().String())
			if err := c.hubServer.Serve(c.hubListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
				c.logger.Error("cluster hub mTLS server error", "err", err)
			}
		}()
	}

	// Periodic stats flush loop
	flushInterval := time.Duration(c.cfg.FlushIntervalSec) * time.Second
	if flushInterval < time.Second {
		flushInterval = 3 * time.Second
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		ticker := time.NewTicker(flushInterval)
		defer ticker.Stop()
		// Edge sends an initial heartbeat / snapshot warm-up promptly.
		if c.cfg.Mode == "edge" {
			_ = c.Flush(ctx)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := c.Flush(ctx); err != nil && ctx.Err() == nil {
					c.logger.Warn("cluster stats flush failed", "mode", c.cfg.Mode, "err", err)
				}
			}
		}
	}()

	// Periodic recent-history pruning (only on standalone/hub owning SQLite)
	if c.store != nil {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			ticker := time.NewTicker(30 * time.Minute)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := c.store.Cleanup(ctx, c.cfg.RecentMaxRecords, c.cfg.RecentRetentionDays); err != nil {
						c.logger.Warn("stats cleanup failed", "err", err)
					}
				}
			}
		}()
	}
}

// Stop flushes remaining buffered deltas, stops background loops, and closes resources.
func (c *Coordinator) Stop(ctx context.Context) error {
	if c.cancel != nil {
		c.cancel()
	}

	// Best-effort final flush before shutting down hub server / SQLite.
	flushCtx, flushCancel := context.WithTimeout(ctx, 5*time.Second)
	_ = c.Flush(flushCtx)
	flushCancel()

	if c.hubServer != nil {
		_ = c.hubServer.Shutdown(ctx)
	}
	c.wg.Wait()

	if c.edgeClient != nil {
		c.edgeClient.CloseIdleConnections()
	}
	if c.store != nil {
		return c.store.Close()
	}
	return nil
}

// Record satisfies module.StatsRecorder with a zero-blocking memory append.
func (c *Coordinator) Record(ev module.StatsEvent) {
	c.agg.Record(ev)
}

func (c *Coordinator) heartbeat() stats.NodeHeartbeat {
	return stats.NodeHeartbeat{
		NodeID:  c.cfg.NodeID,
		Role:    c.cfg.Mode,
		Version: c.version,
		Modules: c.modules,
		Status:  "ok",
		SentAt:  time.Now().UTC().Format(time.RFC3339),
	}
}

// Flush drains buffered local deltas and commits them locally or pushes them to Hub.
func (c *Coordinator) Flush(ctx context.Context) error {
	batch, hasData := c.agg.Drain(c.heartbeat())

	switch c.cfg.Mode {
	case "standalone", "hub":
		if _, err := c.store.ApplyBatch(ctx, batch); err != nil {
			c.recordSyncResult(err)
			return err
		}
		if hasData {
			c.invalidateCache()
		}
		c.recordSyncResult(nil)
		return nil

	case "edge":
		return c.flushEdge(ctx, batch, hasData)
	}
	return nil
}

func (c *Coordinator) flushEdge(ctx context.Context, current stats.Batch, hasData bool) error {
	c.pendMu.Lock()
	if hasData || len(c.pending) == 0 {
		// Always push at least a heartbeat when queue is empty so Hub sees us online.
		if len(c.pending) >= maxPendingBatches {
			c.pending = c.pending[1:]
		}
		c.pending = append(c.pending, current)
	}
	toSend := append([]stats.Batch{}, c.pending...)
	c.pendMu.Unlock()

	sentCount := 0
	for _, b := range toSend {
		if err := c.pushBatchToHub(ctx, b); err != nil {
			c.persistPending()
			c.recordSyncResult(err)
			return err
		}
		sentCount++
	}

	c.pendMu.Lock()
	if sentCount >= len(c.pending) {
		c.pending = nil
	} else {
		c.pending = c.pending[sentCount:]
	}
	c.pendMu.Unlock()
	c.persistPending()

	c.recordSyncResult(nil)
	return nil
}

func (c *Coordinator) pushBatchToHub(ctx context.Context, b stats.Batch) error {
	payload, err := json.Marshal(b)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.hubURL+"/internal/v1/sync/push", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.edgeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("hub rejected sync push with HTTP %d", resp.StatusCode)
	}
	return nil
}

func (c *Coordinator) pullSnapshotFromHub(ctx context.Context) (stats.SyncSnapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.hubURL+"/internal/v1/sync/snapshot", nil)
	if err != nil {
		return stats.SyncSnapshot{}, err
	}
	resp, err := c.edgeClient.Do(req)
	if err != nil {
		return stats.SyncSnapshot{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return stats.SyncSnapshot{}, fmt.Errorf("hub snapshot returned HTTP %d", resp.StatusCode)
	}
	var snap stats.SyncSnapshot
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&snap); err != nil {
		return stats.SyncSnapshot{}, err
	}
	return snap, nil
}

func (c *Coordinator) pullRecentFromHub(ctx context.Context, q stats.RecentQuery) (stats.RecentPage, error) {
	vals := url.Values{}
	if m := strings.TrimSpace(q.Module); m != "" && m != "all" {
		vals.Set("module", m)
	}
	if cat := strings.TrimSpace(q.Category); cat != "" {
		vals.Set("category", cat)
	}
	if kw := strings.TrimSpace(q.Search); kw != "" {
		vals.Set("q", kw)
	}
	if q.BeforeID > 0 {
		vals.Set("before_id", strconv.FormatInt(q.BeforeID, 10))
	}
	if q.Limit > 0 {
		vals.Set("limit", strconv.Itoa(q.Limit))
	}
	target := c.hubURL + "/internal/v1/sync/recent"
	if enc := vals.Encode(); enc != "" {
		target += "?" + enc
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return stats.RecentPage{}, err
	}
	resp, err := c.edgeClient.Do(req)
	if err != nil {
		return stats.RecentPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return stats.RecentPage{}, fmt.Errorf("hub recent query returned HTTP %d", resp.StatusCode)
	}
	var page stats.RecentPage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page); err != nil {
		return stats.RecentPage{}, err
	}
	return page, nil
}

// StatsSnapshot returns cached or freshly fetched global statistics.
func (c *Coordinator) StatsSnapshot(ctx context.Context, modFilter string) (stats.Snapshot, error) {
	syncSnap, err := c.getSyncSnapshot(ctx)
	if err != nil {
		return stats.Snapshot{}, err
	}
	return stats.FilterSnapshot(syncSnap.Stats, modFilter), nil
}

// RecentItems returns cached or freshly fetched recent global invocations.
func (c *Coordinator) RecentItems(ctx context.Context, modFilter string, limit int) ([]stats.RecentItem, error) {
	page, err := c.RecentPage(ctx, stats.RecentQuery{Module: modFilter, Limit: limit})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// RecentPage returns a filtered, keyset-paginated slice of global recent invocations.
// Standalone/Hub query SQLite directly; Edge pulls deep pages from Hub over mTLS
// and degrades gracefully to its cached snapshot if Hub briefly blinks.
func (c *Coordinator) RecentPage(ctx context.Context, q stats.RecentQuery) (stats.RecentPage, error) {
	if q.Limit <= 0 {
		q.Limit = 30
	}
	if q.Limit > 200 {
		q.Limit = 200
	}
	if c.store != nil {
		return c.store.QueryRecentPage(ctx, q)
	}
	if c.edgeClient != nil && c.hubURL != "" {
		if page, err := c.pullRecentFromHub(ctx, q); err == nil {
			return page, nil
		}
	}
	syncSnap, err := c.getSyncSnapshot(ctx)
	if err != nil {
		return stats.RecentPage{}, err
	}
	return stats.FilterRecentSlice(syncSnap.Recent, q), nil
}

// Summary returns sanitized cluster topology & sync health for /api/v1/health.
func (c *Coordinator) Summary(ctx context.Context) stats.ClusterSummary {
	c.syncMu.RLock()
	lastSync := c.lastSyncAt
	lastErr := c.lastErr
	c.syncMu.RUnlock()

	c.pendMu.Lock()
	pendingCnt := len(c.pending)
	c.pendMu.Unlock()

	summary := stats.ClusterSummary{
		Mode:         c.cfg.Mode,
		NodesOnline:  1,
		NodesTotal:   1,
		SyncStatus:   "local",
		PendingCount: pendingCnt,
	}
	if !lastSync.IsZero() {
		summary.LastSyncAt = lastSync.UTC().Format(time.RFC3339)
	}

	switch c.cfg.Mode {
	case "standalone":
		summary.SyncStatus = "local"
	case "hub":
		summary.SyncStatus = "healthy"
		if lastErr != "" {
			summary.SyncStatus = "degraded"
		}
		if c.store != nil {
			if online, total, err := c.store.CountNodes(ctx, nodeStaleWindow); err == nil {
				if online < 1 {
					online = 1
				}
				if total < 1 {
					total = 1
				}
				summary.NodesOnline = online
				summary.NodesTotal = total
			}
		}
	case "edge":
		if lastErr != "" || pendingCnt > 0 {
			summary.SyncStatus = "degraded"
		} else if !lastSync.IsZero() {
			summary.SyncStatus = "healthy"
		} else {
			summary.SyncStatus = "degraded"
		}
		c.cacheMu.RLock()
		if c.cachedSnap.NodesTotal > 0 {
			summary.NodesOnline = c.cachedSnap.NodesOnline
			summary.NodesTotal = c.cachedSnap.NodesTotal
		}
		c.cacheMu.RUnlock()
	}
	return summary
}

func (c *Coordinator) getSyncSnapshot(ctx context.Context) (stats.SyncSnapshot, error) {
	ttl := time.Duration(c.cfg.SnapshotTTLSec) * time.Second
	if ttl <= 0 {
		ttl = 5 * time.Second
	}

	c.cacheMu.RLock()
	if !c.cacheTime.IsZero() && time.Since(c.cacheTime) < ttl {
		snap := c.cachedSnap
		c.cacheMu.RUnlock()
		return snap, nil
	}
	stale := c.cachedSnap
	hasStale := !c.cacheTime.IsZero()
	c.cacheMu.RUnlock()

	v, err, _ := c.sfGroup.Do("snapshot", func() (any, error) {
		var snap stats.SyncSnapshot
		var fetchErr error
		if c.store != nil {
			snap, fetchErr = c.buildLocalSyncSnapshot(ctx)
		} else {
			snap, fetchErr = c.pullSnapshotFromHub(ctx)
		}
		if fetchErr != nil {
			return nil, fetchErr
		}
		c.cacheMu.Lock()
		c.cachedSnap = snap
		c.cacheTime = time.Now()
		c.cacheMu.Unlock()
		return snap, nil
	})
	if err != nil {
		// Graceful degradation: serve last known snapshot if Hub briefly blinks.
		if hasStale {
			return stale, nil
		}
		return stats.SyncSnapshot{}, err
	}
	return v.(stats.SyncSnapshot), nil
}

func (c *Coordinator) buildLocalSyncSnapshot(ctx context.Context) (stats.SyncSnapshot, error) {
	st, err := c.store.QueryStats(ctx, 14)
	if err != nil {
		return stats.SyncSnapshot{}, err
	}
	rec, err := c.store.QueryRecent(ctx, "all", 200)
	if err != nil {
		return stats.SyncSnapshot{}, err
	}
	online, total, _ := c.store.CountNodes(ctx, nodeStaleWindow)
	if online < 1 {
		online = 1
	}
	if total < 1 {
		total = 1
	}
	return stats.SyncSnapshot{
		Stats:       st,
		Recent:      rec,
		NodesOnline: online,
		NodesTotal:  total,
	}, nil
}

func (c *Coordinator) invalidateCache() {
	c.cacheMu.Lock()
	c.cacheTime = time.Time{}
	c.cacheMu.Unlock()
}

func (c *Coordinator) recordSyncResult(err error) {
	c.syncMu.Lock()
	if err == nil {
		c.lastSyncAt = time.Now().UTC()
		c.lastErr = ""
	} else {
		c.lastErr = err.Error()
	}
	c.syncMu.Unlock()
}

// ── Hub mTLS internal HTTP API ───────────────────────────────────────

func (c *Coordinator) hubHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /internal/v1/sync/ping", func(w http.ResponseWriter, r *http.Request) {
		nodeID, ok := peerNodeID(r)
		if !ok {
			httpkit.WriteError(w, r, http.StatusUnauthorized, "mtls_identity_missing", "valid client certificate required", false, nil)
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"hub_id":  c.cfg.NodeID,
			"peer_id": nodeID,
		})
	})

	mux.HandleFunc("POST /internal/v1/sync/push", func(w http.ResponseWriter, r *http.Request) {
		nodeID, ok := peerNodeID(r)
		if !ok {
			httpkit.WriteError(w, r, http.StatusUnauthorized, "mtls_identity_missing", "valid client certificate required", false, nil)
			return
		}
		var b stats.Batch
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&b); err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_payload", "malformed sync batch JSON", false, nil)
			return
		}
		// Enforce certificate CN as authoritative node identity.
		b.NodeID = nodeID
		b.Heartbeat.NodeID = nodeID
		if b.Heartbeat.Role == "" {
			b.Heartbeat.Role = "edge"
		}

		dup, err := c.store.ApplyBatch(r.Context(), b)
		if err != nil {
			c.logger.Error("hub failed to apply edge batch", "peer", nodeID, "err", err)
			httpkit.WriteError(w, r, http.StatusInternalServerError, "apply_failed", "failed to persist batch", true, nil)
			return
		}
		c.invalidateCache()
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{
			"accepted":  true,
			"duplicate": dup,
		})
	})

	mux.HandleFunc("GET /internal/v1/sync/snapshot", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := peerNodeID(r); !ok {
			httpkit.WriteError(w, r, http.StatusUnauthorized, "mtls_identity_missing", "valid client certificate required", false, nil)
			return
		}
		snap, err := c.getSyncSnapshot(r.Context())
		if err != nil {
			httpkit.WriteError(w, r, http.StatusInternalServerError, "snapshot_failed", "failed to query stats snapshot", true, nil)
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, snap)
	})

	mux.HandleFunc("GET /internal/v1/sync/recent", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := peerNodeID(r); !ok {
			httpkit.WriteError(w, r, http.StatusUnauthorized, "mtls_identity_missing", "valid client certificate required", false, nil)
			return
		}
		q := r.URL.Query()
		limit, err := httpkit.ParseBoundedInt(q.Get("limit"), 36, 1, 200)
		if err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid limit", false, nil)
			return
		}
		var beforeID int64
		if raw := strings.TrimSpace(q.Get("before_id")); raw != "" {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 {
				httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid before_id", false, nil)
				return
			}
			beforeID = v
		}
		page, err := c.store.QueryRecentPage(r.Context(), stats.RecentQuery{
			Module:   strings.TrimSpace(q.Get("module")),
			Category: strings.TrimSpace(q.Get("category")),
			Search:   strings.TrimSpace(q.Get("q")),
			BeforeID: beforeID,
			Limit:    limit,
		})
		if err != nil {
			httpkit.WriteError(w, r, http.StatusInternalServerError, "recent_failed", "failed to query recent history", true, nil)
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, page)
	})
	return mux
}

func peerNodeID(r *http.Request) (string, bool) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", false
	}
	cn := strings.TrimSpace(r.TLS.PeerCertificates[0].Subject.CommonName)
	if cn == "" {
		return "", false
	}
	return cn, true
}

// ── Optional Edge offline spool persistence ──────────────────────────

func (c *Coordinator) loadSpool() {
	if c.spoolPath == "" {
		return
	}
	f, err := os.Open(c.spoolPath)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 2<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var b stats.Batch
		if err := json.Unmarshal([]byte(line), &b); err == nil {
			c.pending = append(c.pending, b)
		}
	}
}

func (c *Coordinator) persistPending() {
	if c.spoolPath == "" {
		return
	}
	c.pendMu.Lock()
	cp := append([]stats.Batch{}, c.pending...)
	c.pendMu.Unlock()

	if len(cp) == 0 {
		_ = os.Remove(c.spoolPath)
		return
	}
	if dir := filepath.Dir(c.spoolPath); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	var buf bytes.Buffer
	for _, b := range cp {
		if line, err := json.Marshal(b); err == nil {
			buf.Write(line)
			buf.WriteByte('\n')
		}
	}
	tmp := c.spoolPath + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err == nil {
		_ = os.Rename(tmp, c.spoolPath)
	}
}
