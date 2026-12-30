package scan

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSlug(t *testing.T) {
	if got := Slug("/srv/demo/app"); got != "srv-demo-app" {
		t.Fatalf("slug: %s", got)
	}
	ws := "/srv/demo/my.code-workspace"
	if got := Slug(ws); got != "srv-demo-my-code-workspace" {
		t.Fatalf("slug workspace: %s", got)
	}
	if NaivePath("srv-demo-app") != "/srv/demo/app" {
		t.Fatal(NaivePath("srv-demo-app"))
	}
}

func TestParseJSONL(t *testing.T) {
	raw := []byte(`{"role":"user","message":{"content":[{"type":"text","text":"看一下 store"}]}}
{"role":"assistant","message":{"content":[{"type":"text","text":"正在查"},{"type":"tool_use","name":"Read","input":{"path":"store_node.go"}}]}}
{"type":"turn_ended","status":"success"}
`)
	now := time.Now()
	tr := ParseJSONL(raw, "abc", now, now)
	if tr.Title != "看一下 store" {
		t.Fatalf("title %q", tr.Title)
	}
	if tr.Status != "idle" {
		t.Fatalf("status %s", tr.Status)
	}
	if len(tr.Events) < 3 {
		t.Fatalf("events %d", len(tr.Events))
	}
	if tr.Events[1].Kind != "assistant" || tr.Events[1].Text != "正在查" {
		t.Fatalf("assistant %+v", tr.Events[1])
	}
	if tr.Events[2].Kind != "tool" || !strings.Contains(tr.Events[2].Text, "Read") || !strings.Contains(tr.Events[2].Text, "store_node.go") {
		t.Fatalf("tool %+v", tr.Events[2])
	}
	for _, ev := range tr.Events {
		if strings.Contains(ev.Text, "回合结束") {
			t.Fatalf("desktop session does not show turn markers: %+v", ev)
		}
	}
	rich := []byte(`{"role":"assistant","message":{"content":[{"type":"thinking","thinking":"先看目录"},{"type":"text","text":"查完了。[REDACTED]"},{"type":"tool_use","name":"Grep","input":{"pattern":"Scan","path":"internal/scan"}}]}}` + "\n")
	tr = ParseJSONL(rich, "abc", now, now)
	if len(tr.Events) != 3 || tr.Events[0].Kind != "thought" || tr.Events[1].Text != "查完了。" || tr.Events[2].Kind != "tool" {
		t.Fatalf("rich %+v", tr.Events)
	}
	claude := []byte(`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"继续这个会话"}]}}` + "\n")
	tr = ParseJSONL(claude, "abc", now, now)
	if tr.Title != "继续这个会话" || len(tr.Events) != 1 {
		t.Fatalf("claude-compatible %+v", tr)
	}
	wrapped := []byte(`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Thursday</timestamp>\n<user_query>\n手机上要看到这条会话\n</user_query>"}]}}` + "\n")
	tr = ParseJSONL(wrapped, "abc", now, now)
	if tr.Title != "手机上要看到这条会话" {
		t.Fatalf("wrapped title %q", tr.Title)
	}
	injected := []byte(`{"role":"user","message":{"content":[{"type":"text","text":"<available_subagent_types>\nexplore\n</available_subagent_types>"}]}}` + "\n")
	tr = ParseJSONL(injected, "abc", now, now)
	if len(tr.Events) != 0 {
		t.Fatalf("system injection leaked: %+v", tr.Events)
	}
	notice := []byte(`{"role":"user","message":{"content":[{"type":"text","text":"<timestamp>Monday</timestamp>\n<user_query>Briefly inform the user about the task result and perform any follow-up actions (if needed). If there's no follow-ups needed, don't explicitly say that.</user_query>"}]}}` + "\n")
	tr = ParseJSONL(notice, "abc", now, now)
	if len(tr.Events) != 0 {
		t.Fatalf("task notice leaked: %+v", tr.Events)
	}
	result := []byte(`{"role":"assistant","message":{"content":[{"type":"tool-call","toolName":"Read","args":{"path":"scan.go"}}]}}` + "\n" + `{"role":"tool","message":{"content":[{"type":"tool-result","toolName":"Read","result":"package scan"}]}}` + "\n")
	tr = ParseJSONL(result, "abc", now, now)
	if len(tr.Events) != 1 || tr.Events[0].Kind != "tool" || tr.Events[0].Text != "Read\nscan.go" || strings.Contains(tr.Events[0].Text, "package scan") {
		t.Fatalf("tool call should keep its path: %+v", tr.Events)
	}
	raw = []byte(`{"role":"user","message":{"content":[{"type":"text","text":"继续"}]}}` + "\n")
	tr = ParseJSONL(raw, "abc", now, now)
	if tr.Status != "running" {
		t.Fatalf("running status %s", tr.Status)
	}
	abort := []byte(`{"role":"user","message":{"content":[{"type":"text","text":"停一下"}]}}` + "\n" +
		`{"type":"turn_ended","status":"aborted","error":"composer_abort_controller_aborted"}` + "\n")
	tr = ParseJSONL(abort, "abc", now, now)
	for _, ev := range tr.Events {
		if ev.Kind == "error" {
			t.Fatalf("bookkeeping abort leaked: %+v", tr.Events)
		}
	}
	if tr.Status != "idle" {
		t.Fatalf("abort status %s", tr.Status)
	}
	realFail := []byte(`{"role":"user","message":{"content":[{"type":"text","text":"再试"}]}}` + "\n" +
		`{"type":"turn_ended","status":"error","error":"provider unavailable"}` + "\n")
	tr = ParseJSONL(realFail, "abc", now, now)
	if tr.Status != "error" || len(tr.Events) < 2 || tr.Events[len(tr.Events)-1].Kind != "error" {
		t.Fatalf("real failure missing: %+v", tr)
	}
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	projects := filepath.Join(dir, "projects")
	slug := Slug(filepath.Join(dir, "repo"))
	transcript := filepath.Join(projects, slug, "agent-transcripts")
	if err := os.MkdirAll(transcript, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "repo"), 0o755); err != nil {
		t.Fatal(err)
	}
	found := Discover(projects, []string{filepath.Join(dir, "repo")}, nil)
	if len(found) != 1 || found[0].Path != filepath.Join(dir, "repo") {
		t.Fatalf("%+v", found)
	}
}
