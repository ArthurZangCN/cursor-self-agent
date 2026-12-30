package agentd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wslbridge/internal/daemon"
	"wslbridge/internal/msg"
	"wslbridge/internal/scan"
)

func TestPageWindowCountsChatLinesNotCollapsedTools(t *testing.T) {
	var all []msg.Event
	for i := 0; i < 5; i++ {
		all = append(all, msg.Event{ID: "u" + itoa(uint64(i)), Kind: "user", Text: "问" + itoa(uint64(i))})
		for j := 0; j < 12; j++ {
			all = append(all, msg.Event{ID: "t" + itoa(uint64(i)) + "-" + itoa(uint64(j)), Kind: "tool", Text: "Read\nscan.go"})
		}
		all = append(all, msg.Event{ID: "a" + itoa(uint64(i)), Kind: "assistant", Text: "答" + itoa(uint64(i))})
	}
	page, more := pageWindow(all, "", 4)
	chat := 0
	tools := 0
	for _, ev := range page {
		if ev.Kind == "tool" {
			tools++
			continue
		}
		chat++
	}
	if !more || chat != 4 || tools == 0 {
		t.Fatalf("chat=%d tools=%d more=%v page=%d", chat, tools, more, len(page))
	}
	if page[len(page)-1].Text != "答4" {
		t.Fatalf("page should end at the latest reply, got %+v", page[len(page)-1])
	}
}

func TestLatestTurnStartsAtNewestQuestion(t *testing.T) {
	var all []msg.Event
	all = append(all, msg.Event{ID: "old", Kind: "user", Text: "上一问"})
	all = append(all, msg.Event{ID: "u1", Kind: "user", Text: "如果需要解决这个mcp的可用性"})
	all = append(all, msg.Event{ID: "a1", Kind: "assistant", Text: "mcp-remote 已装好。"})
	for i := 0; i < 45; i++ {
		all = append(all, msg.Event{ID: "t" + itoa(uint64(i)), Kind: "tool", Text: "Read"})
	}
	got, hasMore := latestTurn(all)
	if !hasMore || got[0].Text != "如果需要解决这个mcp的可用性" || got[1].Text != "mcp-remote 已装好。" {
		t.Fatalf("page starts at %+v more=%v", got[0], hasMore)
	}
	if got[len(got)-1].Kind != "tool" {
		t.Fatal("tool tail should stay on the page")
	}
}

func TestKeepLastConclusionExpandsPastToolTail(t *testing.T) {
	var all []msg.Event
	all = append(all, msg.Event{ID: "old", Kind: "assistant", Text: "更早的结论"})
	all = append(all, msg.Event{ID: "u1", Kind: "user", Text: "问一句"})
	all = append(all, msg.Event{ID: "a1", Kind: "assistant", Text: "这是结论"})
	for i := 0; i < 45; i++ {
		all = append(all, msg.Event{ID: "t" + itoa(uint64(i)), Kind: "tool", Text: "Read"})
	}
	page := append([]msg.Event(nil), all[len(all)-40:]...)
	if page[len(page)-1].Kind != "tool" {
		t.Fatalf("tail should be tools, got %s", page[len(page)-1].Kind)
	}
	got, hasMore := keepLastConclusion(all, page, true)
	if !hasMore || got[0].Kind != "user" || got[1].Text != "这是结论" {
		t.Fatalf("page starts at %+v more=%v", got[0], hasMore)
	}
	if got[len(got)-1].Kind != "tool" {
		t.Fatal("tool tail should stay on the page")
	}
}

func TestHistoryPageKeepsDaemonConclusionAheadOfStaleJSONL(t *testing.T) {
	id := strings.TrimSpace(os.Getenv("GROK_TEST_SESSION"))
	if id == "" || !daemon.HasStore(id) {
		t.Skip("set GROK_TEST_SESSION to a local daemon session")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("home directory is unavailable")
	}
	e := New(context.Background(), filepath.Join(home, ".cursor", "projects"), "cursor-agent", []string{home})
	path := e.findTranscript(id)
	if path == "" {
		t.Skip("jsonl transcript is not on this machine")
	}
	tr, err := scan.ParseFile(path, id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e.sessions[id] = &live{session: msg.Session{ID: id}, path: path, seen: map[string]struct{}{}}
	for _, ev := range tr.Events {
		e.sessions[id].events = append(e.sessions[id].events, msg.Event{ID: ev.ID, SessionID: ev.SessionID, Kind: ev.Kind, Text: ev.Text, At: ev.At})
	}
	if n := len(e.sessions[id].events); n > 80 {
		e.sessions[id].events = e.sessions[id].events[n-80:]
	}
	events, _, ready := e.HistoryPage(id, "")
	if !ready || len(events) == 0 {
		t.Fatalf("history ready=%v events=%d", ready, len(events))
	}
	last := events[len(events)-1]
	if last.Kind != "assistant" || !strings.Contains(last.Text, "收到") {
		t.Fatalf("last event should be the daemon reply, got %s %q", last.Kind, last.Text)
	}
}

func TestReorderTurnsPutsToolsBeforeConclusion(t *testing.T) {
	all := []msg.Event{
		{ID: "u1", Kind: "user", Text: "查一下"},
		{ID: "a1", Kind: "assistant", Text: "正在查"},
		{ID: "t1", Kind: "tool", Text: "Read\nscan.go"},
		{ID: "th1", Kind: "thought", Text: "先看目录"},
		{ID: "a2", Kind: "assistant", Text: "查完了"},
	}
	got := reorderTurns(all)
	want := []string{"user", "thought", "tool", "assistant", "assistant"}
	if len(got) != len(want) {
		t.Fatalf("len %d", len(got))
	}
	for i, kind := range want {
		if got[i].Kind != kind {
			t.Fatalf("index %d kind %s want %s: %+v", i, got[i].Kind, kind, got)
		}
	}
	if got[3].Text != "正在查" || got[4].Text != "查完了" {
		t.Fatalf("assistant order %+v", got)
	}
}

func TestHistoryPageOpensOnLatestQuestionWithConclusionLast(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	dir := t.TempDir()
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	folder := filepath.Join(dir, "ws", "agent-transcripts", id)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	body.WriteString("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>上一问</user_query>\"}]}}\n")
	body.WriteString("{\"role\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"上一答\"}]}}\n")
	body.WriteString("{\"type\":\"turn_ended\",\"status\":\"success\"}\n")
	body.WriteString("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>这一问</user_query>\"}]}}\n")
	body.WriteString("{\"role\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"正在查\"},{\"type\":\"tool_use\",\"name\":\"Read\",\"input\":{\"path\":\"scan.go\"}}]}}\n")
	for i := 0; i < 45; i++ {
		body.WriteString("{\"role\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Grep\",\"input\":{\"pattern\":\"Scan\"}}]}}\n")
	}
	body.WriteString("{\"role\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"这是结论\"}]}}\n")
	body.WriteString("{\"type\":\"turn_ended\",\"status\":\"success\"}\n")
	path := filepath.Join(folder, id+".jsonl")
	if err := os.WriteFile(path, []byte(body.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	e := New(context.Background(), dir, "cursor-agent", nil)
	e.sessions[id] = &live{session: msg.Session{ID: id}, path: path, seen: map[string]struct{}{}}
	events, more, ready := e.HistoryPage(id, "")
	if !ready || !more || len(events) == 0 {
		t.Fatalf("ready=%v more=%v events=%d", ready, more, len(events))
	}
	if events[0].Kind != "user" || events[0].Text != "这一问" {
		t.Fatalf("page should open on the latest question, got %+v", events[0])
	}
	last := events[len(events)-1]
	if last.Kind != "assistant" || last.Text != "这是结论" {
		t.Fatalf("page should end on the conclusion, got %+v", last)
	}
	sawTool := false
	for _, ev := range events[1 : len(events)-1] {
		if ev.Kind == "tool" {
			sawTool = true
		}
		if ev.Kind == "assistant" && ev.Text == "这是结论" {
			t.Fatal("conclusion appeared before the end")
		}
	}
	if !sawTool {
		t.Fatal("tools missing from the latest turn")
	}
}
