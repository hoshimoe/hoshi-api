// Package tidbit implements the upgraded multi-language fun-fact / trivia API module.
package tidbit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/hoshimoe/hoshi-api/internal/config"
	"github.com/hoshimoe/hoshi-api/internal/httpkit"
	"github.com/hoshimoe/hoshi-api/internal/module"
	"github.com/hoshimoe/hoshi-api/internal/ratelimit"
)

const ModuleID = "tidbit"

// Config defines YAML configuration for modules.tidbit.
type Config struct {
	Enabled   bool             `yaml:"enabled"`
	DataFiles []string         `yaml:"data_files"`
	RateLimit ratelimit.Config `yaml:"rate_limit"`
}

// Item is a single multi-language trivia entry.
type Item struct {
	ID       string `json:"id"`
	Category string `json:"category"`
	Content  string `json:"content"`
	Source   string `json:"source,omitempty"`
	Lang     string `json:"lang"`
}

// Module implements module.Module for multilingual tidbits.
type Module struct {
	deps    module.RuntimeDeps
	mu      sync.RWMutex
	items   []Item
	limiter *ratelimit.Limiter
}

// New constructs an uninitialized tidbit Module.
func New() *Module { return &Module{} }

func (m *Module) ID() string { return ModuleID }

func (m *Module) Describe() module.Descriptor {
	langOpts, catOpts := m.dynamicOptions()
	return module.Descriptor{
		ID:          ModuleID,
		Version:     "1.0.0",
		Category:    "content",
		MountPrefix: "/tidbit",
		Title: module.LocalizedText{
			"zh-TW": "冷知識小百科",
			"zh-CN": "冷知识小百科",
			"en":    "Trivia & Tidbits",
			"ja":    "豆知識・トリビア",
		},
		Summary: module.LocalizedText{
			"zh-TW": "涵蓋科學、生活、金融、編程與心理學的四語冷知識庫，支援隨機抽取與關鍵字搜尋。",
			"zh-CN": "涵盖科学、生活、金融、编程与心理学的四语冷知识库，支持随机抽取与关键词搜索。",
			"en":    "Multilingual curated facts across science, tech, psychology, and finance with random picks and search.",
			"ja":    "科学・プログラミング・心理学・金融などを網羅した4言語トリビアライブラリ。",
		},
		Endpoints: []module.EndpointSpec{
			{
				ID:      "tidbit_random",
				Method:  http.MethodGet,
				Path:    "/tidbit/random",
				Preview: "tidbit",
				Title: module.LocalizedText{
					"zh-TW": "隨機冷知識", "zh-CN": "随机冷知识", "en": "Random Tidbit", "ja": "ランダム豆知識",
				},
				Description: module.LocalizedText{
					"zh-TW": "依語言與領域隨機回傳一則或多則精選冷知識。",
					"zh-CN": "按语言与领域随机返回一则或多则精选冷知识。",
					"en":    "Return one or more random facts filtered by language and category.",
					"ja":    "言語とカテゴリを指定してランダムに豆知識を取得します。",
				},
				Params: []module.ParamSpec{
					{
						Name:    "lang",
						In:      "query",
						Type:    "select",
						Default: "zh-TW",
						Label: module.LocalizedText{
							"zh-TW": "語言", "zh-CN": "语言", "en": "Language", "ja": "言語",
						},
						Options: langOpts,
					},
					{
						Name: "category",
						In:   "query",
						Type: "select",
						Label: module.LocalizedText{
							"zh-TW": "分類", "zh-CN": "分类", "en": "Category", "ja": "カテゴリ",
						},
						Options: catOpts,
					},
					{
						Name:    "count",
						In:      "query",
						Type:    "number",
						Default: 1,
						Min:     module.IntPtr(1),
						Max:     module.IntPtr(10),
						Label: module.LocalizedText{
							"zh-TW": "筆數 (1-10)", "zh-CN": "条数 (1-10)", "en": "Count (1-10)", "ja": "件数 (1-10)",
						},
					},
				},
			},
			{
				ID:      "tidbit_items",
				Method:  http.MethodGet,
				Path:    "/tidbit/items",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "搜尋與瀏覽", "zh-CN": "搜索与浏览", "en": "Search & Browse", "ja": "検索・一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "依語言、分類或關鍵字搜尋並分頁瀏覽收錄內容。",
					"zh-CN": "按语言、分类或关键词搜索并分页浏览收录内容。",
					"en":    "Filter and browse tidbits by language, category, or search keyword.",
					"ja":    "言語・カテゴリ・キーワードで豆知識を検索・閲覧します。",
				},
				Params: []module.ParamSpec{
					{Name: "lang", In: "query", Type: "select", Label: module.LocalizedText{"zh-TW": "語言", "zh-CN": "语言", "en": "Language", "ja": "言語"}, Options: langOpts},
					{Name: "category", In: "query", Type: "select", Label: module.LocalizedText{"zh-TW": "分類", "zh-CN": "分类", "en": "Category", "ja": "カテゴリ"}, Options: catOpts},
					{Name: "q", In: "query", Type: "string", Placeholder: "keyword", Label: module.LocalizedText{"zh-TW": "關鍵字", "zh-CN": "关键词", "en": "Keyword", "ja": "キーワード"}},
					{Name: "limit", In: "query", Type: "number", Default: 20, Min: module.IntPtr(1), Max: module.IntPtr(100), Label: module.LocalizedText{"zh-TW": "每頁筆數", "zh-CN": "每页条数", "en": "Limit", "ja": "件数"}},
				},
			},
			{
				ID:      "tidbit_languages",
				Method:  http.MethodGet,
				Path:    "/tidbit/languages",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "支援語系", "zh-CN": "支持语系", "en": "Languages", "ja": "対応言語",
				},
				Description: module.LocalizedText{
					"zh-TW": "回傳所有可用語系與對應筆數。", "zh-CN": "返回所有可用语系与对应条数。",
					"en": "List supported languages and item counts.", "ja": "対応言語と件数一覧を返します。",
				},
			},
			{
				ID:      "tidbit_categories",
				Method:  http.MethodGet,
				Path:    "/tidbit/categories",
				Preview: "json",
				Title: module.LocalizedText{
					"zh-TW": "分類清單", "zh-CN": "分类清单", "en": "Categories", "ja": "カテゴリ一覧",
				},
				Description: module.LocalizedText{
					"zh-TW": "回傳各領域分類與條目數（可選按語系過濾）。", "zh-CN": "返回各领域分类与条目数（可选按语系过滤）。",
					"en": "List categories and counts, optionally filtered by lang.", "ja": "カテゴリ別件数を返します。",
				},
				Params: []module.ParamSpec{
					{Name: "lang", In: "query", Type: "select", Label: module.LocalizedText{"zh-TW": "語言", "zh-CN": "语言", "en": "Language", "ja": "言語"}, Options: langOpts},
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
	var loaded []Item
	seen := make(map[string]struct{})
	for _, f := range cfg.DataFiles {
		resolved := config.ResolvePath(m.deps.BaseDir, f)
		raw, err := os.ReadFile(resolved)
		if err != nil {
			return fmt.Errorf("read tidbit file %s: %w", f, err)
		}
		var batch []Item
		if err := json.Unmarshal(raw, &batch); err != nil {
			return fmt.Errorf("parse tidbit file %s: %w", f, err)
		}
		for _, it := range batch {
			it.Category = strings.TrimSpace(it.Category)
			it.Content = strings.TrimSpace(it.Content)
			it.Source = strings.TrimSpace(it.Source)
			it.Lang = strings.TrimSpace(it.Lang)
			if it.Content == "" {
				continue
			}
			if it.ID == "" {
				it.ID = computeID(it.Lang, it.Category, it.Content)
			}
			if _, dup := seen[it.ID]; dup {
				continue
			}
			seen[it.ID] = struct{}{}
			loaded = append(loaded, it)
		}
	}

	sort.Slice(loaded, func(i, j int) bool {
		if loaded[i].Lang != loaded[j].Lang {
			return loaded[i].Lang < loaded[j].Lang
		}
		if loaded[i].Category != loaded[j].Category {
			return loaded[i].Category < loaded[j].Category
		}
		return loaded[i].ID < loaded[j].ID
	})

	lim := ratelimit.New(cfg.RateLimit)
	m.mu.Lock()
	oldLim := m.limiter
	m.items = loaded
	m.limiter = lim
	m.mu.Unlock()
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
	sub.HandleFunc(http.MethodGet, "/tidbit/random", m.handleRandom)
	sub.HandleFunc(http.MethodGet, "/tidbit/items", m.handleItems)
	sub.HandleFunc(http.MethodGet, "/tidbit/categories", m.handleCategories)
	sub.HandleFunc(http.MethodGet, "/tidbit/languages", m.handleLanguages)
}

func (m *Module) Health(_ context.Context) module.HealthReport {
	items := m.snapshot()
	status := "ok"
	if len(items) == 0 {
		status = "degraded"
	}
	langs := make(map[string]int)
	for _, it := range items {
		langs[it.Lang]++
	}
	return module.HealthReport{
		Status:  status,
		Summary: "multilingual trivia catalog",
		Details: map[string]any{
			"total_items": len(items),
			"languages":   langs,
		},
	}
}

func (m *Module) Close(_ context.Context) error {
	m.mu.Lock()
	lim := m.limiter
	m.limiter = nil
	m.mu.Unlock()
	if lim != nil {
		lim.Stop()
	}
	return nil
}

func (m *Module) snapshot() []Item {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.items
}

var tidbitLangLabels = map[string]module.LocalizedText{
	"zh-TW": {"zh-TW": "繁體中文", "zh-CN": "繁体中文", "en": "Traditional Chinese", "ja": "繁体字中国語"},
	"zh-CN": {"zh-TW": "簡體中文", "zh-CN": "简体中文", "en": "Simplified Chinese", "ja": "簡体字中国語"},
	"en":    {"zh-TW": "English", "zh-CN": "English", "en": "English", "ja": "英語"},
	"ja":    {"zh-TW": "日本語", "zh-CN": "日本語", "en": "Japanese", "ja": "日本語"},
}

var tidbitLangOrder = []string{"zh-TW", "zh-CN", "en", "ja"}

var tidbitCategoryLabels = map[string]module.LocalizedText{
	"科學":  {"zh-TW": "科學", "zh-CN": "科学", "en": "Science", "ja": "科学"},
	"生活":  {"zh-TW": "生活", "zh-CN": "生活", "en": "Daily Life", "ja": "生活"},
	"編程":  {"zh-TW": "編程", "zh-CN": "编程", "en": "Programming", "ja": "プログラミング"},
	"心理學": {"zh-TW": "心理學", "zh-CN": "心理学", "en": "Psychology", "ja": "心理学"},
	"金融":  {"zh-TW": "金融", "zh-CN": "金融", "en": "Finance", "ja": "金融"},
}

func (m *Module) dynamicOptions() (langs []module.ParamOption, cats []module.ParamOption) {
	langs = []module.ParamOption{
		{
			Value: "",
			Label: module.LocalizedText{
				"zh-TW": "全部語言",
				"zh-CN": "全部语言",
				"en":    "All Languages",
				"ja":    "すべての言語",
			},
		},
	}
	cats = []module.ParamOption{
		{
			Value: "",
			Label: module.LocalizedText{
				"zh-TW": "全部分類",
				"zh-CN": "全部分类",
				"en":    "All Categories",
				"ja":    "すべてのカテゴリ",
			},
		},
	}

	items := m.snapshot()
	if len(items) == 0 {
		for _, code := range tidbitLangOrder {
			langs = append(langs, module.ParamOption{Value: code, Label: tidbitLangLabels[code]})
		}
		return langs, cats
	}

	langCounts := make(map[string]int)
	catCounts := make(map[string]int)
	for _, it := range items {
		if it.Lang != "" {
			langCounts[it.Lang]++
		}
		if it.Category != "" {
			catCounts[it.Category]++
		}
	}

	seenLang := make(map[string]bool, len(langCounts))
	for _, code := range tidbitLangOrder {
		if cnt, ok := langCounts[code]; ok {
			langs = append(langs, module.ParamOption{
				Value: code,
				Label: tidbitLangLabels[code],
				Count: cnt,
			})
			seenLang[code] = true
		}
	}
	var extraLangs []string
	for code := range langCounts {
		if !seenLang[code] {
			extraLangs = append(extraLangs, code)
		}
	}
	sort.Strings(extraLangs)
	for _, code := range extraLangs {
		langs = append(langs, module.ParamOption{
			Value: code,
			Label: tidbitLangLabels[code],
			Count: langCounts[code],
		})
	}

	var catNames []string
	for name := range catCounts {
		catNames = append(catNames, name)
	}
	sort.Strings(catNames)
	for _, name := range catNames {
		cats = append(cats, module.ParamOption{
			Value: name,
			Label: tidbitCategoryLabels[name],
			Count: catCounts[name],
		})
	}
	return langs, cats
}

func (m *Module) filter(langs, categories []string, query string) []Item {
	all := m.snapshot()
	langSet := lowerSet(langs)
	catSet := lowerSet(categories)
	q := strings.ToLower(strings.TrimSpace(query))

	out := make([]Item, 0, len(all))
	for _, it := range all {
		if len(langSet) > 0 {
			if _, ok := langSet[strings.ToLower(it.Lang)]; !ok {
				continue
			}
		}
		if len(catSet) > 0 {
			if _, ok := catSet[strings.ToLower(it.Category)]; !ok {
				continue
			}
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(it.Content+" "+it.Category+" "+it.Source), q) {
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

func (m *Module) handleRandom(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	langs := httpkit.SplitCSV(q.Get("lang"))
	categories := httpkit.SplitCSV(q.Get("category"))
	count, err := httpkit.ParseBoundedInt(q.Get("count"), 1, 1, 10)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid count: "+err.Error(), false, nil)
		return
	}

	pool := m.filter(langs, categories, "")
	if len(pool) == 0 {
		httpkit.WriteError(w, r, http.StatusNotFound, "not_found", "no tidbits matched the requested filter", false, nil)
		return
	}

	if count == 1 {
		chosen := pool[rand.IntN(len(pool))]
		m.record(chosen)
		httpkit.WriteJSON(w, http.StatusOK, map[string]any{"item": chosen})
		return
	}

	if count > len(pool) {
		count = len(pool)
	}
	perm := rand.Perm(len(pool))
	selected := make([]Item, 0, count)
	for i := 0; i < count; i++ {
		it := pool[perm[i]]
		m.record(it)
		selected = append(selected, it)
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"items": selected,
		"count": len(selected),
	})
}

type listCursor struct {
	AfterID string `json:"after_id"`
}

func (m *Module) handleItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := httpkit.ParseBoundedInt(q.Get("limit"), 20, 1, 100)
	if err != nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_parameter", "invalid limit: "+err.Error(), false, nil)
		return
	}

	var cur listCursor
	if raw := strings.TrimSpace(q.Get("cursor")); raw != "" {
		if err := httpkit.DecodeCursor(raw, &cur); err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, "invalid_cursor", err.Error(), false, nil)
			return
		}
	}

	filtered := m.filter(httpkit.SplitCSV(q.Get("lang")), httpkit.SplitCSV(q.Get("category")), q.Get("q"))
	start := 0
	if cur.AfterID != "" {
		found := false
		for i, it := range filtered {
			if it.ID == cur.AfterID {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			start = len(filtered)
		}
	}
	end := start + limit
	if end > len(filtered) {
		end = len(filtered)
	}
	page := filtered[start:end]
	nextCursor := ""
	if end < len(filtered) && len(page) > 0 {
		nextCursor, _ = httpkit.EncodeCursor(listCursor{AfterID: page[len(page)-1].ID})
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"items":       page,
		"next_cursor": nextCursor,
		"total":       len(filtered),
	})
}

func (m *Module) handleCategories(w http.ResponseWriter, r *http.Request) {
	items := m.filter(httpkit.SplitCSV(r.URL.Query().Get("lang")), nil, "")
	counts := make(map[string]int)
	for _, it := range items {
		counts[it.Category]++
	}
	type catEntry struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	out := make([]catEntry, 0, len(counts))
	for k, v := range counts {
		out = append(out, catEntry{Name: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"categories": out,
		"total":      len(items),
	})
}

func (m *Module) handleLanguages(w http.ResponseWriter, _ *http.Request) {
	items := m.snapshot()
	counts := make(map[string]int)
	for _, it := range items {
		counts[it.Lang]++
	}
	type langEntry struct {
		Code  string `json:"code"`
		Count int    `json:"count"`
	}
	out := make([]langEntry, 0, len(counts))
	for k, v := range counts {
		out = append(out, langEntry{Code: k, Count: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		"languages": out,
		"total":     len(items),
	})
}

func (m *Module) record(it Item) {
	if m.deps.Stats == nil {
		return
	}
	label := it.Content
	runes := []rune(label)
	if len(runes) > 48 {
		label = string(runes[:48]) + "…"
	}
	m.deps.Stats.Record(module.StatsEvent{
		Module:   ModuleID,
		Category: it.Category,
		Label:    label,
	})
}

func computeID(lang, cat, content string) string {
	sum := sha256.Sum256([]byte(lang + "\x00" + cat + "\x00" + content))
	return hex.EncodeToString(sum[:6])
}

func lowerSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(values))
	for _, v := range values {
		if s := strings.ToLower(strings.TrimSpace(v)); s != "" {
			set[s] = struct{}{}
		}
	}
	return set
}
