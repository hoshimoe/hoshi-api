// Package app wires configuration, compile-time modules, cluster mTLS stats,
// system endpoints, and the embedded data-driven web portal into one server.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/hoshimoe/hoshi-api/internal/cluster"
	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
	"github.com/hoshimoe/hoshi-api/internal/stats"
	"github.com/hoshimoe/hoshi-api/internal/web"
)

// Server encapsulates the running hoshi-api application.
type Server struct {
	cfg           *config.Config
	baseDir       string
	version       string
	logger        *slog.Logger
	ipExtractor   *httpkit.IPExtractor
	globalLimiter *ratelimit.Limiter
	coordinator   *cluster.Coordinator
	activeModules []module.Module
	httpServer    *http.Server
	handler       http.Handler
}

// New constructs and initializes a Server from cfg and the compile-time Registry.
func New(ctx context.Context, cfg *config.Config, baseDir, version string, reg *module.Registry) (*Server, error) {
	if cfg == nil {
		return nil, errors.New("config cannot be nil")
	}
	if reg == nil {
		return nil, errors.New("module registry cannot be nil")
	}
	if strings.TrimSpace(version) == "" {
		version = "dev"
	}

	logger := newLogger(cfg.Logging)

	// Reject unknown module keys in YAML immediately so typos never silently vanish.
	for modKey := range cfg.Modules {
		if _, ok := reg.Get(modKey); !ok {
			return nil, fmt.Errorf("modules.%s: unknown module (compiled modules: %s)",
				modKey, strings.Join(reg.IDs(), ", "))
		}
	}

	ipExtractor, err := httpkit.NewIPExtractor(cfg.Server.TrustedProxies)
	if err != nil {
		return nil, err
	}

	// Determine which compiled modules are enabled before initializing cluster coordinator
	// so heartbeats advertise the exact enabled module list.
	var toEnable []module.Module
	var enabledIDs []string
	for _, m := range reg.All() {
		node, exists := cfg.Modules[m.ID()]
		if !exists || !isModuleEnabled(&node) {
			continue
		}
		toEnable = append(toEnable, m)
		enabledIDs = append(enabledIDs, m.ID())
	}

	coord, err := cluster.New(cfg.Cluster, baseDir, version, enabledIDs, logger)
	if err != nil {
		return nil, err
	}

	deps := module.RuntimeDeps{
		Logger:      logger,
		Stats:       coord,
		IPExtractor: ipExtractor,
		BaseDir:     baseDir,
		APIPrefix:   cfg.Server.APIPrefix,
		PublicURL:   cfg.Server.PublicURL,
	}

	active := make([]module.Module, 0, len(toEnable))
	for _, m := range toEnable {
		node := cfg.Modules[m.ID()]
		if err := m.Init(ctx, deps, module.RawConfig{Node: &node}); err != nil {
			for _, initialized := range active {
				_ = initialized.Close(ctx)
			}
			_ = coord.Stop(ctx)
			return nil, fmt.Errorf("init module %q: %w", m.ID(), err)
		}
		active = append(active, m)
		logger.Info("module initialized", "module", m.ID(), "version", m.Describe().Version)
	}

	globalLimiter := ratelimit.New(cfg.RateLimit)

	srv := &Server{
		cfg:           cfg,
		baseDir:       baseDir,
		version:       version,
		logger:        logger,
		ipExtractor:   ipExtractor,
		globalLimiter: globalLimiter,
		coordinator:   coord,
		activeModules: active,
	}
	srv.handler = srv.buildHandler()
	srv.httpServer = &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           srv.handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Duration(cfg.Server.ReadTimeoutSec) * time.Second,
		WriteTimeout:      time.Duration(cfg.Server.WriteTimeoutSec) * time.Second,
		IdleTimeout:       time.Duration(cfg.Server.IdleTimeoutSec) * time.Second,
	}
	return srv, nil
}

// Handler returns the root HTTP handler (useful for httptest integration tests).
func (s *Server) Handler() http.Handler { return s.handler }

// Coordinator exposes the cluster coordinator (useful for sync inspection/tests).
func (s *Server) Coordinator() *cluster.Coordinator { return s.coordinator }

// Start begins cluster coordination and serves HTTP until ctx is canceled.
func (s *Server) Start(ctx context.Context) error {
	s.coordinator.Start(ctx)

	ln, err := net.Listen("tcp", s.cfg.Server.Listen)
	if err != nil {
		_ = s.Shutdown(context.Background())
		return fmt.Errorf("listen %s: %w", s.cfg.Server.Listen, err)
	}

	s.logger.Info("hoshi-api listening",
		"addr", ln.Addr().String(),
		"api_prefix", s.cfg.Server.APIPrefix,
		"cluster_mode", s.cfg.Cluster.Mode,
		"modules", len(s.activeModules),
		"version", s.version,
	)

	errCh := make(chan error, 1)
	go func() {
		errCh <- s.httpServer.Serve(ln)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return s.Shutdown(shutdownCtx)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		_ = s.Shutdown(context.Background())
		return err
	}
}

// Shutdown gracefully drains HTTP connections, closes modules, and flushes stats.
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("shutting down hoshi-api")
	var firstErr error
	if s.httpServer != nil {
		if err := s.httpServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			firstErr = err
		}
	}
	for _, m := range s.activeModules {
		if err := m.Close(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.globalLimiter != nil {
		s.globalLimiter.Stop()
	}
	if s.coordinator != nil {
		if err := s.coordinator.Stop(ctx); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()
	prefix := s.cfg.Server.APIPrefix

	// Lightweight load-balancer liveness endpoint.
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})

	// System data-driven public endpoints.
	mux.HandleFunc("GET "+prefix+"/meta", s.handleMeta)
	mux.HandleFunc("GET "+prefix+"/health", s.handleHealth)
	mux.HandleFunc("GET "+prefix+"/stats", s.handleStats)
	mux.HandleFunc("GET "+prefix+"/recent", s.handleRecent)

	// Register all compiled & enabled modules.
	router := module.NewRouter(mux, prefix, s.ipExtractor)
	for _, m := range s.activeModules {
		m.RegisterRoutes(router)
	}

	// API 404 fallback under apiPrefix so unknown API paths always return JSON envelope.
	mux.HandleFunc(prefix+"/", func(w http.ResponseWriter, r *http.Request) {
		httpkit.WriteError(w, r, http.StatusNotFound, "endpoint_not_found",
			"unknown API endpoint: "+r.URL.Path, false, nil)
	})

	// Embedded data-driven web portal mounted at root.
	mux.Handle("/", web.HandlerWithOptions(web.Options{
		APIPrefix: prefix,
		PublicURL: s.cfg.Server.PublicURL,
	}))

	// Global middleware stack: rate limit applies only to API endpoints (not static portal assets).
	var h http.Handler = mux
	if s.globalLimiter != nil {
		limited := s.globalLimiter.Middleware(s.ipExtractor, h)
		h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, prefix+"/") {
				limited.ServeHTTP(w, r)
				return
			}
			mux.ServeHTTP(w, r)
		})
	}
	h = httpkit.CORSMiddleware(s.cfg.Server.CORSOrigins)(h)
	h = httpkit.SecurityHeaders(h)
	h = s.accessLogMiddleware(h)
	h = httpkit.RequestIDMiddleware(h)
	return h
}

func (s *Server) handleMeta(w http.ResponseWriter, _ *http.Request) {
	descs := make([]module.Descriptor, 0, len(s.activeModules))
	for _, m := range s.activeModules {
		descs = append(descs, m.Describe())
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"service":      "hoshi-api",
		"version":      s.version,
		"api_prefix":   s.cfg.Server.APIPrefix,
		"cluster_mode": s.cfg.Cluster.Mode,
		"modules":      descs,
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	modReports := make(map[string]module.HealthReport, len(s.activeModules))
	overall := "ok"
	for _, m := range s.activeModules {
		rep := m.Health(r.Context())
		modReports[m.ID()] = rep
		switch rep.Status {
		case "down":
			if overall != "down" {
				overall = "degraded"
			}
		case "degraded":
			if overall == "ok" {
				overall = "degraded"
			}
		}
	}

	clSum := s.coordinator.Summary(r.Context())
	if clSum.SyncStatus == "degraded" && overall == "ok" {
		overall = "degraded"
	}

	statusCode := http.StatusOK
	if overall == "down" {
		statusCode = http.StatusServiceUnavailable
	}
	httpkit.WriteJSON(w, statusCode, map[string]any{
		"status":    overall,
		"version":   s.version,
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"cluster":   clSum,
		"modules":   modReports,
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	modFilter := strings.TrimSpace(r.URL.Query().Get("module"))
	snap, err := s.coordinator.StatsSnapshot(r.Context(), modFilter)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "stats_unavailable",
			"statistics snapshot is temporarily unavailable", true, nil)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, snap)
}

type recentCursor struct {
	BeforeID int64 `json:"before_id"`
}

func (s *Server) handleRecent(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	modFilter := strings.TrimSpace(q.Get("module"))
	catFilter := strings.TrimSpace(q.Get("category"))
	search := strings.TrimSpace(q.Get("q"))

	limit, err := httpkit.ParseBoundedInt(q.Get("limit"), 36, 1, 200)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid limit: "+err.Error(), false, nil)
		return
	}

	var cur recentCursor
	if rawCur := strings.TrimSpace(q.Get("cursor")); rawCur != "" {
		if err := httpkit.DecodeCursor(rawCur, &cur); err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_cursor", err.Error(), false, nil)
			return
		}
	}

	page, err := s.coordinator.RecentPage(r.Context(), stats.RecentQuery{
		Module:   modFilter,
		Category: catFilter,
		Search:   search,
		BeforeID: cur.BeforeID,
		Limit:    limit,
	})
	if err != nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "recent_unavailable",
			"recent activity is temporarily unavailable", true, nil)
		return
	}

	nextCursor := ""
	if page.HasMore && page.NextBeforeID > 0 {
		nextCursor, _ = httpkit.EncodeCursor(recentCursor{BeforeID: page.NextBeforeID})
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"items":       page.Items,
		"count":       len(page.Items),
		"total":       page.Total,
		"has_more":    page.HasMore,
		"next_cursor": nextCursor,
	})
}

func (s *Server) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			return
		}
		s.logger.Info("http",
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", httpkit.RequestID(r.Context()),
		)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func isModuleEnabled(node *yaml.Node) bool {
	if node == nil || node.Kind == 0 {
		return false
	}
	var probe struct {
		Enabled bool `yaml:"enabled"`
	}
	if err := node.Decode(&probe); err != nil {
		return false
	}
	return probe.Enabled
}

func newLogger(cfg config.LoggingConfig) *slog.Logger {
	var level slog.Level
	switch strings.ToLower(cfg.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	if strings.EqualFold(cfg.Format, "json") {
		return slog.New(slog.NewJSONHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewTextHandler(os.Stdout, opts))
}
