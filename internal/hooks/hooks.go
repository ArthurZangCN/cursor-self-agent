package hooks

import (
	"encoding/json"
	"os"
	"strings"
)

// HookEvents are the Cursor events the phone needs for live progress and follow-up.
var HookEvents = []string{
	"sessionStart",
	"sessionEnd",
	"beforeSubmitPrompt",
	"afterAgentThought",
	"afterAgentResponse",
	"preToolUse",
	"postToolUse",
	"postToolUseFailure",
	"stop",
	"subagentStart",
	"subagentStop",
}

// Merge inserts the bridge hook into an existing hooks document without removing other commands.
func Merge(doc map[string]any, command string) {
	if doc == nil {
		return
	}
	doc["version"] = 1
	hooks, _ := doc["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
		doc["hooks"] = hooks
	}
	for _, event := range HookEvents {
		list := asList(hooks[event])
		if !hasCommand(list, command) {
			entry := map[string]any{"command": command}
			if event == "stop" || event == "subagentStop" {
				entry["loop_limit"] = nil
			}
			list = append(list, entry)
		}
		hooks[event] = list
	}
}

// Install merges command into path and writes the file back.
func Install(path, command string) error {
	doc := map[string]any{}
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		if err := json.Unmarshal(b, &doc); err != nil {
			return err
		}
	}
	Merge(doc, command)
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return os.WriteFile(path, out, 0o644)
}

func asList(v any) []any {
	switch t := v.(type) {
	case []any:
		return t
	case nil:
		return nil
	default:
		return nil
	}
}

func hasCommand(list []any, command string) bool {
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		s, _ := m["command"].(string)
		if s == command || strings.Contains(s, "bridge_hook.py") {
			return true
		}
	}
	return false
}
