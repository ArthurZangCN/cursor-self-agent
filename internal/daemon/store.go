package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// StoreMeta is the daemon metadata for one session store.
type StoreMeta struct {
	ID             string
	Title          string
	WorkspacePaths []string
	Archived       bool
	UpdatedAtMs    int64
	Dir            string
	ModTime        time.Time
}

// ListStores reads session metadata from the local and Windows daemon stores.
func ListStores() []StoreMeta {
	seen := map[string]struct{}{}
	var out []StoreMeta
	for _, root := range SessionRoots() {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			id := ent.Name()
			if _, ok := seen[id]; ok {
				continue
			}
			dir := filepath.Join(root, id)
			meta, ok := readStoreMeta(dir, id)
			if !ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, meta)
		}
	}
	return out
}

func readStoreMeta(dir, fallbackID string) (StoreMeta, bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return StoreMeta{}, false
	}
	var doc struct {
		SessionID      string   `json:"sessionId"`
		Title          string   `json:"title"`
		WorkspacePaths []string `json:"workspacePaths"`
		Archived       bool     `json:"isArchived"`
		UpdatedAtMs    int64    `json:"updatedAtMs"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return StoreMeta{}, false
	}
	id := doc.SessionID
	if id == "" {
		id = fallbackID
	}
	if _, err := os.Stat(filepath.Join(dir, "session.sqlite")); err != nil {
		return StoreMeta{}, false
	}
	return StoreMeta{
		ID:             id,
		Title:          doc.Title,
		WorkspacePaths: append([]string(nil), doc.WorkspacePaths...),
		Archived:       doc.Archived,
		UpdatedAtMs:    doc.UpdatedAtMs,
		Dir:            dir,
		ModTime:        storeDirModTime(dir),
	}, true
}

func storeDirModTime(dir string) time.Time {
	mod := time.Time{}
	for _, name := range []string{"meta.json", "session.sqlite", "session.sqlite-wal"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if info.ModTime().After(mod) {
			mod = info.ModTime()
		}
	}
	return mod
}
