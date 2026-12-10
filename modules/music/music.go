// Package music implements the built-in random music & track library API module
// with full Range support for local os.Root and remote FLAC/MP3 streaming.
package music

import (
	"context"
	"net/http"
	"sort"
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
	artistOpts, srcOpts := m.dynamicOptions()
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
			"zh-TW": "隨機無損音樂與線上曲庫，支援歌手與關鍵字搜尋、即時試聽與進度拖曳。",
			"zh-CN": "随机无损音乐与在线曲库，支持歌手与关键词搜索、实时试听与进度拖动。",
			"en":    "Curated lossless audio and searchable music catalog with instant playback and seeking.",
			"ja":    "アーティストやキーワード検索、即時再生・シークに対応したロスレス音楽ライブラリ。",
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
					"zh-TW": "依歌手、來源與檔案大小隨機抽取曲目，支援重新導向、串流試聽或 JSON 資訊。",
					"zh-CN": "按歌手、来源与文件大小随机抽取曲目，支持重定向、流式试听或 JSON 信息。",
					"en":    "Pick random track(s) by artist, source, and size as redirect, audio stream, or JSON.",
					"ja":    "アーティストやサイズで絞り込み、リダイレクト／ストリーム／JSON で返却します。",
				},
				Params: []module.ParamSpec{
					{
						Name: "artist",
						In:   "query",
						Type: "combobox",
						Label: module.LocalizedText{
							"zh-TW": "歌手 / 分類", "zh-CN": "歌手 / 分类", "en": "Artist", "ja": "アーティスト",
						},
						Options: artistOpts,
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
							{Value: "stream", Label: module.LocalizedText{"zh-TW": "直接串流", "zh-CN": "直接流式", "en": "Audio Stream", "ja": "ストリーム"}},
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
						Placeholder: "e.g. 2mb",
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
						Placeholder: "e.g. 50mb",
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
				ID:      "music_tracks",
				Method:  http.MethodGet,
				Path:    "/music/tracks",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "搜尋與瀏覽曲庫", "zh-CN": "搜索与浏览曲库", "en": "Browse Tracks", "ja": "楽曲を検索・一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "依歌手或關鍵字搜尋並分頁瀏覽收錄曲目。",
					"zh-CN": "按歌手或关键词搜索并分页浏览收录曲目。",
					"en":    "Search and paginate tracks by artist, title, or album.",
					"ja":    "キーワードやアーティストで収録楽曲を検索・閲覧します。",
				},
				Params: []module.ParamSpec{
					{Name: "q", In: "query", Type: "string", Placeholder: "title / album", Label: module.LocalizedText{"zh-TW": "關鍵字", "zh-CN": "关键词", "en": "Keyword", "ja": "キーワード"}},
					{Name: "artist", In: "query", Type: "combobox", Label: module.LocalizedText{"zh-TW": "歌手", "zh-CN": "歌手", "en": "Artist", "ja": "アーティスト"}, Options: artistOpts},
					{Name: "source", In: "query", Type: "select", Label: module.LocalizedText{"zh-TW": "來源名稱", "zh-CN": "来源名称", "en": "Source", "ja": "ソース名"}, Options: srcOpts},
					{Name: "limit", In: "query", Type: "number", Default: 20, Min: module.IntPtr(1), Max: module.IntPtr(100), Label: module.LocalizedText{"zh-TW": "每頁筆數", "zh-CN": "每页条数", "en": "Limit", "ja": "取得件数"}},
					{Name: "cursor", In: "query", Type: "string", Placeholder: "next_cursor", Label: module.LocalizedText{"zh-TW": "下一頁標記", "zh-CN": "下一页标记", "en": "Cursor", "ja": "カーソル"}},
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
					"zh-TW": "音樂來源清單", "zh-CN": "音乐来源清单", "en": "Music Sources", "ja": "音楽ソース一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "查詢目前可用的音樂來源與狀態。", "zh-CN": "查询当前可用的音乐来源与状态。",
					"en": "List available music sources and current status.", "ja": "利用可能な音楽ソースと稼働状況を返します。",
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
		Summary: "lossless music and catalog",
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

func (m *Module) dynamicOptions() (artists []module.ParamOption, sources []module.ParamOption) {
	artists = []module.ParamOption{
		{
			Value: "",
			Label: module.LocalizedText{
				"zh-TW": "全部歌手",
				"zh-CN": "全部歌手",
				"en":    "All Artists",
				"ja":    "すべてのアーティスト",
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
		return artists, sources
	}

	cats := lib.Categories()
	// Sort artists by track count descending, then alphabetically so prolific artists appear first.
	sort.Slice(cats, func(i, j int) bool {
		if cats[i].Count != cats[j].Count {
			return cats[i].Count > cats[j].Count
		}
		return cats[i].Name < cats[j].Name
	})
	for _, c := range cats {
		artists = append(artists, module.ParamOption{
			Value: c.Name,
			Count: c.Count,
		})
	}
	for _, s := range lib.Sources() {
		sources = append(sources, module.ParamOption{
			Value: s.Name,
			Count: s.ItemCount,
		})
	}
	return artists, sources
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
