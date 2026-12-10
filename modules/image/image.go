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
	catOpts, srcOpts := m.dynamicOptions()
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
			"zh-TW": "精選高畫質插畫隨機取得，支援依裝置自動分辨桌面與行動端、分類與體積篩選。",
			"zh-CN": "精选高画质插画随机获取，支持按设备自动区分桌面与移动端、分类与体积筛选。",
			"en":    "Curated random artwork with automatic desktop/mobile detection and category or size filters.",
			"ja":    "デバイス自動判別やカテゴリ・サイズ指定に対応した、厳選ランダム画像サービス。",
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
					"zh-TW": "依分類、來源與體積篩選隨機圖片，支援重新導向、直接串流或 JSON 資訊。",
					"zh-CN": "按分类、来源与体积筛选随机图片，支持重定向、直接流式或 JSON 信息。",
					"en":    "Pick a random image filtered by category, source, and file size as redirect, stream, or JSON.",
					"ja":    "カテゴリ・ソース・サイズで絞り込み、リダイレクト／ストリーム／JSON で返却します。",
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
						Options: catOpts,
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
							{Value: "json", Label: module.LocalizedText{"zh-TW": "JSON 資訊", "zh-CN": "JSON 信息", "en": "JSON Metadata", "ja": "JSON 情報"}},
							{Value: "redirect", Label: module.LocalizedText{"zh-TW": "302 重新導向", "zh-CN": "302 重定向", "en": "302 Redirect", "ja": "302 リダイレクト"}},
							{Value: "stream", Label: module.LocalizedText{"zh-TW": "直接串流輸出", "zh-CN": "直接流式输出", "en": "Direct Stream", "ja": "直接ストリーム"}},
						},
					},
					{
						Name: "source",
						In:   "query",
						Type: "select",
						Label: module.LocalizedText{
							"zh-TW": "來源名稱", "zh-CN": "来源名称", "en": "Source", "ja": "ソース名",
						},
						Options: srcOpts,
					},
					{
						Name:        "min_size",
						In:          "query",
						Type:        "string",
						Placeholder: "e.g. 200kb",
						Label: module.LocalizedText{
							"zh-TW": "體積下限", "zh-CN": "体积下限", "en": "Min Size", "ja": "最小サイズ",
						},
						Description: module.LocalizedText{
							"zh-TW": "支援 B / byte / KB / MB / GB",
							"zh-CN": "支持 B / byte / KB / MB / GB",
							"en":    "Units: B / byte / KB / MB / GB",
							"ja":    "単位：B / byte / KB / MB / GB",
						},
					},
					{
						Name:        "max_size",
						In:          "query",
						Type:        "string",
						Placeholder: "e.g. 2mb",
						Label: module.LocalizedText{
							"zh-TW": "體積上限", "zh-CN": "体积上限", "en": "Max Size", "ja": "最大サイズ",
						},
						Description: module.LocalizedText{
							"zh-TW": "支援 B / byte / KB / MB / GB",
							"zh-CN": "支持 B / byte / KB / MB / GB",
							"en":    "Units: B / byte / KB / MB / GB",
							"ja":    "単位：B / byte / KB / MB / GB",
						},
					},
					{
						Name:        "count",
						In:          "query",
						Type:        "number",
						Default:     1,
						Min:         module.IntPtr(1),
						Max:         module.IntPtr(10),
						Placeholder: "1-10",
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
					"zh-TW": "圖像來源清單", "zh-CN": "图像来源清单", "en": "Image Sources", "ja": "画像ソース一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "查詢目前可用的圖像來源與狀態。", "zh-CN": "查询当前可用的图像来源与状态。",
					"en": "List available image sources and current status.", "ja": "利用可能な画像ソースと稼働状況を返します。",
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

var imageCategoryLabels = map[string]module.LocalizedText{
	"desktop": {"zh-TW": "桌面壁紙", "zh-CN": "桌面壁纸", "en": "Desktop", "ja": "デスクトップ"},
	"mobile":  {"zh-TW": "行動裝置", "zh-CN": "移动设备", "en": "Mobile", "ja": "モバイル"},
	"sticker": {"zh-TW": "貼紙 / 頭像", "zh-CN": "贴纸 / 头像", "en": "Sticker", "ja": "ステッカー"},
	"ico":     {"zh-TW": "圖示", "zh-CN": "图标", "en": "Icon", "ja": "アイコン"},
}

var imageCategoryOrder = []string{"desktop", "mobile", "sticker", "ico"}

func (m *Module) dynamicOptions() (categories []module.ParamOption, sources []module.ParamOption) {
	categories = []module.ParamOption{
		{
			Value: "auto",
			Label: module.LocalizedText{
				"zh-TW": "自動（依裝置）",
				"zh-CN": "自动（按设备）",
				"en":    "Auto (By Device)",
				"ja":    "自動（端末判別）",
			},
		},
	}
	sources = []module.ParamOption{
		{
			Value: "",
			Label: module.LocalizedText{
				"zh-TW": "全部來源",
				"zh-CN": "全部来源",
				"en":    "All Sources",
				"ja":    "すべてのソース",
			},
		},
	}

	lib := m.currentLib()
	if lib == nil {
		for _, k := range imageCategoryOrder {
			categories = append(categories, module.ParamOption{Value: k, Label: imageCategoryLabels[k]})
		}
		return categories, sources
	}

	liveCats := lib.Categories()
	if len(liveCats) == 0 {
		for _, k := range imageCategoryOrder {
			categories = append(categories, module.ParamOption{Value: k, Label: imageCategoryLabels[k]})
		}
	} else {
		countByName := make(map[string]int, len(liveCats))
		for _, c := range liveCats {
			countByName[c.Name] = c.Count
		}
		seen := make(map[string]bool, len(liveCats))
		for _, k := range imageCategoryOrder {
			if cnt, ok := countByName[k]; ok {
				categories = append(categories, module.ParamOption{
					Value: k,
					Label: imageCategoryLabels[k],
					Count: cnt,
				})
				seen[k] = true
			}
		}
		// Append any custom categories present in operator catalogs (already sorted by Name).
		for _, c := range liveCats {
			if seen[c.Name] {
				continue
			}
			categories = append(categories, module.ParamOption{
				Value: c.Name,
				Count: c.Count,
			})
		}
	}

	for _, s := range lib.Sources() {
		sources = append(sources, module.ParamOption{
			Value: s.Name,
			Count: s.ItemCount,
		})
	}
	return categories, sources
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
	if minSize > 0 && maxSize > 0 && minSize > maxSize {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "min_size must be less than or equal to max_size", false, map[string]any{"field_errors": map[string]string{"min_size": "exceeds max_size"}})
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
