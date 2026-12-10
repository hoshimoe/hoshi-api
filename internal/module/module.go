// Package module defines the compile-time API module contract, metadata
// descriptors for the data-driven frontend, and module registry.
package module

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

// StatsEvent describes a single recorded API invocation for aggregation.
type StatsEvent struct {
	Module    string
	Category  string
	Label     string
	RefURL    string
	SizeBytes int64
}

// StatsRecorder is the non-blocking statistics sink injected into modules.
type StatsRecorder interface {
	Record(ev StatsEvent)
}

// RuntimeDeps provides core framework services to initialized modules.
type RuntimeDeps struct {
	Logger      *slog.Logger
	Stats       StatsRecorder
	IPExtractor *httpkit.IPExtractor
	BaseDir     string
	APIPrefix   string
	PublicURL   string
}

// RawConfig wraps the module-specific YAML subtree for strict decoding.
type RawConfig struct {
	Node *yaml.Node
}

// DecodeStrictly unmarshals the module config rejecting unknown YAML keys.
func (r RawConfig) DecodeStrictly(dst any) error {
	if r.Node == nil || r.Node.Kind == 0 {
		return nil
	}
	raw, err := yaml.Marshal(r.Node)
	if err != nil {
		return err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

// LocalizedText holds multi-language UI copy keyed by BCP-47 locale
// (e.g. "zh-TW", "zh-CN", "en", "ja").
type LocalizedText map[string]string

// ParamOption enumerates a selectable or autocomplete option for a query or body parameter.
type ParamOption struct {
	Value string        `json:"value"`
	Label LocalizedText `json:"label,omitempty"`
	Count int           `json:"count,omitempty"`
}

// ParamSpec describes one interactive input for the data-driven playground.
type ParamSpec struct {
	Name        string        `json:"name"`
	In          string        `json:"in"`   // "query" | "body"
	Type        string        `json:"type"` // "string" | "select" | "combobox" | "number" | "boolean" | "textarea"
	Required    bool          `json:"required,omitempty"`
	Default     any           `json:"default,omitempty"`
	Min         *int          `json:"min,omitempty"`
	Max         *int          `json:"max,omitempty"`
	Placeholder string        `json:"placeholder,omitempty"`
	Label       LocalizedText `json:"label"`
	Description LocalizedText `json:"description,omitempty"`
	Options     []ParamOption `json:"options,omitempty"`
}

// IntPtr returns a pointer to v (convenience helper for ParamSpec Min/Max bounds).
func IntPtr(v int) *int { return &v }

// EndpointSpec describes one public HTTP endpoint exposed by a module.
type EndpointSpec struct {
	ID          string        `json:"id"`
	Method      string        `json:"method"`
	Path        string        `json:"path"`    // relative to APIPrefix, e.g. "/image/random"
	Preview     string        `json:"preview"` // "image" | "audio" | "tidbit" | "translate" | "json"
	Title       LocalizedText `json:"title"`
	Description LocalizedText `json:"description"`
	Params      []ParamSpec   `json:"params,omitempty"`
}

// Descriptor is the public, non-sensitive metadata exposed via /api/v1/meta.
type Descriptor struct {
	ID          string         `json:"id"`
	Version     string         `json:"version"`
	Category    string         `json:"category"` // e.g. "media" | "content" | "utility"
	Title       LocalizedText  `json:"title"`
	Summary     LocalizedText  `json:"summary"`
	MountPrefix string         `json:"mount_prefix"`
	Endpoints   []EndpointSpec `json:"endpoints"`
}

// HealthReport conveys a module's sanitized operational status.
type HealthReport struct {
	Status  string         `json:"status"` // "ok" | "degraded" | "down"
	Summary string         `json:"summary,omitempty"`
	Details map[string]any `json:"details,omitempty"`
}

// Router scopes a module's HTTP registrations under the API prefix and
// optionally applies module-level rate limiting.
type Router struct {
	mux         *http.ServeMux
	apiPrefix   string
	ipExtractor *httpkit.IPExtractor
	middlewares []func(http.Handler) http.Handler
}

// NewRouter creates a scoped router mounted at apiPrefix.
func NewRouter(mux *http.ServeMux, apiPrefix string, ipExtractor *httpkit.IPExtractor) *Router {
	return &Router{
		mux:         mux,
		apiPrefix:   strings.TrimRight(apiPrefix, "/"),
		ipExtractor: ipExtractor,
	}
}

// WithLimiter derives a child router wrapped with a module-specific rate limiter.
func (r *Router) WithLimiter(lim *ratelimit.Limiter) *Router {
	if lim == nil {
		return r
	}
	mw := append([]func(http.Handler) http.Handler{}, r.middlewares...)
	mw = append(mw, func(next http.Handler) http.Handler {
		return lim.Middleware(r.ipExtractor, next)
	})
	return &Router{
		mux:         r.mux,
		apiPrefix:   r.apiPrefix,
		ipExtractor: r.ipExtractor,
		middlewares: mw,
	}
}

// Handle registers pattern (e.g. "GET /image/random") under the configured APIPrefix.
func (r *Router) Handle(method, relPath string, handler http.Handler) {
	p := r.apiPrefix + "/" + strings.TrimLeft(relPath, "/")
	if method != "" {
		p = strings.ToUpper(strings.TrimSpace(method)) + " " + p
	}
	h := handler
	for i := len(r.middlewares) - 1; i >= 0; i-- {
		h = r.middlewares[i](h)
	}
	r.mux.Handle(p, h)
}

// HandleFunc is a convenience wrapper around Handle for http.HandlerFunc.
func (r *Router) HandleFunc(method, relPath string, fn http.HandlerFunc) {
	r.Handle(method, relPath, fn)
}

// Module is the compile-time contract implemented by every built-in and custom API module.
type Module interface {
	ID() string
	Describe() Descriptor
	Init(ctx context.Context, deps RuntimeDeps, rawCfg RawConfig) error
	RegisterRoutes(r *Router)
	Health(ctx context.Context) HealthReport
	Close(ctx context.Context) error
}

// Reloadable may be optionally implemented by modules supporting config hot-reload.
type Reloadable interface {
	Reload(ctx context.Context, rawCfg RawConfig) error
}

// Registry maintains all compiled-in modules in deterministic registration order.
type Registry struct {
	order   []string
	modules map[string]Module
}

// NewRegistry creates an empty module Registry.
func NewRegistry() *Registry {
	return &Registry{
		modules: make(map[string]Module),
	}
}

// Register adds a module factory instance to the registry.
func (reg *Registry) Register(m Module) error {
	if m == nil {
		return errors.New("cannot register nil module")
	}
	id := strings.TrimSpace(m.ID())
	if id == "" {
		return errors.New("module ID cannot be empty")
	}
	if _, exists := reg.modules[id]; exists {
		return fmt.Errorf("duplicate module ID %q", id)
	}
	reg.order = append(reg.order, id)
	reg.modules[id] = m
	return nil
}

// Get looks up a module by ID.
func (reg *Registry) Get(id string) (Module, bool) {
	m, ok := reg.modules[id]
	return m, ok
}

// All returns registered modules in registration order.
func (reg *Registry) All() []Module {
	out := make([]Module, 0, len(reg.order))
	for _, id := range reg.order {
		out = append(out, reg.modules[id])
	}
	return out
}

// IDs returns sorted registered module IDs.
func (reg *Registry) IDs() []string {
	out := append([]string{}, reg.order...)
	sort.Strings(out)
	return out
}
