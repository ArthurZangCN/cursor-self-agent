package hooks

import (
	"encoding/json"
	"testing"
)

func TestMergeKeepsExisting(t *testing.T) {
	doc := map[string]any{
		"version": 1,
		"hooks": map[string]any{
			"sessionStart": []any{
				map[string]any{"command": "bash existing.sh"},
			},
		},
	}
	cmd := "python3 /opt/bridge_hook.py"
	Merge(doc, cmd)
	Merge(doc, cmd)
	hooks := doc["hooks"].(map[string]any)
	start := hooks["sessionStart"].([]any)
	if len(start) != 2 {
		t.Fatalf("duplicated or dropped: %#v", start)
	}
	stop := hooks["stop"].([]any)
	raw, _ := json.Marshal(stop[0])
	if string(raw) != `{"command":"python3 /opt/bridge_hook.py","loop_limit":null}` &&
		!jsonHasNullLoop(stop[0]) {
		t.Fatalf("stop hook: %s", raw)
	}
}

func jsonHasNullLoop(v any) bool {
	m := v.(map[string]any)
	_, ok := m["loop_limit"]
	return ok && m["loop_limit"] == nil
}
