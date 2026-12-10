// Package stats implements non-blocking in-memory call delta aggregation and
// SQLite WAL persistence with independent daily trend tables and batch deduplication.
package stats

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/hoshimoe/hoshi-api/internal/module"
)

// Delta represents aggregated call count increments for one (day, module, category).
type Delta struct {
	Day      string `json:"day"` // UTC YYYY-MM-DD
	Module   string `json:"module"`
	Category string `json:"category"`
	Count    int64  `json:"count"`
}

// RecentItem records one sanitized recent API invocation (never contains visitor IP).
type RecentItem struct {
	ID        int64  `json:"id,omitempty"`
	NodeID    string `json:"node_id,omitempty"`
	Module    string `json:"module"`
	Category  string `json:"category,omitempty"`
	Label     string `json:"label,omitempty"`
	RefURL    string `json:"ref_url,omitempty"`
	SizeBytes int64  `json:"size_bytes,omitempty"`
	CreatedAt string `json:"created_at"` // RFC3339 UTC
}

// RecentQuery specifies filters and keyset pagination for recent invocation lookups.
type RecentQuery struct {
	Module   string
	Category string
	Search   string
	BeforeID int64
	Limit    int
}

// RecentPage holds one paginated slice of sanitized recent API invocations.
type RecentPage struct {
	Items        []RecentItem `json:"items"`
	Total        int64        `json:"total"`
	HasMore      bool         `json:"has_more"`
	NextBeforeID int64        `json:"next_before_id,omitempty"`
}

// NodeHeartbeat reports sanitized runtime telemetry from a node.
type NodeHeartbeat struct {
	NodeID  string   `json:"node_id"`
	Role    string   `json:"role"`
	Version string   `json:"version"`
	Modules []string `json:"modules,omitempty"`
	Status  string   `json:"status"`
	SentAt  string   `json:"sent_at"`
}

// Batch is an idempotent sync unit flushed from an Aggregator or Edge node.
type Batch struct {
	BatchID   string        `json:"batch_id"`
	NodeID    string        `json:"node_id"`
	Deltas    []Delta       `json:"deltas,omitempty"`
	Recent    []RecentItem  `json:"recent,omitempty"`
	Heartbeat NodeHeartbeat `json:"heartbeat"`
}

// DailyPoint summarizes total and per-module volume for a single UTC day.
type DailyPoint struct {
	Day      string           `json:"day"`
	Total    int64            `json:"total"`
	ByModule map[string]int64 `json:"by_module"`
}

// Snapshot is the public statistics payload returned by /api/v1/stats.
type Snapshot struct {
	GeneratedAt     string                      `json:"generated_at"`
	TotalCalls      int64                       `json:"total_calls"`
	TodayCalls      int64                       `json:"today_calls"`
	Global          map[string]int64            `json:"global"`
	ByCategory      map[string]map[string]int64 `json:"by_category"`
	TodayGlobal     map[string]int64            `json:"today_global"`
	TodayByCategory map[string]map[string]int64 `json:"today_by_category"`
	DailyTrend      []DailyPoint                `json:"daily_trend"`
}

// ClusterSummary is the sanitized cluster state exposed via /api/v1/health.
type ClusterSummary struct {
	Mode         string `json:"mode"`
	NodesOnline  int    `json:"nodes_online"`
	NodesTotal   int    `json:"nodes_total"`
	SyncStatus   string `json:"sync_status"` // "local" | "healthy" | "degraded"
	LastSyncAt   string `json:"last_sync_at,omitempty"`
	PendingCount int    `json:"pending_batches,omitempty"`
}

// SyncSnapshot combines stats and recent items for Hub -> Edge single-request pulls.
type SyncSnapshot struct {
	Stats       Snapshot     `json:"stats"`
	Recent      []RecentItem `json:"recent"`
	NodesOnline int          `json:"nodes_online"`
	NodesTotal  int          `json:"nodes_total"`
}

type deltaKey struct {
	day      string
	module   string
	category string
}

// Aggregator buffers call counts and recent events purely in memory so HTTP
// handlers never wait on SQLite or cross-node network I/O.
type Aggregator struct {
	mu        sync.Mutex
	nodeID    string
	maxRecent int
	deltas    map[deltaKey]int64
	recent    []RecentItem
}

// NewAggregator creates an in-memory Aggregator for nodeID.
func NewAggregator(nodeID string, maxRecent int) *Aggregator {
	if maxRecent <= 0 {
		maxRecent = 256
	}
	return &Aggregator{
		nodeID:    nodeID,
		maxRecent: maxRecent,
		deltas:    make(map[deltaKey]int64),
	}
}

// Record enqueues a single module invocation without blocking.
func (a *Aggregator) Record(ev module.StatsEvent) {
	if a == nil || strings.TrimSpace(ev.Module) == "" {
		return
	}
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	label := strings.TrimSpace(ev.Label)
	if len(label) > 160 {
		label = label[:160]
	}

	a.mu.Lock()
	a.deltas[deltaKey{day: day, module: ev.Module, category: ev.Category}]++
	if len(a.recent) >= a.maxRecent {
		// Drop oldest buffered item when saturated.
		copy(a.recent, a.recent[1:])
		a.recent = a.recent[:len(a.recent)-1]
	}
	a.recent = append(a.recent, RecentItem{
		NodeID:    a.nodeID,
		Module:    ev.Module,
		Category:  ev.Category,
		Label:     label,
		RefURL:    ev.RefURL,
		SizeBytes: ev.SizeBytes,
		CreatedAt: now.Format(time.RFC3339),
	})
	a.mu.Unlock()
}

// Drain atomically swaps out accumulated deltas and recent items as an idempotent Batch.
func (a *Aggregator) Drain(hb NodeHeartbeat) (Batch, bool) {
	a.mu.Lock()
	deltasMap := a.deltas
	recent := a.recent
	if len(deltasMap) > 0 {
		a.deltas = make(map[deltaKey]int64)
	}
	if len(recent) > 0 {
		a.recent = nil
	}
	a.mu.Unlock()

	deltas := make([]Delta, 0, len(deltasMap))
	for k, cnt := range deltasMap {
		if cnt <= 0 {
			continue
		}
		deltas = append(deltas, Delta{
			Day:      k.day,
			Module:   k.module,
			Category: k.category,
			Count:    cnt,
		})
	}
	hasData := len(deltas) > 0 || len(recent) > 0
	return Batch{
		BatchID:   newBatchID(),
		NodeID:    a.nodeID,
		Deltas:    deltas,
		Recent:    recent,
		Heartbeat: hb,
	}, hasData
}

func newBatchID() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("b_%d", time.Now().UnixNano())
	}
	return "b_" + hex.EncodeToString(b[:])
}

// SQLiteStore persists aggregated stats, daily trends, recent events, and cluster nodes.
type SQLiteStore struct {
	db *sql.DB
}

// OpenSQLite opens (or creates) a WAL-mode SQLite database with single-writer serialization.
func OpenSQLite(dbPath string) (*SQLiteStore, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, errors.New("sqlite_path is required")
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create sqlite directory: %w", err)
			}
		}
	}
	dsn := dbPath
	if dsn != ":memory:" && !strings.HasPrefix(dsn, "file:") {
		dsn = "file:" + dsn
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// Single connection eliminates SQLITE_BUSY write contention in WAL mode.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := initSchema(db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLiteStore{db: db}, nil
}

func initSchema(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS api_call_stats (
			module TEXT NOT NULL,
			category TEXT NOT NULL,
			call_count INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (module, category)
		)`,
		`CREATE TABLE IF NOT EXISTS api_daily_stats (
			day_utc TEXT NOT NULL,
			module TEXT NOT NULL,
			category TEXT NOT NULL,
			call_count INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (day_utc, module, category)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_api_daily_day ON api_daily_stats(day_utc)`,
		`CREATE TABLE IF NOT EXISTS api_recent (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			node_id TEXT NOT NULL DEFAULT '',
			module TEXT NOT NULL,
			category TEXT NOT NULL DEFAULT '',
			label TEXT NOT NULL DEFAULT '',
			ref_url TEXT NOT NULL DEFAULT '',
			size_bytes INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_api_recent_module_id ON api_recent(module, id DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_api_recent_created ON api_recent(created_at)`,
		`CREATE TABLE IF NOT EXISTS sync_batches (
			batch_id TEXT PRIMARY KEY,
			node_id TEXT NOT NULL,
			applied_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS cluster_nodes (
			node_id TEXT PRIMARY KEY,
			role TEXT NOT NULL,
			version TEXT NOT NULL DEFAULT '',
			modules_json TEXT NOT NULL DEFAULT '[]',
			status TEXT NOT NULL DEFAULT 'ok',
			last_seen_at TEXT NOT NULL
		)`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("init sqlite schema: %w", err)
		}
	}
	return nil
}

// Close closes the underlying SQLite connection.
func (s *SQLiteStore) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// ApplyBatch atomically applies an idempotent stats batch and records the node heartbeat.
// Returns duplicate=true if batch.BatchID was already processed.
func (s *SQLiteStore) ApplyBatch(ctx context.Context, b Batch) (duplicate bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	nowStr := time.Now().UTC().Format(time.RFC3339)

	// Always refresh node heartbeat even if batch has no deltas or was a retry.
	if hb := b.Heartbeat; strings.TrimSpace(hb.NodeID) != "" {
		modsJSON, _ := json.Marshal(hb.Modules)
		role := hb.Role
		if role == "" {
			role = "edge"
		}
		status := hb.Status
		if status == "" {
			status = "ok"
		}
		if _, err = tx.ExecContext(ctx, `
			INSERT INTO cluster_nodes(node_id, role, version, modules_json, status, last_seen_at)
			VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(node_id) DO UPDATE SET
				role=excluded.role,
				version=excluded.version,
				modules_json=excluded.modules_json,
				status=excluded.status,
				last_seen_at=excluded.last_seen_at
		`, hb.NodeID, role, hb.Version, string(modsJSON), status, nowStr); err != nil {
			return false, err
		}
	}

	if len(b.Deltas) > 0 || len(b.Recent) > 0 {
		if b.BatchID != "" {
			res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO sync_batches(batch_id, node_id, applied_at) VALUES(?, ?, ?)`,
				b.BatchID, b.NodeID, nowStr)
			if err != nil {
				return false, err
			}
			aff, _ := res.RowsAffected()
			if aff == 0 {
				if err := tx.Commit(); err != nil {
					return false, err
				}
				return true, nil
			}
		}

		for _, d := range b.Deltas {
			if d.Count <= 0 || strings.TrimSpace(d.Module) == "" {
				continue
			}
			day := d.Day
			if day == "" {
				day = time.Now().UTC().Format("2006-01-02")
			}
			// Cumulative all-time: module total (category="") and category bucket.
			if _, err = tx.ExecContext(ctx, `
				INSERT INTO api_call_stats(module, category, call_count) VALUES(?, '', ?)
				ON CONFLICT(module, category) DO UPDATE SET call_count = call_count + excluded.call_count
			`, d.Module, d.Count); err != nil {
				return false, err
			}
			if d.Category != "" {
				if _, err = tx.ExecContext(ctx, `
					INSERT INTO api_call_stats(module, category, call_count) VALUES(?, ?, ?)
					ON CONFLICT(module, category) DO UPDATE SET call_count = call_count + excluded.call_count
				`, d.Module, d.Category, d.Count); err != nil {
					return false, err
				}
			}
			// Independent daily stats table (never affected by api_recent pruning).
			if _, err = tx.ExecContext(ctx, `
				INSERT INTO api_daily_stats(day_utc, module, category, call_count) VALUES(?, ?, ?, ?)
				ON CONFLICT(day_utc, module, category) DO UPDATE SET call_count = call_count + excluded.call_count
			`, day, d.Module, d.Category, d.Count); err != nil {
				return false, err
			}
		}

		for _, rec := range b.Recent {
			if strings.TrimSpace(rec.Module) == "" {
				continue
			}
			created := rec.CreatedAt
			if created == "" {
				created = nowStr
			}
			nodeID := rec.NodeID
			if nodeID == "" {
				nodeID = b.NodeID
			}
			if _, err = tx.ExecContext(ctx, `
				INSERT INTO api_recent(node_id, module, category, label, ref_url, size_bytes, created_at)
				VALUES(?, ?, ?, ?, ?, ?, ?)
			`, nodeID, rec.Module, rec.Category, rec.Label, rec.RefURL, rec.SizeBytes, created); err != nil {
				return false, err
			}
		}
	}

	if err = tx.Commit(); err != nil {
		return false, err
	}
	return false, nil
}

// QueryStats constructs a complete Snapshot with all-time, today, and trendDays series.
func (s *SQLiteStore) QueryStats(ctx context.Context, trendDays int) (Snapshot, error) {
	if trendDays <= 0 {
		trendDays = 14
	}
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	startDay := now.AddDate(0, 0, -(trendDays - 1)).Format("2006-01-02")

	snap := Snapshot{
		GeneratedAt:     now.Format(time.RFC3339),
		Global:          make(map[string]int64),
		ByCategory:      make(map[string]map[string]int64),
		TodayGlobal:     make(map[string]int64),
		TodayByCategory: make(map[string]map[string]int64),
	}

	// 1. All-time cumulative stats
	rows, err := s.db.QueryContext(ctx, `SELECT module, category, call_count FROM api_call_stats`)
	if err != nil {
		return Snapshot{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var mod, cat string
		var cnt int64
		if err := rows.Scan(&mod, &cat, &cnt); err != nil {
			continue
		}
		if cat == "" {
			snap.Global[mod] = cnt
			snap.TotalCalls += cnt
		} else {
			m := snap.ByCategory[mod]
			if m == nil {
				m = make(map[string]int64)
				snap.ByCategory[mod] = m
			}
			m[cat] = cnt
		}
	}

	// 2. Daily stats across the trend window (also yields exact today counts)
	dayMap := make(map[string]*DailyPoint, trendDays)
	dayOrder := make([]string, 0, trendDays)
	for i := trendDays - 1; i >= 0; i-- {
		d := now.AddDate(0, 0, -i).Format("2006-01-02")
		dayOrder = append(dayOrder, d)
		dayMap[d] = &DailyPoint{Day: d, ByModule: make(map[string]int64)}
	}

	dRows, err := s.db.QueryContext(ctx,
		`SELECT day_utc, module, category, call_count FROM api_daily_stats WHERE day_utc >= ?`, startDay)
	if err != nil {
		return Snapshot{}, err
	}
	defer dRows.Close()
	for dRows.Next() {
		var day, mod, cat string
		var cnt int64
		if err := dRows.Scan(&day, &mod, &cat, &cnt); err != nil {
			continue
		}
		if pt, ok := dayMap[day]; ok {
			pt.Total += cnt
			pt.ByModule[mod] += cnt
		}
		if day == today {
			snap.TodayCalls += cnt
			snap.TodayGlobal[mod] += cnt
			if cat != "" {
				m := snap.TodayByCategory[mod]
				if m == nil {
					m = make(map[string]int64)
					snap.TodayByCategory[mod] = m
				}
				m[cat] += cnt
			}
		}
	}

	snap.DailyTrend = make([]DailyPoint, 0, len(dayOrder))
	for _, d := range dayOrder {
		snap.DailyTrend = append(snap.DailyTrend, *dayMap[d])
	}
	return snap, nil
}

// QueryRecent returns the newest sanitized recent records.
func (s *SQLiteStore) QueryRecent(ctx context.Context, modFilter string, limit int) ([]RecentItem, error) {
	page, err := s.QueryRecentPage(ctx, RecentQuery{Module: modFilter, Limit: limit})
	if err != nil {
		return nil, err
	}
	return page.Items, nil
}

// QueryRecentPage returns a filtered, keyset-paginated slice of api_recent rows.
func (s *SQLiteStore) QueryRecentPage(ctx context.Context, q RecentQuery) (RecentPage, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}

	var conds []string
	var args []any

	mod := strings.TrimSpace(q.Module)
	if mod != "" && mod != "all" {
		conds = append(conds, "module = ?")
		args = append(args, mod)
	}
	if cat := strings.TrimSpace(q.Category); cat != "" {
		conds = append(conds, "LOWER(category) = LOWER(?)")
		args = append(args, cat)
	}
	if kw := strings.TrimSpace(q.Search); kw != "" {
		pattern := "%" + escapeLike(strings.ToLower(kw)) + "%"
		conds = append(conds, `(LOWER(label) LIKE ? ESCAPE '\' OR LOWER(category) LIKE ? ESCAPE '\' OR LOWER(ref_url) LIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern)
	}

	baseWhere := ""
	if len(conds) > 0 {
		baseWhere = " WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM api_recent"+baseWhere, args...).Scan(&total); err != nil {
		return RecentPage{}, err
	}

	pageConds := append([]string{}, conds...)
	pageArgs := append([]any{}, args...)
	if q.BeforeID > 0 {
		pageConds = append(pageConds, "id < ?")
		pageArgs = append(pageArgs, q.BeforeID)
	}
	pageWhere := ""
	if len(pageConds) > 0 {
		pageWhere = " WHERE " + strings.Join(pageConds, " AND ")
	}
	pageArgs = append(pageArgs, limit+1)

	rows, err := s.db.QueryContext(ctx,
		"SELECT id, module, category, label, ref_url, size_bytes, created_at FROM api_recent"+pageWhere+" ORDER BY id DESC LIMIT ?",
		pageArgs...)
	if err != nil {
		return RecentPage{}, err
	}
	defer rows.Close()

	out := make([]RecentItem, 0, limit+1)
	for rows.Next() {
		var item RecentItem
		if err := rows.Scan(&item.ID, &item.Module, &item.Category, &item.Label, &item.RefURL, &item.SizeBytes, &item.CreatedAt); err != nil {
			continue
		}
		out = append(out, item)
	}

	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	var nextBefore int64
	if hasMore && len(out) > 0 {
		nextBefore = out[len(out)-1].ID
	}
	return RecentPage{
		Items:        out,
		Total:        total,
		HasMore:      hasMore,
		NextBeforeID: nextBefore,
	}, nil
}

// FilterRecentSlice applies RecentQuery filtering and keyset pagination to an
// in-memory slice ordered newest-first (used as graceful Edge fallback).
func FilterRecentSlice(items []RecentItem, q RecentQuery) RecentPage {
	limit := q.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 200 {
		limit = 200
	}
	mod := strings.TrimSpace(q.Module)
	cat := strings.ToLower(strings.TrimSpace(q.Category))
	kw := strings.ToLower(strings.TrimSpace(q.Search))

	var matched []RecentItem
	for _, it := range items {
		if mod != "" && mod != "all" && it.Module != mod {
			continue
		}
		if cat != "" && strings.ToLower(it.Category) != cat {
			continue
		}
		if kw != "" {
			hay := strings.ToLower(it.Label + " " + it.Category + " " + it.RefURL)
			if !strings.Contains(hay, kw) {
				continue
			}
		}
		matched = append(matched, it)
	}

	total := int64(len(matched))
	out := make([]RecentItem, 0, limit+1)
	for _, it := range matched {
		if q.BeforeID > 0 && it.ID >= q.BeforeID {
			continue
		}
		out = append(out, it)
		if len(out) > limit {
			break
		}
	}

	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	var nextBefore int64
	if hasMore && len(out) > 0 {
		nextBefore = out[len(out)-1].ID
	}
	return RecentPage{
		Items:        out,
		Total:        total,
		HasMore:      hasMore,
		NextBeforeID: nextBefore,
	}
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// CountNodes returns online (seen within staleWindow) and total tracked cluster nodes.
func (s *SQLiteStore) CountNodes(ctx context.Context, staleWindow time.Duration) (online int, total int, err error) {
	cutoff := time.Now().UTC().Add(-staleWindow).Format(time.RFC3339)
	rows, err := s.db.QueryContext(ctx, `SELECT last_seen_at FROM cluster_nodes`)
	if err != nil {
		return 0, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var seen string
		if err := rows.Scan(&seen); err != nil {
			continue
		}
		total++
		if seen >= cutoff {
			online++
		}
	}
	return online, total, nil
}

// Cleanup prunes expired api_recent rows and old sync_batches dedup entries.
// Aggregated api_call_stats and api_daily_stats are never deleted.
func (s *SQLiteStore) Cleanup(ctx context.Context, maxRecords, retentionDays int) error {
	if retentionDays > 0 {
		cutoff := time.Now().UTC().AddDate(0, 0, -retentionDays).Format(time.RFC3339)
		if _, err := s.db.ExecContext(ctx, `DELETE FROM api_recent WHERE created_at < ?`, cutoff); err != nil {
			return err
		}
	}
	if maxRecords > 0 {
		if _, err := s.db.ExecContext(ctx, `
			DELETE FROM api_recent
			WHERE id < COALESCE((SELECT MIN(id) FROM (SELECT id FROM api_recent ORDER BY id DESC LIMIT ?)), 0)
		`, maxRecords); err != nil {
			return err
		}
	}
	batchCutoff := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sync_batches WHERE applied_at < ?`, batchCutoff); err != nil {
		return err
	}
	return nil
}

// FilterSnapshot returns a view of snap filtered to a single module (or all).
func FilterSnapshot(snap Snapshot, modFilter string) Snapshot {
	if modFilter == "" || modFilter == "all" {
		return snap
	}
	out := Snapshot{
		GeneratedAt:     snap.GeneratedAt,
		Global:          make(map[string]int64),
		ByCategory:      make(map[string]map[string]int64),
		TodayGlobal:     make(map[string]int64),
		TodayByCategory: make(map[string]map[string]int64),
		DailyTrend:      make([]DailyPoint, 0, len(snap.DailyTrend)),
	}
	if v, ok := snap.Global[modFilter]; ok {
		out.Global[modFilter] = v
		out.TotalCalls = v
	}
	if m, ok := snap.ByCategory[modFilter]; ok {
		cp := make(map[string]int64, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out.ByCategory[modFilter] = cp
	}
	if v, ok := snap.TodayGlobal[modFilter]; ok {
		out.TodayGlobal[modFilter] = v
		out.TodayCalls = v
	}
	if m, ok := snap.TodayByCategory[modFilter]; ok {
		cp := make(map[string]int64, len(m))
		for k, v := range m {
			cp[k] = v
		}
		out.TodayByCategory[modFilter] = cp
	}
	for _, pt := range snap.DailyTrend {
		cnt := pt.ByModule[modFilter]
		bm := map[string]int64{}
		if cnt > 0 {
			bm[modFilter] = cnt
		}
		out.DailyTrend = append(out.DailyTrend, DailyPoint{
			Day:      pt.Day,
			Total:    cnt,
			ByModule: bm,
		})
	}
	return out
}

// SortedModules extracts sorted module names from a Snapshot.
func SortedModules(snap Snapshot) []string {
	set := make(map[string]struct{})
	for k := range snap.Global {
		set[k] = struct{}{}
	}
	for k := range snap.TodayGlobal {
		set[k] = struct{}{}
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
