package daemon

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"wslbridge/internal/msg"
	"wslbridge/internal/scan"
)

// History reads the daemon session store. The IDE jsonl often lags behind
// a turn that was started through SendMessage.
func History(sessionID string, now time.Time) (scan.Transcript, error) {
	return HistoryTail(sessionID, now, 0)
}

// HistoryTail reads only the newest prompts. limit <= 0 means the whole store.
// Live phone updates use a short tail so a large session is not dumped every second.
func HistoryTail(sessionID string, now time.Time, limit int) (scan.Transcript, error) {
	dir := sessionDir(sessionID)
	dbPath := filepath.Join(dir, "session.sqlite")
	if _, err := os.Stat(dbPath); err != nil {
		return scan.Transcript{}, err
	}
	rows, err := promptBlobs(dbPath, limit)
	if err != nil {
		return scan.Transcript{}, err
	}
	var lines []string
	for _, row := range rows {
		line, ok := jsonlLine(row.key, row.blob)
		if !ok {
			continue
		}
		lines = append(lines, line)
	}
	mod := StoreModTime(sessionID)
	if mod.IsZero() {
		mod = now
	}
	tr := scan.ParseJSONL([]byte(strings.Join(lines, "\n")), sessionID, mod, now)
	if title := sessionTitle(dir); title != "" {
		tr.Title = title
	}
	return tr, nil
}

type promptBlob struct {
	key  string
	blob []byte
}

func promptBlobs(dbPath string, limit int) ([]promptBlob, error) {
	promptSQL := "select key, value from cursorDiskKV where key like 'agentHost:prompt:%' order by key"
	if limit > 0 {
		promptSQL = fmt.Sprintf("select key, value from (select key, value from cursorDiskKV where key like 'agentHost:prompt:%%' order by key desc limit %d) order by key", limit)
	}
	query := "select p.key, hex(b.value) from (" + promptSQL + ") p join cursorDiskKV b on b.key = 'agentKv:blob:' || lower(hex(p.value)) order by p.key;"
	lines, err := sqliteLines(dbPath, query)
	if err != nil {
		return nil, err
	}
	var out []promptBlob
	for _, line := range lines {
		key, blobHex, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		blob, err := hex.DecodeString(blobHex)
		if err != nil || len(blob) == 0 {
			continue
		}
		out = append(out, promptBlob{key: key, blob: blob})
	}
	return out, nil
}

// PromptCount is the number of stored prompts. A short tail can hide older
// chat even when the phone page itself is not full.
func PromptCount(sessionID string) (int, error) {
	dbPath := filepath.Join(sessionDir(sessionID), "session.sqlite")
	lines, err := sqliteLines(dbPath, "select count(*) from cursorDiskKV where key like 'agentHost:prompt:%'")
	if err != nil {
		return 0, err
	}
	if len(lines) == 0 {
		return 0, nil
	}
	n := 0
	for _, ch := range lines[0] {
		if ch < '0' || ch > '9' {
			return 0, fmt.Errorf("prompt count %q", lines[0])
		}
		n = n*10 + int(ch-'0')
	}
	return n, nil
}

func sqliteLines(dbPath, query string) ([]string, error) {
	lines, err := sqliteQuery(dbPath, query)
	if err == nil {
		return lines, nil
	}
	copied, dir, copyErr := snapshotStore(dbPath)
	if copyErr != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	copiedLines, copiedErr := sqliteQuery(copied, query)
	if copiedErr != nil {
		return nil, err
	}
	return copiedLines, nil
}

func sqliteQuery(dbPath, query string) ([]string, error) {
	bin, err := exec.LookPath("sqlite3")
	if err != nil {
		return nil, fmt.Errorf("sqlite3 is required to read daemon sessions")
	}
	cmd := exec.Command(bin, "-readonly", "-separator", "\t", dbPath, query)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("sqlite3: %v %s", err, strings.TrimSpace(string(out)))
	}
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}

// snapshotStore copies a live sqlite database so a mounted Windows store can be read.
func snapshotStore(dbPath string) (string, string, error) {
	dir, err := os.MkdirTemp("", "wslbridge-session-*")
	if err != nil {
		return "", "", err
	}
	dst := filepath.Join(dir, "session.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		src := dbPath + suffix
		if _, err := os.Stat(src); err != nil {
			if suffix == "" {
				os.RemoveAll(dir)
				return "", "", err
			}
			continue
		}
		if err := copyFile(src, dst+suffix); err != nil {
			os.RemoveAll(dir)
			return "", "", err
		}
	}
	return dst, dir, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Close()
}

// SessionTitle reads the daemon metadata title for a session.
func SessionTitle(sessionID string) string {
	return sessionTitle(sessionDir(sessionID))
}

// PreviewTitle uses the first visible user prompt when metadata has no title.
func PreviewTitle(sessionID string) string {
	if sessionID == "" || !HasStore(sessionID) {
		return ""
	}
	dbPath := filepath.Join(sessionDir(sessionID), "session.sqlite")
	rows, err := promptBlobsHead(dbPath, 20)
	if err != nil {
		return ""
	}
	for _, row := range rows {
		line, ok := jsonlLine(row.key, row.blob)
		if !ok {
			continue
		}
		var raw map[string]any
		if json.Unmarshal([]byte(line), &raw) != nil {
			continue
		}
		role, _ := raw["role"].(string)
		if role != "user" {
			continue
		}
		text := promptText(raw)
		visible := scan.VisibleText(text)
		if visible == "" {
			continue
		}
		visible = strings.Join(strings.Fields(strings.ReplaceAll(visible, "\n", " ")), " ")
		if len([]rune(visible)) > 80 {
			visible = string([]rune(visible)[:80])
		}
		return visible
	}
	return ""
}

func promptText(raw map[string]any) string {
	msg, _ := raw["message"].(map[string]any)
	content := raw["content"]
	if msg != nil && msg["content"] != nil {
		content = msg["content"]
	}
	switch value := content.(type) {
	case string:
		return value
	case []any:
		var parts []string
		for _, item := range value {
			block, _ := item.(map[string]any)
			if block == nil {
				continue
			}
			if text, _ := block["text"].(string); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func promptBlobsHead(dbPath string, limit int) ([]promptBlob, error) {
	if limit <= 0 {
		limit = 20
	}
	promptSQL := fmt.Sprintf("select key, value from cursorDiskKV where key like 'agentHost:prompt:%%' order by key limit %d", limit)
	query := "select p.key, hex(b.value) from (" + promptSQL + ") p join cursorDiskKV b on b.key = 'agentKv:blob:' || lower(hex(p.value)) order by p.key;"
	lines, err := sqliteLines(dbPath, query)
	if err != nil {
		return nil, err
	}
	var out []promptBlob
	for _, line := range lines {
		key, blobHex, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		blob, err := hex.DecodeString(blobHex)
		if err != nil || len(blob) == 0 {
			continue
		}
		out = append(out, promptBlob{key: key, blob: blob})
	}
	return out, nil
}

func sessionTitle(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return ""
	}
	var meta struct {
		Title string `json:"title"`
	}
	if json.Unmarshal(raw, &meta) != nil {
		return ""
	}
	return strings.TrimSpace(meta.Title)
}

func jsonlLine(key string, blob []byte) (string, bool) {
	text := strings.TrimSpace(string(blob))
	if !strings.HasPrefix(text, "{") {
		return "", false
	}
	var raw map[string]any
	if json.Unmarshal([]byte(text), &raw) != nil {
		return "", false
	}
	role, _ := raw["role"].(string)
	if role != "user" && role != "assistant" && role != "tool" {
		return "", false
	}
	if _, ok := raw["message"]; !ok {
		raw["message"] = map[string]any{"content": raw["content"]}
	}
	if key != "" {
		raw["promptKey"] = key
	}
	out, err := json.Marshal(raw)
	if err != nil {
		return "", false
	}
	return string(out), true
}

// LastModel reads the newest assistant modelName from the session store.
// ListSessions often drops requestedModel after a turn goes idle, so the
// phone would otherwise treat the next empty model as the machine default.
func LastModel(sessionID string) (string, []msg.Parameter) {
	if sessionID == "" || !HasStore(sessionID) {
		return "", nil
	}
	dbPath := filepath.Join(sessionDir(sessionID), "session.sqlite")
	rows, err := promptBlobs(dbPath, 40)
	if err != nil {
		return "", nil
	}
	for i := len(rows) - 1; i >= 0; i-- {
		if name := blobModelName(rows[i].blob); name != "" {
			return CatalogModel(name)
		}
	}
	return "", nil
}

func blobModelName(blob []byte) string {
	var raw any
	if json.Unmarshal(blob, &raw) != nil {
		return ""
	}
	return findModelName(raw)
}

func findModelName(v any) string {
	switch item := v.(type) {
	case map[string]any:
		if name, _ := item["modelName"].(string); strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
		for _, child := range item {
			if name := findModelName(child); name != "" {
				return name
			}
		}
	case []any:
		for _, child := range item {
			if name := findModelName(child); name != "" {
				return name
			}
		}
	}
	return ""
}

// CatalogModel turns a runtime modelName into the daemon catalog id and parameters.
func CatalogModel(runtime string) (string, []msg.Parameter) {
	name := strings.ToLower(strings.TrimSpace(runtime))
	if name == "" {
		return "", nil
	}
	fast := strings.HasSuffix(name, "-fast")
	if fast {
		name = strings.TrimSuffix(name, "-fast")
	}
	params := []msg.Parameter{}
	addFast := func() {
		if fast {
			params = append(params, msg.Parameter{ID: "fast", Value: "true"})
		} else {
			params = append(params, msg.Parameter{ID: "fast", Value: "false"})
		}
	}
	switch {
	case name == "composer-2.5":
		addFast()
		return "composer-2.5", params
	case strings.HasPrefix(name, "grok-4.7-"):
		effort := strings.TrimPrefix(name, "grok-4.7-")
		if effort == "low" || effort == "medium" || effort == "high" || effort == "xhigh" {
			params = append(params, msg.Parameter{ID: "reasoning_effort", Value: effort})
			addFast()
			return "grok-4.7", params
		}
	case strings.HasPrefix(name, "cursor-grok-4.6-"):
		effort := strings.TrimPrefix(name, "cursor-grok-4.6-")
		if effort == "low" || effort == "medium" || effort == "high" || effort == "xhigh" {
			params = append(params, msg.Parameter{ID: "effort", Value: effort})
			addFast()
			return "grok-4.6", params
		}
	}
	return "", nil
}

// HasStore reports whether this session has a daemon sqlite store.
func HasStore(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(sessionDir(sessionID), "session.sqlite"))
	return err == nil
}

func StoreModTime(sessionID string) time.Time {
	dbPath := filepath.Join(sessionDir(sessionID), "session.sqlite")
	mod := time.Time{}
	if info, err := os.Stat(dbPath); err == nil {
		mod = info.ModTime()
	}
	if wal, err := os.Stat(dbPath + "-wal"); err == nil && wal.ModTime().After(mod) {
		mod = wal.ModTime()
	}
	return mod
}
