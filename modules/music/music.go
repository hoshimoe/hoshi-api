// Package music implements the built-in random music & track library API module
// with full Range support for local os.Root and remote FLAC/MP3 streaming.
package music

import (
	"context"
	"net/http"
	"strings"
	"sync"

	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/media"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

const ModuleID = "music"

// Config defines YAML configuration for modules.music.
type Config struct {
	Enabled   bool                `yaml:"enabled"`
	RateLimit ratelimit.Config    `yaml:"rate_limit"`
	Library   media.LibraryConfig `yaml:",inline"`
}

// Module implements module.Module for random music and track browsing.
type Module struct {
	deps    module.RuntimeDeps
	mu      sync.RWMutex
	cfg     Config
	lib     *media.Library
	limiter *ratelimit.Limiter
}

// New constructs an uninitialized music Module.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return ModuleID }

func (m *Module) Describe() module.Descriptor {
	return module.Descriptor{
		ID:          ModuleID,
		Version:     "1.0.0",
		Category:    "media",
		MountPrefix: "/music",
		Title: module.LocalizedText{
			"zh-TW": "隨機音樂",
			"zh-CN": "随机音乐",
			"en":    "Random Music",
			"ja":    "ランダム音楽",
		},
		Summary: module.LocalizedText{
			"zh-TW": "支援無損 FLAC 與多來源分流，提供完整 Range 進度拖曳、游標分頁曲庫檢索與本地磁碟直讀。",
			"zh-CN": "支持无损 FLAC 与多来源分流，提供完整 Range 进度拖动、游标分页曲库检索与本地磁盘直读。",
			"en":    "Lossless FLAC & audio distribution with full Range seeking, cursor-paginated track browsing, and local disk delivery.",
			"ja":    "FLAC 対応・Range シーク・カーソルページネーション検索・ローカル直接配信を備えた音楽 API。",
		},
		Endpoints: []module.EndpointSpec{
			{
				ID:      "music_random",
				Method:  http.MethodGet,
				Path:    "/music/random",
				Preview: "audio",
				Title: module.LocalizedText{
					"zh-TW": "取得隨機曲目", "zh-CN": "获取随机曲目", "en": "Fetch Random Track", "ja": "ランダム楽曲を取得",
				},
				Description: module.LocalizedText{
					"zh-TW": "依歌手、來源與檔案大小隨機抽取曲目，支援跳轉、串流或批次 JSON。",
					"zh-CN": "按歌手、来源与文件大小随机抽取曲目，支持跳转、流式或批量 JSON。",
					"en":    "Pick random track(s) by artist, source, and size with redirect, Range streaming, or JSON output.",
					"ja":    "アーティストやサイズで絞り込み、リダイレクト／Range ストリーム／JSON で返却します。",
				},
				Params: []module.ParamSpec{
					{
						Name:        "artist",
						In:          "query",
						Type:        "string",
						Placeholder: "e.g. YOASOBI",
						Label: module.LocalizedText{
							"zh-TW": "歌手 / 分類", "zh-CN": "歌手 / 分类", "en": "Artist", "ja": "アーティスト",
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
							{Value: "stream", Label: module.LocalizedText{"zh-TW": "Range 串流", "zh-CN": "Range 流式", "en": "Range Stream", "ja": "Range ストリーム"}},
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
				ID:      "music_tracks",
				Method:  http.MethodGet,
				Path:    "/music/tracks",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "瀏覽曲庫（游標分頁）", "zh-CN": "浏览曲库（游标分页）", "en": "Browse Tracks (Cursor)", "ja": "楽曲一覧（カーソル）",
				},
				Description: module.LocalizedText{
					"zh-TW": "依關鍵字與歌手篩選曲庫，採用不透明游標分頁。",
					"zh-CN": "按关键词与歌手筛选曲库，采用不透明游标分页。",
					"en":    "Search and paginate tracks using opaque cursor pagination.",
					"ja":    "キーワードやアーティストで楽曲を検索し、カーソルページネーションで取得します。",
				},
				Params: []module.ParamSpec{
					{Name: "q", In: "query", Type: "string", Placeholder: "title or album", Label: module.LocalizedText{"zh-TW": "關鍵字", "zh-CN": "关键词", "en": "Keyword", "ja": "キーワード"}},
					{Name: "artist", In: "query", Type: "string", Placeholder: "artist name", Label: module.LocalizedText{"zh-TW": "歌手", "zh-CN": "歌手", "en": "Artist", "ja": "アーティスト"}},
					{Name: "limit", In: "query", Type: "number", Default: 20, Label: module.LocalizedText{"zh-TW": "每頁筆數", "zh-CN": "每页条数", "en": "Limit", "ja": "取得件数"}},
					{Name: "cursor", In: "query", Type: "string", Placeholder: "next_cursor", Label: module.LocalizedText{"zh-TW": "分頁游標", "zh-CN": "分页游标", "en": "Cursor", "ja": "カーソル"}},
				},
			},
			{
				ID:      "music_artists",
				Method:  http.MethodGet,
				Path:    "/music/artists",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "歌手清單", "zh-CN": "歌手清单", "en": "Artists", "ja": "アーティスト一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "列出所有歌手與對應收錄曲數。", "zh-CN": "列出所有歌手与对应收录曲数。",
					"en": "List all artists and track counts.", "ja": "収録アーティストと曲数一覧を返します。",
				},
			},
			{
				ID:      "music_sources",
				Method:  http.MethodGet,
				Path:    "/music/sources",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "音樂來源狀態", "zh-CN": "音乐来源状态", "en": "Music Sources", "ja": "音楽ソース状態",
				},
				Description: module.LocalizedText{
					"zh-TW": "檢視各音樂來源的本地／遠端／混合狀態與健康度。", "zh-CN": "查看各音乐来源的本地／远程／混合状态与健康度。",
					"en": "Inspect configured music sources and live availability.", "ja": "音楽ソースの種別と稼働状態を確認します。",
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
	sub.HandleFunc(http.MethodGet, "/music/random", m.handleRandom)
	sub.HandleFunc(http.MethodGet, "/music/tracks", m.handleTracks)
	sub.HandleFunc(http.MethodGet, "/music/artists", m.handleArtists)
	sub.HandleFunc(http.MethodGet, "/music/sources", m.handleSources)
	r.HandleFunc(http.MethodGet, "/res/music/{source}/{id}", m.handleLocalRes)
	r.HandleFunc(http.MethodHead, "/res/music/{source}/{id}", m.handleLocalRes)
}

func (m *Module) Health(_ context.Context) module.HealthReport {
	lib := m.currentLib()
	if lib == nil {
		return module.HealthReport{Status: "down", Summary: "music library not initialized"}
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
		Summary: "lossless & multi-source audio delivery",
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

type trackPayload struct {
	ID          string `json:"id"`
	Artist      string `json:"artist"`
	Title       string `json:"title"`
	Album       string `json:"album,omitempty"`
	DurationSec int    `json:"duration_sec,omitempty"`
	SizeBytes   int64  `json:"size_bytes"`
	Source      string `json:"source"`
	SourceType  string `json:"source_type"`
	LocalHit    bool   `json:"local_hit"`
	URL         string `json:"url"`
}

func toTrackPayload(sel media.Selection) trackPayload {
	return trackPayload{
		ID:          sel.Item.ID,
		Artist:      sel.Item.Category,
		Title:       sel.Item.Name,
		Album:       sel.Item.Album,
		DurationSec: sel.Item.DurationSec,
		SizeBytes:   sel.Item.Size,
		Source:      sel.Source,
		SourceType:  sel.SourceType,
		LocalHit:    sel.LocalHit,
		URL:         sel.PublicURL,
	}
}

func (m *Module) handleRandom(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "music library is unavailable", true, nil)
		return
	}

	q := r.URL.Query()
	artists := httpkit.SplitCSV(q.Get("artist"))
	if len(artists) == 0 {
		artists = httpkit.SplitCSV(q.Get("category"))
	}
	sources := httpkit.SplitCSV(q.Get("source"))

	minSize, err := httpkit.ParseByteSize(q.Get("min_size"))
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid min_size: "+err.Error(), false, nil)
		return
	}
	maxSize, err := httpkit.ParseByteSize(q.Get("max_size"))
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid max_size: "+err.Error(), false, nil)
		return
	}

	delivery := strings.ToLower(strings.TrimSpace(q.Get("delivery")))
	if delivery == "" {
		delivery = "redirect"
	}
	switch delivery {
	case "redirect", "stream", "json":
	default:
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "delivery must be redirect, stream, or json", false, nil)
		return
	}

	count, err := httpkit.ParseBoundedInt(q.Get("count"), 1, 1, 10)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid count: "+err.Error(), false, nil)
		return
	}
	if count > 1 && delivery != "json" {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "count > 1 is only supported when delivery=json", false, nil)
		return
	}

	picked, err := lib.PickRandom(media.PickOptions{
		Categories: artists,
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
				Label:     sel.Item.Category + " - " + sel.Item.Name,
				RefURL:    sel.PublicURL,
				SizeBytes: sel.Item.Size,
			})
		}
	}

	if delivery == "json" {
		if count == 1 {
			httpkit.WriteJSON(w, http.StatusOK, map[string]any{
				"item": toTrackPayload(picked[0]),
			})
			return
		}
		items := make([]trackPayload, 0, len(picked))
		for _, sel := range picked {
			items = append(items, toTrackPayload(sel))
		}
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{
			"items": items,
			"count": len(items),
		})
		return
	}

	lib.Deliver(w, r, picked[0], delivery)
}

type trackCursor struct {
	AfterID string `json:"after_id"`
}

func (m *Module) handleTracks(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "music library is unavailable", true, nil)
		return
	}

	q := r.URL.Query()
	artists := httpkit.SplitCSV(q.Get("artist"))
	limit, err := httpkit.ParseBoundedInt(q.Get("limit"), 20, 1, 100)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid limit: "+err.Error(), false, nil)
		return
	}

	var cur trackCursor
	if rawCur := strings.TrimSpace(q.Get("cursor")); rawCur != "" {
		if err := httpkit.DecodeCursor(rawCur, &cur); err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_cursor", err.Error(), false, nil)
			return
		}
	}

	all := lib.ListFiltered(artists, strings.TrimSpace(q.Get("source")), q.Get("q"))
	start := 0
	if cur.AfterID != "" {
		found := false
		for i, sel := range all {
			if sel.Item.ID == cur.AfterID {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			start = len(all)
		}
	}

	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	page := make([]trackPayload, 0, end-start)
	for _, sel := range all[start:end] {
		page = append(page, toTrackPayload(sel))
	}

	nextCursor := ""
	if end < len(all) && len(page) > 0 {
		nextCursor, _ = httpkit.EncodeCursor(trackCursor{AfterID: page[len(page)-1].ID})
	}

	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"items":       page,
		"next_cursor": nextCursor,
		"total":       len(all),
	})
}

func (m *Module) handleArtists(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "music library is unavailable", true, nil)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"artists": lib.Categories(),
		"total":   lib.TotalCatalog(),
	})
}

func (m *Module) handleSources(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "music library is unavailable", true, nil)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"sources": lib.Sources(),
	})
}

func (m *Module) handleLocalRes(w http.ResponseWriter, r *http.Request) {
	lib := m.currentLib()
	if lib == nil {
		httpkit.WriteError(w, r, http.StatusServiceUnavailable, "module_unavailable", "music library is unavailable", true, nil)
		return
	}
	lib.ServeLocal(w, r, r.PathValue("source"), r.PathValue("id"))
}
