package media

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ConvertLegacyImages converts a NekoApi image manifest (with full URLs) into
// a source-independent v1 catalog by stripping stripPrefix from each path.
func ConvertLegacyImages(inFile, outFile, stripPrefix string) (int, error) {
	raw, err := os.ReadFile(inFile)
	if err != nil {
		return 0, err
	}
	var legacy []struct {
		Category string `json:"category"`
		Name     string `json:"name"`
		Path     string `json:"path"`
		Size     int64  `json:"size"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return 0, fmt.Errorf("parse legacy images JSON: %w", err)
	}

	out := make([]CatalogItem, 0, len(legacy))
	seen := make(map[string]struct{}, len(legacy))
	for _, it := range legacy {
		rel := extractRelPath(it.Path, stripPrefix, it.Category, it.Name)
		if rel == "" {
			continue
		}
		id := ComputeItemID(it.Category, rel)
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, CatalogItem{
			ID:       id,
			Category: strings.TrimSpace(it.Category),
			Name:     strings.TrimSpace(it.Name),
			RelPath:  rel,
			Size:     it.Size,
		})
	}
	return len(out), writeCatalogJSON(outFile, out)
}

// ConvertLegacyMusic converts a NekoApi music manifest (map[artist][]track or array)
// into a source-independent v1 catalog.
func ConvertLegacyMusic(inFile, outFile, stripPrefix string) (int, error) {
	raw, err := os.ReadFile(inFile)
	if err != nil {
		return 0, err
	}
	type rawTrack struct {
		Album       string `json:"album"`
		DurationSec int    `json:"duration_sec"`
		Path        string `json:"path"`
		Size        int64  `json:"size"`
		Title       string `json:"title"`
		Name        string `json:"name"`
	}

	var byArtist map[string][]rawTrack
	if err := json.Unmarshal(raw, &byArtist); err != nil || len(byArtist) == 0 {
		return 0, fmt.Errorf("parse legacy music JSON: expected artist map")
	}

	artists := make([]string, 0, len(byArtist))
	for a := range byArtist {
		artists = append(artists, a)
	}
	sort.Strings(artists)

	out := make([]CatalogItem, 0)
	seen := make(map[string]struct{})
	for _, artist := range artists {
		for _, t := range byArtist[artist] {
			title := strings.TrimSpace(t.Title)
			if title == "" {
				title = strings.TrimSpace(t.Name)
			}
			rel := extractRelPath(t.Path, stripPrefix, "", filepath.Base(t.Path))
			if rel == "" {
				continue
			}
			id := ComputeItemID(artist, rel)
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, CatalogItem{
				ID:          id,
				Category:    strings.TrimSpace(artist),
				Name:        title,
				RelPath:     rel,
				Size:        t.Size,
				Album:       strings.TrimSpace(t.Album),
				DurationSec: t.DurationSec,
			})
		}
	}
	return len(out), writeCatalogJSON(outFile, out)
}

// ScanLocalDir builds a v1 catalog JSON directly from a local media directory.
// Top-level subdirectory names become the item's Category (or "default" if at root).
func ScanLocalDir(rootDir, outFile string, allowedExts []string) (int, error) {
	extSet := makeExtSet(allowedExts)
	var out []CatalogItem
	err := filepath.WalkDir(rootDir, func(fullPath string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(rootDir, fullPath)
		if err != nil {
			return err
		}
		relSlash := cleanRelPath(filepath.ToSlash(rel))
		if relSlash == "" || !allowExt(relSlash, extSet) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		category := "default"
		if idx := strings.Index(relSlash, "/"); idx > 0 {
			category = relSlash[:idx]
		}
		name := filepath.Base(relSlash)
		out = append(out, CatalogItem{
			ID:       ComputeItemID(category, relSlash),
			Category: category,
			Name:     name,
			RelPath:  relSlash,
			Size:     info.Size(),
		})
		return nil
	})
	if err != nil {
		return 0, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RelPath < out[j].RelPath })
	return len(out), writeCatalogJSON(outFile, out)
}

func extractRelPath(rawPath, stripPrefix, fallbackCategory, fallbackName string) string {
	s := strings.TrimSpace(rawPath)
	if stripPrefix != "" && strings.HasPrefix(s, stripPrefix) {
		return cleanRelPath(strings.TrimPrefix(s, stripPrefix))
	}
	if u, err := url.Parse(s); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		p := strings.TrimLeft(u.Path, "/")
		if decoded, err := url.PathUnescape(p); err == nil {
			p = decoded
		}
		for _, prefix := range []string{"image/", "music/"} {
			if idx := strings.Index(p, prefix); idx >= 0 {
				return cleanRelPath(p[idx+len(prefix):])
			}
		}
		return cleanRelPath(p)
	}
	if clean := cleanRelPath(s); clean != "" {
		return clean
	}
	if fallbackCategory != "" && fallbackName != "" {
		return cleanRelPath(fallbackCategory + "/" + fallbackName)
	}
	return cleanRelPath(fallbackName)
}

func writeCatalogJSON(outFile string, items []CatalogItem) error {
	if dir := filepath.Dir(outFile); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(items, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(outFile, data, 0o644)
}
