// Package image implements the built-in random image API module with support
// for local os.Root, remote, and hybrid sources.
package image

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/media"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

const ModuleID = "image"

// Config defines YAML configuration for modules.image.
type Config struct {
	Enabled   bool                `yaml:"enabled"`
	RateLimit ratelimit.Config    `yaml:"rate_limit"`
	Library   media.LibraryConfig `yaml:",inline"`
}

// Module implements module.Module for random curated imagery.
type Module struct {
	deps    module.RuntimeDeps
	mu      sync.RWMutex
	cfg     Config
	lib     *media.Library
	limiter *ratelimit.Limiter
}

// New constructs an uninitialized image Module.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return ModuleID }

func (m *Module) Describe() module.Descriptor {
	return module.Descriptor{
		ID:          ModuleID,
		Version:     "1.0.0",
		Category:    "media",
		MountPrefix: "/image",
		Title: module.LocalizedText{
			"zh-TW": "隨機圖像",
			"zh-CN": "随机图像",
			"en":    "Random Image",
			"ja":    "ランダム画像",
		},
		Summary: module.LocalizedText{
			"zh-TW": "精選插畫隨機分發，支援裝置自適應分類、多來源權重與本地資源零網路直出。",
			"zh-CN": "精选插画随机分发，支持设备自适应分类、多来源权重与本地资源零网络直出。",
			"en":    "Curated random artwork with device-aware categories, weighted sources, and zero-network local disk delivery.",
			"ja":    "デバイス自動判別・重み付きソース・ローカル直接配信に対応したランダム画像 API。",
		},
		Endpoints: []module.EndpointSpec{
			{
				ID:      "image_random",
				Method:  http.MethodGet,
				Path:    "/image/random",
				Preview: "image",
				Title: module.LocalizedText{
					"zh-TW": "取得隨機圖像",
					"zh-CN": "获取随机图像",
					"en":    "Fetch Random Image",
					"ja":    "ランダム画像を取得",
				},
				Description: module.LocalizedText{
					"zh-TW": "依分類、來源與體積篩選隨機圖片，可選擇 302 跳轉、伺服器串流或 JSON 中繼資料。",
					"zh-CN": "按分类、来源与体积筛选随机图片，可选择 302 跳转、服务器流式输出或 JSON 元数据。",
					"en":    "Pick a random image filtered by category, source, and file size with redirect, stream, or JSON delivery.",
					"ja":    "カテゴリ・ソース・サイズで絞り込み、リダイレクト／ストリーム／JSON 形式で返却します。",
				},
				Params: []module.ParamSpec{
					{
						Name:    "category",
						In:      "query",
						Type:    "select",
						Default: "auto",
						Label: module.LocalizedText{
							"zh-TW": "分類", "zh-CN": "分类", "en": "Category", "ja": "カテゴリ",
						},
						Options: []module.ParamOption{
							{Value: "auto", Label: module.LocalizedText{"zh-TW": "自動（依裝置）", "zh-CN": "自动（按设备）", "en": "Auto (Device UA)", "ja": "自動（端末判別）"}},
							{Value: "desktop", Label: module.LocalizedText{"zh-TW": "桌面壁紙", "zh-CN": "桌面壁纸", "en": "Desktop", "ja": "デスクトップ"}},
							{Value: "mobile", Label: module.LocalizedText{"zh-TW": "行動裝置", "zh-CN": "移动设备", "en": "Mobile", "ja": "モバイル"}},
							{Value: "sticker", Label: module.LocalizedText{"zh-TW": "貼紙 / 頭像", "zh-CN": "贴纸 / 头像", "en": "Sticker", "ja": "ステッカー"}},
							{Value: "ico", Label: module.LocalizedText{"zh-TW": "圖示", "zh-CN": "图标", "en": "Icon", "ja": "アイコン"}},
						},
					},
					{
						Name:    "delivery",
						In:      "query",
						Type:    "select",
						Default: "json",
						Label: module.LocalizedText{
							"zh-TW": "輸出模式", "zh-CN": "输出模式", "en": "Delivery", "ja": "配信形式",
						},
						Options: []module.ParamOption{
							{Value: "json", Label: module.LocalizedText{"zh-TW": "JSON 中繼資料", "zh-CN": "JSON 元数据", "en": "JSON Metadata", "ja": "JSON メタデータ"}},
							{Value: "redirect", Label: module.LocalizedText{"zh-TW": "302 重新導向", "zh-CN": "302 重定向", "en": "302 Redirect", "ja": "302 リダイレクト"}},
							{Value: "stream", Label: module.LocalizedText{"zh-TW": "直接串流輸出", "zh-CN": "直接流式输出", "en": "Direct Stream", "ja": "直接ストリーム"}},
						},
					},
					{
						Name:        "source",
						In:          "query",
						Type:        "string",
						Placeholder: "all",
						Label: module.LocalizedText{
							"zh-TW": "來源名稱", "zh-CN": "来源名称", "en": "Source", "ja": "ソース名",
						},
					},
					{
						Name:        "max_size",
						In:          "query",
						Type:        "string",
						Placeholder: "2mb",
						Label: module.LocalizedText{
							"zh-TW": "體積上限", "zh-CN": "体积上限", "en": "Max Size", "ja": "最大サイズ",
						},
					},
					{
						Name:        "count",
						In:          "query",
						Type:        "number",
						Default:     1,
						Placeholder: "1-10 (JSON)",
						Label: module.LocalizedText{
							"zh-TW": "筆數（僅 JSON）", "zh-CN": "条数（仅 JSON）", "en": "Count (JSON)", "ja": "件数（JSON のみ）",
						},
					},
				},
			},
			{
				ID:      "image_categories",
				Method:  http.MethodGet,
				Path:    "/image/categories",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "圖像分類清單", "zh-CN": "图像分类清单", "en": "Image Categories", "ja": "画像カテゴリ一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "列出所有可用分類與對應圖片總數。", "zh-CN": "列出所有可用分类与对应图片总数。",
					"en": "List available image categories and item counts.", "ja": "利用可能なカテゴリと件数を返します。",
				},
			},
			{
				ID:      "image_sources",
				Method:  http.MethodGet,
				Path:    "/image/sources",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "圖像來源狀態", "zh-CN": "图像来源状态", "en": "Image Sources", "ja": "画像ソース状態",
				},
				Description: module.LocalizedText{
					"zh-TW": "檢視各來源的本地／遠端／混合模式、權重與即時健康狀態。", "zh-CN": "查看各来源的本地／远程／混合模式、权重与实时健康状态。",
					"en": "Inspect configured local, remote, and hybrid media sources with weights and live health.", "ja": "ローカル／リモート／ハイブリッド各ソースの重みと稼働状態を確認します。",
				},
			},
		},
	}
}

func (m *Module) Init(_ context.Context, deps module.RuntimeDeps, rawCfg module.RawConfig) error {
	m.deps = deps
	return m.applyConfig(rawCfg)
}

func (m *Module) Reload(_ context.Context, rawCfg module.RawConfig) error {
	return m.applyConfig(rawCfg)
}

func (m *Module) applyConfig(rawCfg module.RawConfig) error {
	var cfg Config
	if err := rawCfg.DecodeStrictly(&cfg); err != nil {
		return err
	}
	lib, err := media.NewLibrary(ModuleID, m.deps.APIPrefix, m.deps.PublicURL, m.deps.BaseDir, cfg.Library, m.deps.Logger)
	if err != nil {
		return err
	}
	lim := ratelimit.New(cfg.RateLimit)

	m.mu.Lock()
	oldLib := m.lib
	oldLim := m.limiter
	m.cfg = cfg
	m.lib = lib
	m.limiter = lim
	m.mu.Unlock()

	if oldLib != nil {
		_ = oldLib.Close()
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
	sub.HandleFunc(http.MethodGet, "/image/random", m.handleRandom)
	sub.HandleFunc(http.MethodGet, "/image/categories", m.handleCategories)
	sub.HandleFunc(http.MethodGet, "/image/sources", m.handleSources)
	// Local resource endpoint (catalog-verified os.Root delivery).
	r.HandleFunc(http.MethodGet, "/res/image/{source}/{id}", m.handleLocalRes)
	r.HandleFunc(http.MethodHead, "/res/image/{source}/{id}", m.handleLocalRes)
}

func (m *Module) Health(_ context.Context) module.HealthReport {
	lib := m.currentLib()
	if lib == nil {
		return module.HealthReport{Status: "down", Summary: "image library not initialized"}
	}
	sources := lib.Sources()
	healthyCount := 0
	for _, s := range sources {
		if s.Healthy && s.ItemCount > 0 {
			healthyCount++
		}
	}
	status := "ok"
	if len(sources) == 0 || healthyCount == 0 {
		status = "down"
	} else if healthyCount < len(sources) {
		status = "degraded"
	}
	return module.HealthReport{
		Status:  status,
		Summary: "curated image delivery",
		Details: map[string]any{
			"catalog_items":   lib.TotalCatalog(),
			"sources_total":   len(sources),
			"sources_healthy": healthyCount,
			"sources":         sources,
		},
	}
}

func (m *Module) Close(_ context.Context) error {
	m.mu.Lock()
	lib := m.lib
	lim := m.limiter
	m.lib = nil
	m.limiter = nil
	m.mu.Unlock()
	if lim != nil {
		lim.Stop()
	}
	if lib != nil {
		return lib.Close()
	}
	return nil
}

func (m *Module) currentLib() *media.Library {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lib
}

var mobileUARe = regexp.MustCompile(`(?i)(android|iphone|ipad|ipod|blackberry|iemobile|opera mini|mobile)`)

type imagePayload struct {
	ID         string `json:"id"`
	Category   string `json:"category"`
	Name       string `json:"name"`
	SizeBytes  int64  `json:"size_bytes"`
	Source     string `json:"source"`
	SourceType string `json:"source_type"`
	LocalHit   bool   `json:"local_hit"`
	URL        string `json:"url"`
}

func toImagePayload(sel media.Selection) imagePayload {
	return imagePayload{
		ID:         sel.Item.ID,
		Category:   sel.Item.Category,
		Name:       sel.Item.Name,
		SizeBytes:  sel.Item.Size,
		Source:     sel.Source,
		SourceType: sel.SourceType,
		LocalHit:   sel.LocalHit,
		URL:        sel.PublicURL,
	}
}

func (m *Module) handleRandom(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "image library is unavailable", true, nil)
		return
	}

	q := r.URL.Query()
	categories := httpkit.SplitCSV(q.Get("category"))
	if len(categories) == 0 || hasToken(categories, "auto") {
		if mobileUARe.MatchString(r.UserAgent()) {
			categories = []string{"mobile"}
		} else {
			categories = []string{"desktop"}
		}
	}
	sources := httpkit.SplitCSV(q.Get("source"))

	minSize, err := httpkit.ParseByteSize(q.Get("min_size"))
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid min_size: "+err.Error(), false, map[string]any{"field_errors": map[string]string{"min_size": err.Error()}})
		return
	}
	maxSize, err := httpkit.ParseByteSize(q.Get("max_size"))
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid max_size: "+err.Error(), false, map[string]any{"field_errors": map[string]string{"max_size": err.Error()}})
		return
	}

	delivery := strings.ToLower(strings.TrimSpace(q.Get("delivery")))
	if delivery == "" {
		delivery = "redirect"
	}
	switch delivery {
	case "redirect", "stream", "json":
	default:
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "delivery must be redirect, stream, or json", false, map[string]any{"field_errors": map[string]string{"delivery": "unsupported delivery mode"}})
		return
	}

	count, err := httpkit.ParseBoundedInt(q.Get("count"), 1, 1, 10)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid count: "+err.Error(), false, map[string]any{"field_errors": map[string]string{"count": err.Error()}})
		return
	}
	if count > 1 && delivery != "json" {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "count > 1 is only supported when delivery=json", false, map[string]any{"field_errors": map[string]string{"count": "requires delivery=json"}})
		return
	}

	picked, err := lib.PickRandom(media.PickOptions{
		Categories: categories,
		Sources:    sources,
		MinSize:    minSize,
		MaxSize:    maxSize,
		Count:      count,
	})
	if err != nil {
		httpkit.WriteError(w, r, http.StatusNotFound, "not_found", err.Error(), false, nil)
		return
	}

	for _, sel := range picked {
		if m.deps.Stats != nil {
			m.deps.Stats.Record(module.StatsEvent{
				Module:    ModuleID,
				Category:  sel.Item.Category,
				Label:     sel.Item.Name,
				RefURL:    sel.PublicURL,
				SizeBytes: sel.Item.Size,
			})
		}
	}

	if delivery == "json" {
		if count == 1 {
			httpkit.WriteJSON(w, http.StatusOK, map[string]any{
				"item": toImagePayload(picked[0]),
			})
			return
		}
		items := make([]imagePayload, 0, len(picked))
		for _, sel := range picked {
			items = append(items, toImagePayload(sel))
		}
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{
			"items": items,
			"count": len(items),
		})
		return
	}

	lib.Deliver(w, r, picked[0], delivery)
}

func (m *Module) handleCategories(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "image library is unavailable", true, nil)
		return
	}
	cats := lib.Categories()
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"categories": cats,
		"total":      lib.TotalCatalog(),
	})
}

func (m *Module) handleSources(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "image library is unavailable", true, nil)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"sources": lib.Sources(),
	})
}

func (m *Module) handleLocalRes(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "image library is unavailable", true, nil)
		return
	}
	lib.ServeLocal(w, r, r.PathValue("source"), r.PathValue("id"))
}

func hasToken(list []string, target string) bool {
	for _, s := range list {
		if strings.EqualFold(strings.TrimSpace(s), target) {
			return true
		}
	}
	return false
}
