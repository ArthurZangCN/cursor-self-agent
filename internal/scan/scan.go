package scan

import (
	"bufio"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	runningWindow = 2 * time.Minute
	maxFileBytes  = 3 << 20
	tailBytes     = 512 << 10
	textLimit     = 24000
	toolLimit     = 2000
)

// Event is one line the phone can show.
type Event struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	At        int64  `json:"at"`
}

// Transcript is a parsed agent-transcript jsonl.
type Transcript struct {
	Title     string
	Status    string
	UpdatedAt time.Time
	Events    []Event
}

// Session is one conversation in a workspace.
type Session struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	UpdatedAt   int64  `json:"updatedAt"`
	Model       string `json:"model,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Source      string `json:"source,omitempty"`
}

// Workspace is a Cursor project the node can see.
type Workspace struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Name string `json:"name"`
	Host string `json:"host,omitempty"`
}

// Slug matches Cursor's ~/.cursor/projects directory name.
func Slug(path string) string {
	path = filepath.Clean(path)
	path = strings.TrimPrefix(path, "/")
	path = strings.ReplaceAll(path, "\\", "-")
	path = strings.ReplaceAll(path, "/", "-")
	path = strings.ReplaceAll(path, ".", "-")
	return path
}

// NaivePath turns a project slug back into an absolute path when every
// replaced character was a slash.
func NaivePath(slug string) string {
	if slug == "" {
		return ""
	}
	return "/" + strings.ReplaceAll(slug, "-", "/")
}

// ParseFile reads a transcript. Large files use a head for the title and a tail for recent events.
func ParseFile(path, sessionID string, now time.Time) (Transcript, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Transcript{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return Transcript{}, err
	}
	defer f.Close()

	var data []byte
	if info.Size() > maxFileBytes {
		head := make([]byte, 64<<10)
		n, _ := io.ReadFull(f, head)
		head = head[:n]
		tail := int64(tailBytes)
		if info.Size() < tail {
			tail = info.Size()
		}
		buf := make([]byte, tail)
		_, err = f.ReadAt(buf, info.Size()-tail)
		if err != nil && err != io.EOF {
			return Transcript{}, err
		}
		if i := strings.IndexByte(string(buf), '\n'); i >= 0 {
			buf = buf[i+1:]
		}
		data = append(append(head, '\n'), buf...)
	} else {
		data, err = io.ReadAll(f)
		if err != nil {
			return Transcript{}, err
		}
	}
	tr := ParseJSONL(data, sessionID, info.ModTime(), now)
	return tr, nil
}

// ReadEvents reads one transcript for paging. Large files use the trailing 6MB.
// Line ids stay stable when newer lines are appended.
func ReadEvents(path, sessionID string, now time.Time) ([]Event, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const historyBytes = 6 << 20
	var data []byte
	if info.Size() > historyBytes {
		if _, err = f.Seek(info.Size()-historyBytes, io.SeekStart); err != nil {
			return nil, err
		}
		data, err = io.ReadAll(f)
		if err != nil {
			return nil, err
		}
		if i := strings.IndexByte(string(data), '\n'); i >= 0 {
			data = data[i+1:]
		}
	} else {
		data, err = io.ReadAll(f)
		if err != nil {
			return nil, err
		}
	}
	return ParseJSONL(data, sessionID, info.ModTime(), now).Events, nil
}

// ParseJSONL converts transcript bytes into display events.
func ParseJSONL(data []byte, sessionID string, modTime, now time.Time) Transcript {
	tr := Transcript{Status: "idle", UpdatedAt: modTime, Title: shortID(sessionID)}
	sc := bufio.NewScanner(strings.NewReader(string(data)))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var lastKind string
	i := 0
	seenLine := map[string]int{}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		i++
		at := modTime.UnixMilli()
		id := stableLineID(line, &seenLine)
		if key, _ := raw["promptKey"].(string); key != "" {
			id = "p-" + strings.TrimPrefix(key, "agentHost:prompt:")
		}
		if raw["type"] == "turn_ended" {
			lastKind = "turn_ended"
			status, _ := raw["status"].(string)
			if status == "error" || status == "aborted" {
				text := "执行失败"
				if errText, _ := raw["error"].(string); strings.TrimSpace(errText) != "" {
					text = strings.TrimSpace(errText)
				} else if status == "aborted" {
					text = "已中止"
				}
				if ignorableTurnError(text) {
					tr.Status = "idle"
					continue
				}
				tr.Status = "error"
				tr.Events = append(tr.Events, Event{
					ID: id, SessionID: sessionID, Kind: "error",
					Text: truncate(text, textLimit), At: at,
				})
			} else {
				tr.Status = "idle"
			}
			continue
		}
		role, _ := raw["role"].(string)
		if role == "" {
			if typ, _ := raw["type"].(string); typ == "user" || typ == "assistant" || typ == "tool" {
				role = typ
			}
		}
		msg, _ := raw["message"].(map[string]any)
		content := any(nil)
		if msg != nil {
			content = msg["content"]
		}
		if content == nil {
			content = raw["content"]
		}
		blocks := contentBlocks(content)
		switch role {
		case "user":
			lastKind = "user"
			var texts []string
			for _, block := range blocks {
				if block.kind == "text" && block.text != "" {
					texts = append(texts, block.text)
				}
			}
			text := strings.TrimSpace(strings.Join(texts, "\n"))
			if text == "" {
				continue
			}
			visible := VisibleText(text)
			if visible == "" {
				continue
			}
			if tr.Title == shortID(sessionID) {
				tr.Title = truncate(oneLine(visible), 80)
			}
			tr.Events = append(tr.Events, Event{
				ID: id, SessionID: sessionID, Kind: "user", Text: truncate(visible, textLimit), At: at,
			})
		case "tool":
			// Daemon stores each tool result as its own role. The call itself is
			// already on the assistant turn. Showing the result fills the phone
			// page with raw output and pushes the question off the first screen.
			lastKind = "tool"
			continue
		case "assistant":
			lastKind = "assistant"
			n := 0
			for _, block := range blocks {
				switch block.kind {
				case "thought":
					if block.text == "" {
						continue
					}
					tr.Events = append(tr.Events, Event{
						ID: id + "t" + itoa(n), SessionID: sessionID, Kind: "thought", Text: truncate(block.text, textLimit), At: at,
					})
					n++
				case "text":
					text := DisplayText(block.text)
					if text == "" {
						continue
					}
					tr.Events = append(tr.Events, Event{
						ID: id + "a" + itoa(n), SessionID: sessionID, Kind: "assistant", Text: truncate(text, textLimit), At: at,
					})
					n++
				case "tool":
					if block.text == "" {
						continue
					}
					tr.Events = append(tr.Events, Event{
						ID: id + "u" + itoa(n), SessionID: sessionID, Kind: "tool", Text: truncate(block.text, textLimit), At: at,
					})
					n++
				}
			}
		}
	}
	if lastKind == "user" && now.Sub(modTime) < runningWindow {
		tr.Status = "running"
	}
	if tr.Title == "" {
		tr.Title = shortID(sessionID)
	}
	return tr
}

// ListSessions returns conversations stored under one project slug.
func ListSessions(projectsDir, slug string, now time.Time) []Session {
	root := filepath.Join(projectsDir, slug, "agent-transcripts")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := make([]Session, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		id := ent.Name()
		path := filepath.Join(root, id, id+".jsonl")
		tr, err := ParseFile(path, id, now)
		if err != nil {
			continue
		}
		out = append(out, Session{
			ID:          id,
			WorkspaceID: slug,
			Title:       tr.Title,
			Status:      tr.Status,
			UpdatedAt:   tr.UpdatedAt.UnixMilli(),
			Source:      "ide",
		})
	}
	return out
}

// Discover matches project directories to filesystem paths.
func Discover(projectsDir string, extra, searchRoots []string) []Workspace {
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return nil
	}
	known := map[string]string{}
	for _, path := range extra {
		if path == "" {
			continue
		}
		if st, err := os.Stat(path); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			known[Slug(path)] = path
		}
	}
	var slugs []string
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		slug := ent.Name()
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
		naive := NaivePath(slug)
		if st, err := os.Stat(naive); err == nil && (st.IsDir() || st.Mode().IsRegular()) {
			known[slug] = naive
			continue
		}
		missing = true
	}
	if missing {
		for _, path := range workspaceFiles(searchRoots, 3) {
			slug := Slug(path)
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
		out = append(out, Workspace{ID: slug, Path: path, Name: name})
	}
	return out
}

// TerminalCWDs reads cwd lines from Cursor terminal metadata files.
func TerminalCWDs(projectsDir string) []string {
	var out []string
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		return nil
	}
	for _, ent := range entries {
		dir := filepath.Join(projectsDir, ent.Name(), "terminals")
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range files {
			path := filepath.Join(dir, f.Name())
			fh, err := os.Open(path)
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(fh)
			for i := 0; i < 12 && sc.Scan(); i++ {
				line := sc.Text()
				if strings.HasPrefix(line, "cwd:") {
					cwd := strings.Trim(strings.TrimPrefix(line, "cwd:"), " \"")
					if cwd != "" {
						out = append(out, cwd)
					}
					break
				}
			}
			fh.Close()
		}
	}
	return out
}

type contentBlock struct {
	kind string
	text string
}

func contentBlocks(content any) []contentBlock {
	switch c := content.(type) {
	case string:
		if strings.TrimSpace(c) != "" {
			return []contentBlock{{kind: "text", text: c}}
		}
	case []any:
		var out []contentBlock
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch m["type"] {
			case "text":
				if s, ok := m["text"].(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, contentBlock{kind: "text", text: s})
				}
			case "thinking", "thought", "reasoning":
				text, _ := m["thinking"].(string)
				if strings.TrimSpace(text) == "" {
					text, _ = m["text"].(string)
				}
				if strings.TrimSpace(text) != "" {
					out = append(out, contentBlock{kind: "thought", text: text})
				}
			case "tool_use", "tool_call", "tool-call":
				if tool := formatTool(m); tool != "" {
					out = append(out, contentBlock{kind: "tool", text: tool})
				}
			case "tool_result", "tool-result":
				if text := toolResultText(m); text != "" {
					out = append(out, contentBlock{kind: "tool", text: text})
				}
			}
		}
		return out
	}
	return nil
}

func contentParts(content any) (texts, tools []string) {
	for _, block := range contentBlocks(content) {
		switch block.kind {
		case "text", "thought":
			texts = append(texts, block.text)
		case "tool":
			tools = append(tools, block.text)
		}
	}
	return texts, tools
}

func toolResultText(m map[string]any) string {
	name, _ := m["name"].(string)
	if name == "" {
		name, _ = m["toolName"].(string)
	}
	body := ""
	switch c := m["content"].(type) {
	case string:
		body = c
	default:
		texts, _ := contentParts(c)
		body = strings.Join(texts, "\n")
	}
	if strings.TrimSpace(body) == "" {
		if s, ok := m["result"].(string); ok {
			body = s
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	if name == "" {
		return truncate(body, toolLimit)
	}
	return strings.TrimSpace(name + "\n" + truncate(body, toolLimit))
}

func formatTool(m map[string]any) string {
	name, _ := m["name"].(string)
	if name == "" {
		name, _ = m["tool"].(string)
	}
	if name == "" {
		name, _ = m["toolName"].(string)
	}
	if name == "" {
		name = "tool"
	}
	detail := compact(m["input"])
	if detail == "" {
		detail = compact(m["args"])
	}
	if detail == "" {
		return name
	}
	return name + "\n" + detail
}

func compact(v any) string {
	if v == nil {
		return ""
	}
	m, ok := v.(map[string]any)
	if !ok {
		b, err := json.Marshal(v)
		if err != nil || string(b) == "null" {
			return ""
		}
		return truncate(string(b), toolLimit)
	}
	keys := []string{"command", "path", "file_path", "target_file", "pattern", "query", "url", "glob", "description"}
	var parts []string
	for _, key := range keys {
		if s, ok := m[key].(string); ok && s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		b, _ := json.Marshal(m)
		return truncate(string(b), toolLimit)
	}
	return truncate(strings.Join(parts, "\n"), toolLimit)
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	runes := []rune(s)
	return string(runes[:n]) + "…"
}

// VisibleText keeps the text the person typed. Cursor stores a timestamp wrapper
// around it, and also writes system context as a user turn.
func VisibleText(text string) string {
	const open = "<user_query>"
	const closeTag = "</user_query>"
	if i := strings.Index(text, open); i >= 0 {
		text = text[i+len(open):]
		if j := strings.Index(text, closeTag); j >= 0 {
			text = text[:j]
		}
		return hideSystemPrompt(DisplayText(text))
	}
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "<") && strings.Contains(trimmed, ">") {
		return ""
	}
	return hideSystemPrompt(DisplayText(trimmed))
}

// hideSystemPrompt drops the background-task notice Cursor injects as a user turn.
// The desktop session does not show that sentence as something the person typed.
func hideSystemPrompt(text string) string {
	if strings.HasPrefix(text, "Briefly inform the user about the task result") {
		return ""
	}
	return text
}

// ignorableTurnError drops Cursor bookkeeping that the desktop session does not
// show as a failure, such as an interrupted turn or a newly submitted prompt.
func ignorableTurnError(text string) bool {
	switch strings.TrimSpace(text) {
	case "composer_abort_controller_aborted", "new_message_submitted", "已中止":
		return true
	}
	return false
}

// DisplayText strips markers Cursor writes into transcripts but does not show
// in the desktop session, such as the trailing [REDACTED] thinking stub.
func DisplayText(text string) string {
	text = strings.ReplaceAll(text, "[REDACTED]", "")
	return strings.TrimSpace(text)
}

func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.Join(strings.Fields(s), " ")
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	if id == "" {
		return "session"
	}
	return id
}

// stableLineID stays the same when new lines are appended later.
func stableLineID(line string, seen *map[string]int) string {
	sum := sha1.Sum([]byte(line))
	base := "l-" + hex.EncodeToString(sum[:8])
	n := (*seen)[base]
	(*seen)[base] = n + 1
	if n == 0 {
		return base
	}
	return base + "-" + itoa(n)
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

// workspaceFiles lists *.code-workspace* files without descending into deep repos.
func workspaceFiles(roots []string, maxDirDepth int) []string {
	var out []string
	for _, root := range roots {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			name := d.Name()
			if d.IsDir() && (name == ".git" || name == "node_modules" || name == "vendor" || name == ".build" || name == "dist") {
				return filepath.SkipDir
			}
			rel, relErr := filepath.Rel(root, path)
			depth := 0
			if relErr == nil && rel != "." {
				depth = strings.Count(rel, string(os.PathSeparator))
			}
			if d.IsDir() && depth >= maxDirDepth {
				return filepath.SkipDir
			}
			if !d.IsDir() && strings.Contains(name, ".code-workspace") {
				out = append(out, path)
			}
			return nil
		})
	}
	return out
}

func indexOf(list []string, want string) (int, bool) {
	for i, s := range list {
		if s == want {
			return i, true
		}
	}
	return 0, false
}

// Fingerprint identifies an event so transcript reloads do not duplicate hook lines.
func Fingerprint(kind, text string) string {
	text = truncate(text, 180)
	sum := sha1.Sum([]byte(kind + "\n" + text))
	return hex.EncodeToString(sum[:8])
}
