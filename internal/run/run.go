package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var uuidRE = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// PrintArgs is the cursor-agent invocation for a headless turn.
func PrintArgs(workspace, sessionID, prompt, mode, model string, force bool) []string {
	args := []string{
		"--print",
		"--output-format", "stream-json",
		"--trust",
		"--workspace", workspace,
	}
	if sessionID != "" {
		args = append(args, "--resume", sessionID)
	}
	switch mode {
	case "plan", "ask", "debug":
		args = append(args, "--mode", mode)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	if force {
		args = append(args, "--force")
	} else {
		args = append(args, "--sandbox", "enabled")
	}
	args = append(args, "--", prompt)
	return args
}

// IsAuthError reports CLI output that means cursor-agent is not logged in.
func IsAuthError(text string) bool {
	l := strings.ToLower(text)
	if strings.Contains(l, "authentication required") || strings.Contains(l, "authentication is invalid") {
		return true
	}
	return strings.Contains(l, "please run") && strings.Contains(l, "login")
}

// CreateChat runs `cursor-agent create-chat` and stops the process after it prints an id.
// The CLI prints the id and then keeps running.
func CreateChat(ctx context.Context, bin, workspace string) (string, error) {
	if bin == "" {
		bin = "cursor-agent"
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "--workspace", workspace, "create-chat")
	cmd.Dir = workspace
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	idCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if id := uuidRE.FindString(sc.Text()); id != "" {
				idCh <- id
				return
			}
		}
		idCh <- ""
	}()
	var id string
	select {
	case id = <-idCh:
	case <-cctx.Done():
	}
	killGroup(cmd)
	_ = cmd.Wait()
	if id == "" {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = "create-chat 没有返回会话 ID"
		}
		return "", errors.New(msg)
	}
	return id, nil
}

// StreamHandler receives one CLI output line.
type StreamHandler func(kind, text string)

// RunPrint executes one headless turn and streams parsed lines to fn.
func RunPrint(ctx context.Context, bin, workspace, sessionID, prompt, mode, model string, force bool, fn StreamHandler) error {
	if bin == "" {
		bin = "cursor-agent"
	}
	cmd := exec.CommandContext(ctx, bin, PrintArgs(workspace, sessionID, prompt, mode, model, force)...)
	cmd.Dir = workspace
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	var errBuf bytes.Buffer
	doneErr := make(chan struct{})
	go func() {
		_, _ = io.Copy(&errBuf, stderr)
		close(doneErr)
	}()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 2<<20)
	for sc.Scan() {
		if fn == nil {
			continue
		}
		for _, event := range StreamEvents(sc.Text()) {
			fn(event.Kind, event.Text)
		}
	}
	waitErr := cmd.Wait()
	<-doneErr
	if waitErr != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// SummarizeStream turns one cursor-agent stream-json line into a phone event.
func SummarizeStream(line string) (kind, text string, ok bool) {
	events := StreamEvents(line)
	if len(events) == 0 {
		return "", "", false
	}
	return events[0].Kind, events[0].Text, true
}

// StreamEvent is one display line from a cursor-agent stream-json record.
type StreamEvent struct {
	Kind string
	Text string
}

// StreamEvents turns one stream-json line into the same kinds the desktop session shows.
func StreamEvents(line string) []StreamEvent {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	if line[0] != '{' {
		return []StreamEvent{{Kind: "status", Text: truncate(line, 500)}}
	}
	var m map[string]any
	if json.Unmarshal([]byte(line), &m) != nil {
		return []StreamEvent{{Kind: "status", Text: truncate(line, 500)}}
	}
	typ, _ := m["type"].(string)
	sub, _ := m["subtype"].(string)
	switch typ {
	case "system":
		if sub == "init" {
			return []StreamEvent{{Kind: "status", Text: "开始执行"}}
		}
		return nil
	case "user":
		return nil
	case "thinking", "thought":
		text := thoughtText(m)
		if text == "" {
			return nil
		}
		return []StreamEvent{{Kind: "thought", Text: text}}
	case "assistant", "message":
		if msg, ok := m["message"].(map[string]any); ok {
			if events := eventsOf(msg["content"]); len(events) > 0 {
				return events
			}
		}
		if events := eventsOf(m["content"]); len(events) > 0 {
			return events
		}
		if s, ok := m["text"].(string); ok && strings.TrimSpace(s) != "" {
			return []StreamEvent{{Kind: "assistant", Text: displayClip(s, 24000)}}
		}
		return nil
	case "tool_call", "tool_use":
		if sub == "completed" || sub == "finished" {
			return nil
		}
		text := streamTool(m)
		if text == "" {
			return nil
		}
		return []StreamEvent{{Kind: "tool", Text: text}}
	case "result":
		if b, ok := m["is_error"].(bool); ok && b {
			if s, ok := m["result"].(string); ok && strings.TrimSpace(s) != "" {
				return []StreamEvent{{Kind: "error", Text: displayClip(s, 24000)}}
			}
			return []StreamEvent{{Kind: "error", Text: "执行失败"}}
		}
		return nil
	default:
		if s, ok := m["text"].(string); ok && strings.TrimSpace(s) != "" {
			return []StreamEvent{{Kind: "assistant", Text: displayClip(s, 24000)}}
		}
		return nil
	}
}

func eventsOf(content any) []StreamEvent {
	switch c := content.(type) {
	case string:
		if text := displayClip(c, 24000); text != "" {
			return []StreamEvent{{Kind: "assistant", Text: text}}
		}
	case []any:
		var out []StreamEvent
		for _, item := range c {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			switch m["type"] {
			case "text":
				if s, ok := m["text"].(string); ok {
					if text := displayClip(s, 24000); text != "" {
						out = append(out, StreamEvent{Kind: "assistant", Text: text})
					}
				}
			case "thinking", "thought":
				if text := thoughtText(m); text != "" {
					out = append(out, StreamEvent{Kind: "thought", Text: text})
				}
			case "tool_use", "tool_call":
				if text := streamTool(m); text != "" {
					out = append(out, StreamEvent{Kind: "tool", Text: text})
				}
			}
		}
		return out
	}
	return nil
}

func thoughtText(m map[string]any) string {
	if s, ok := m["thinking"].(string); ok && strings.TrimSpace(s) != "" {
		return displayClip(s, 24000)
	}
	if s, ok := m["text"].(string); ok {
		return displayClip(s, 24000)
	}
	return ""
}

func streamTool(m map[string]any) string {
	name, _ := m["name"].(string)
	if name == "" {
		name, _ = m["tool_name"].(string)
	}
	input := m["input"]
	if input == nil {
		input = m["args"]
	}
	if nested, ok := m["tool_call"].(map[string]any); ok {
		for key, value := range nested {
			body, _ := value.(map[string]any)
			if body == nil {
				continue
			}
			if name == "" {
				name = prettyToolName(key)
			}
			if input == nil {
				if args, ok := body["args"]; ok {
					input = args
				} else {
					input = body
				}
			}
			break
		}
	}
	if name == "" {
		name = "tool"
	}
	detail := compact(input)
	if detail == "" {
		return name
	}
	return truncate(name+"\n"+detail, 24000)
}

func prettyToolName(key string) string {
	key = strings.TrimSuffix(key, "ToolCall")
	key = strings.TrimSuffix(key, "Tool")
	if key == "" {
		return "tool"
	}
	return strings.ToUpper(key[:1]) + key[1:]
}

func displayClip(s string, n int) string {
	s = strings.ReplaceAll(s, "[REDACTED]", "")
	return truncate(s, n)
}

func compact(v any) string {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return ""
	}
	for _, key := range []string{"command", "path", "file_path", "target_file", "pattern", "query", "url", "glob"} {
		if s, ok := m[key].(string); ok && s != "" {
			return truncate(s, 2000)
		}
	}
	b, _ := json.Marshal(m)
	return truncate(string(b), 2000)
}

func truncate(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func killGroup(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// ListModels runs `cursor-agent --list-models` and returns id/name pairs.
func ListModels(ctx context.Context, bin string) ([][2]string, error) {
	if bin == "" {
		bin = "cursor-agent"
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, "--list-models")
	out, err := cmd.CombinedOutput()
	text := string(out)
	if err != nil && strings.TrimSpace(text) == "" {
		return nil, err
	}
	return ParseModels(text), nil
}

// ParseModels reads cursor-agent model list text. Lines look like "id - name".
func ParseModels(text string) [][2]string {
	var out [][2]string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "No models") || strings.HasPrefix(line, "Available") {
			continue
		}
		id, name := line, line
		if i := strings.Index(line, " - "); i > 0 {
			id = strings.TrimSpace(line[:i])
			name = strings.TrimSpace(line[i+3:])
		}
		id = strings.Trim(id, "* ")
		if id == "" || strings.Contains(id, " ") || seen[id] {
			continue
		}
		seen[id] = true
		if name == "" {
			name = id
		}
		out = append(out, [2]string{id, name})
	}
	return out
}
