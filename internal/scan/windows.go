package scan

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// WindowsCursor is one Windows user profile Cursor keeps projects in.
type WindowsCursor struct {
	Projects string
	Sessions string
	Storage  string
	Home     string
}

// WindowsCursors finds Cursor data under mounted Windows user profiles.
// User names are discovered at runtime and are not stored in the repo.
func WindowsCursors() []WindowsCursor {
	entries, err := os.ReadDir("/mnt/c/Users")
	if err != nil {
		return nil
	}
	var out []WindowsCursor
	for _, ent := range entries {
		if !ent.IsDir() || skipWindowsUser(ent.Name()) || isDigits(ent.Name()) {
			continue
		}
		home := filepath.Join("/mnt/c/Users", ent.Name())
		projects := filepath.Join(home, ".cursor", "projects")
		if st, err := os.Stat(projects); err != nil || !st.IsDir() {
			continue
		}
		out = append(out, WindowsCursor{
			Projects: projects,
			Sessions: filepath.Join(home, ".grok", "agent-host-daemon", "sessions"),
			Storage:  filepath.Join(home, "AppData", "Roaming", "Cursor", "User", "workspaceStorage"),
			Home:     home,
		})
	}
	return out
}

func isDigits(name string) bool {
	if name == "" {
		return false
	}
	for _, ch := range name {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func skipWindowsUser(name string) bool {
	switch strings.ToLower(name) {
	case "public", "default", "default user", "all users", "defaultuser0":
		return true
	}
	return false
}

// ProjectSlug matches the Cursor project directory for a WSL or Windows path.
func ProjectSlug(path string) string {
	if slug := WindowsSlug(path); slug != "" {
		return slug
	}
	return Slug(path)
}

// MountWindowsPath maps a Windows path onto the WSL drive mount.
func MountWindowsPath(path string) string {
	drive, rest, ok := splitWindowsPath(path)
	if !ok {
		return ""
	}
	rest = strings.ReplaceAll(rest, "\\", "/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return "/mnt/" + drive
	}
	return "/mnt/" + drive + "/" + rest
}

// WindowsSlug matches Cursor's Windows ~/.cursor/projects directory name.
func WindowsSlug(path string) string {
	drive, rest, ok := splitWindowsPath(path)
	if !ok {
		return ""
	}
	rest = strings.ReplaceAll(rest, "\\", "/")
	rest = strings.Trim(rest, "/")
	slug := drive
	if rest != "" {
		slug += "-" + rest
	}
	slug = strings.ReplaceAll(slug, "/", "-")
	slug = strings.ReplaceAll(slug, ".", "-")
	return strings.ToLower(slug)
}

// ResolveWindowsPath finds a mounted Windows path whose Cursor slug matches.
// Hyphens in folder names cannot be reversed safely, so this walks the drive.
func ResolveWindowsPath(slug string) string {
	slug = strings.ToLower(strings.TrimSpace(slug))
	if len(slug) < 1 || slug[0] < 'a' || slug[0] > 'z' {
		return ""
	}
	if len(slug) > 1 && slug[1] != '-' {
		return ""
	}
	root := "/mnt/" + slug[:1]
	if WindowsSlug(root) == slug {
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			return root
		}
	}
	var found string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || found != "" {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == "Windows" || name == "Program Files" || name == "Program Files (x86)" {
				return filepath.SkipDir
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr == nil && rel != "." && strings.Count(rel, string(os.PathSeparator)) >= 4 {
				return filepath.SkipDir
			}
		}
		if WindowsSlug(path) == slug {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

func splitWindowsPath(path string) (drive, rest string, ok bool) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", "", false
	}
	if strings.HasPrefix(path, "/mnt/") && len(path) >= 6 && path[5] >= 'a' && path[5] <= 'z' && (len(path) == 6 || path[6] == '/') {
		drive = path[5:6]
		if len(path) > 6 {
			rest = path[7:]
		}
		return drive, rest, true
	}
	if len(path) >= 2 && ((path[0] >= 'a' && path[0] <= 'z') || (path[0] >= 'A' && path[0] <= 'Z')) && path[1] == ':' {
		drive = strings.ToLower(path[:1])
		rest = strings.TrimPrefix(path[2:], "\\")
		rest = strings.TrimPrefix(rest, "/")
		return drive, rest, true
	}
	return "", "", false
}

// WindowsWorkspacePaths reads local folder URIs from Cursor workspace storage.
func WindowsWorkspacePaths(storage string) []string {
	entries, err := os.ReadDir(storage)
	if err != nil {
		return nil
	}
	var out []string
	seen := map[string]struct{}{}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(storage, ent.Name(), "workspace.json"))
		if err != nil {
			continue
		}
		var doc struct {
			Folder    string `json:"folder"`
			Workspace string `json:"workspace"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		for _, uri := range []string{doc.Folder, doc.Workspace} {
			path := windowsURIPath(uri)
			if path == "" {
				continue
			}
			if _, ok := seen[path]; ok {
				continue
			}
			seen[path] = struct{}{}
			out = append(out, path)
		}
	}
	return out
}

func windowsURIPath(uri string) string {
	uri = strings.TrimSpace(uri)
	if !strings.HasPrefix(uri, "file:") {
		return ""
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		return ""
	}
	path, err := url.PathUnescape(parsed.Path)
	if err != nil {
		path = parsed.Path
	}
	path = strings.TrimPrefix(path, "/")
	drive, rest, ok := splitWindowsPath(path)
	if !ok {
		// file:///d:/demo-app arrives as d:/demo-app after trimming the slash.
		if len(path) >= 2 && path[1] == ':' {
			drive = strings.ToLower(path[:1])
			rest = strings.TrimPrefix(path[2:], "/")
			ok = true
		}
	}
	if !ok {
		return ""
	}
	rest = strings.ReplaceAll(rest, "\\", "/")
	if rest == "" {
		return "/mnt/" + drive
	}
	return "/mnt/" + drive + "/" + rest
}

// DiscoverWindows matches Windows project directories to mounted paths.
func DiscoverWindows(projectsDir, storage string, searchRoots []string) []Workspace {
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return nil
	}
	known := map[string]string{}
	for _, path := range WindowsWorkspacePaths(storage) {
		if path == "" {
			continue
		}
		if st, err := os.Stat(path); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			known[WindowsSlug(path)] = path
		}
	}
	var slugs []string
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		slug := ent.Name()
		if isDigits(slug) || slug == "empty-window" {
			continue
		}
		transcripts := filepath.Join(projectsDir, slug, "agent-transcripts")
		if st, err := os.Stat(transcripts); err != nil || !st.IsDir() {
			continue
		}
		slugs = append(slugs, slug)
	}
	missing := false
	for _, slug := range slugs {
		if known[slug] != "" {
			continue
		}
		if mount := ResolveWindowsPath(slug); mount != "" {
			known[slug] = mount
			continue
		}
		missing = true
	}
	if missing {
		for _, path := range workspaceFiles(searchRoots, 3) {
			slug := WindowsSlug(path)
			if slug == "" {
				slug = Slug(path)
			}
			if _, want := indexOf(slugs, slug); want && known[slug] == "" {
				known[slug] = path
			}
		}
	}
	out := make([]Workspace, 0, len(slugs))
	for _, slug := range slugs {
		path := known[slug]
		name := slug
		if path != "" {
			name = filepath.Base(path)
		}
		out = append(out, Workspace{ID: slug, Path: path, Name: name, Host: "windows"})
	}
	return out
}
