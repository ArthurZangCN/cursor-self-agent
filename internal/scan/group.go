package scan

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// CodeWorkspace is a multi-root workspace file and the project folders it contains.
type CodeWorkspace struct {
	ID      string
	Name    string
	Path    string
	Members map[string]struct{}
}

// LoadCodeWorkspaces finds *.code-workspace files next to known project directories
// and one level above them.
func LoadCodeWorkspaces(projects []Workspace) []CodeWorkspace {
	seenDir := map[string]struct{}{}
	var files []string
	seenFile := map[string]struct{}{}
	for _, project := range projects {
		if project.Path == "" {
			continue
		}
		dir := project.Path
		if st, err := os.Stat(dir); err == nil && !st.IsDir() {
			dir = filepath.Dir(dir)
		}
		for _, candidate := range []string{dir, filepath.Dir(dir)} {
			if candidate == "" || candidate == "." || candidate == string(filepath.Separator) {
				continue
			}
			if _, ok := seenDir[candidate]; ok {
				continue
			}
			seenDir[candidate] = struct{}{}
			entries, err := os.ReadDir(candidate)
			if err != nil {
				continue
			}
			for _, ent := range entries {
				if ent.IsDir() || !strings.Contains(ent.Name(), ".code-workspace") {
					continue
				}
				file := filepath.Join(candidate, ent.Name())
				if _, ok := seenFile[file]; ok {
					continue
				}
				seenFile[file] = struct{}{}
				files = append(files, file)
			}
		}
	}
	var out []CodeWorkspace
	taken := map[string]struct{}{}
	for _, file := range files {
		ws, ok := readCodeWorkspace(file)
		if !ok {
			continue
		}
		kept := map[string]struct{}{}
		for member := range ws.Members {
			if _, ok := taken[member]; ok {
				continue
			}
			taken[member] = struct{}{}
			kept[member] = struct{}{}
		}
		if len(kept) == 0 {
			continue
		}
		ws.Members = kept
		out = append(out, ws)
	}
	return out
}

func readCodeWorkspace(file string) (CodeWorkspace, bool) {
	var doc struct {
		Folders []struct {
			Path string `json:"path"`
		} `json:"folders"`
	}
	raw, err := os.ReadFile(file)
	if err != nil || json.Unmarshal(raw, &doc) != nil || len(doc.Folders) == 0 {
		return CodeWorkspace{}, false
	}
	base := filepath.Dir(file)
	members := map[string]struct{}{}
	for _, folder := range doc.Folders {
		path := folder.Path
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		members[Slug(filepath.Clean(path))] = struct{}{}
	}
	if len(members) == 0 {
		return CodeWorkspace{}, false
	}
	return CodeWorkspace{
		ID:      Slug(file),
		Name:    workspaceDisplayName(file),
		Path:    base,
		Members: members,
	}, true
}

func workspaceDisplayName(file string) string {
	name := filepath.Base(file)
	for strings.HasSuffix(name, ".code-workspace") {
		name = strings.TrimSuffix(name, ".code-workspace")
	}
	if name == "" {
		return filepath.Base(file)
	}
	return name
}
