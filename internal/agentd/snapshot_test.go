package agentd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"wslbridge/internal/msg"
)

func TestSessionTimeComesFromTranscript(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	dir := t.TempDir()
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	folder := filepath.Join(dir, "ws", "agent-transcripts", id)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>hello old</user_query>\"}]}}\n")
	path := filepath.Join(folder, id+".jsonl")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	e := New(context.Background(), dir, "cursor-agent", nil)
	e.Scan()
	lv := e.sessions[id]
	if lv == nil {
		t.Fatal("missing session")
	}
	if len(lv.events) == 0 {
		t.Fatal("idle transcript produced no events")
	}
	delta := time.UnixMilli(lv.session.UpdatedAt).Sub(old)
	if delta < -2*time.Second || delta > 2*time.Second {
		t.Fatalf("updatedAt %s, file %s", time.UnixMilli(lv.session.UpdatedAt), old)
	}
	if lv.events[0].Text == "" {
		t.Fatal("empty event text")
	}
	events, _, ready := e.HistoryPage(id, "")
	if !ready || len(events) == 0 || events[0].Text == "" {
		t.Fatalf("idle history ready=%v events=%d", ready, len(events))
	}
}

func TestSnapshotWindowShowsNewestTen(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	dir := t.TempDir()
	base := time.Now().Add(-24 * time.Hour)
	var newest string
	for i := 0; i < 12; i++ {
		id := "aaaaaaaa-bbbb-cccc-dddd-" + itoa(uint64(i+10))
		if i == 11 {
			newest = id
		}
		folder := filepath.Join(dir, "ws", "agent-transcripts", id)
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		body := []byte("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>hello " + itoa(uint64(i)) + "</user_query>\"}]}}\n")
		path := filepath.Join(folder, id+".jsonl")
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
		when := base.Add(time.Duration(i) * time.Minute)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	e := New(context.Background(), dir, "cursor-agent", nil)
	e.Scan()
	snap := e.Snapshot()
	if len(snap.Workspaces) != 1 || snap.Workspaces[0].SessionCount != 12 {
		t.Fatalf("workspaces %+v", snap.Workspaces)
	}
	if len(snap.Sessions) != 10 {
		t.Fatalf("window %d", len(snap.Sessions))
	}
	if snap.Sessions[0].ID != newest {
		t.Fatalf("newest %s got %s", newest, snap.Sessions[0].ID)
	}
	e.Command(msg.Envelope{Type: "sessions", WorkspaceID: snap.Workspaces[0].ID, Limit: 20})
	snap = e.Snapshot()
	if len(snap.Sessions) != 12 || snap.Workspaces[0].SessionCount != 12 {
		t.Fatalf("expanded %d count %d", len(snap.Sessions), snap.Workspaces[0].SessionCount)
	}
}

func TestPageWindowKeepsOlderIdentity(t *testing.T) {
	var all []msg.Event
	for i := 0; i < 100; i++ {
		all = append(all, msg.Event{ID: "l-" + string(rune('a'+i%26)) + string(rune('0'+i/26)), Text: "x"})
	}
	// unique ids
	for i := range all {
		all[i].ID = "l-" + itoa(uint64(i))
	}
	latest, more := pageWindow(all, "", 40)
	if !more || len(latest) != 40 || latest[0].ID != "l-60" || latest[39].ID != "l-99" {
		t.Fatalf("latest %+v more %v", latest[0].ID, more)
	}
	older, moreOlder := pageWindow(all, latest[0].ID, 40)
	if !moreOlder || len(older) != 40 || older[0].ID != "l-20" || older[39].ID != "l-59" {
		t.Fatalf("older %s..%s more %v", older[0].ID, older[len(older)-1].ID, moreOlder)
	}
	_, noMore := pageWindow(all, "l-0", 40)
	if noMore {
		t.Fatal("expected end")
	}
	unknown, unknownMore := pageWindow(all, "missing", 40)
	if !unknownMore || len(unknown) != 40 || unknown[0].ID != "l-20" {
		t.Fatalf("unknown cursor %+v more %v", unknown[0].ID, unknownMore)
	}
}

func TestScanSeesStoreSessionWithoutTranscript(t *testing.T) {
	sessions := t.TempDir()
	t.Setenv("GROK_DAEMON_SESSIONS", sessions)
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	dir := filepath.Join(sessions, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"sessionId":"` + id + `","title":"windows live","workspacePaths":["D:\\demo-app"],"isArchived":false,"updatedAtMs":1700000000000}`)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.sqlite"), []byte("sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := New(context.Background(), t.TempDir(), "cursor-agent", nil)
	e.Scan()
	lv := e.sessions[id]
	if lv == nil {
		t.Fatal("missing store session")
	}
	if lv.session.Title != "windows live" || lv.session.WorkspaceID != "d-demo-app" || lv.session.Source != "windows" {
		t.Fatalf("session %+v", lv.session)
	}
	if lv.session.UpdatedAt != 1700000000000 {
		t.Fatalf("updatedAt %d", lv.session.UpdatedAt)
	}
	if lv.session.Status != "running" {
		t.Fatalf("status %s", lv.session.Status)
	}
	snap := e.Snapshot()
	if len(snap.Sessions) != 1 || snap.Sessions[0].ID != id {
		t.Fatalf("snapshot sessions %+v", snap.Sessions)
	}
	if len(snap.Workspaces) != 1 || snap.Workspaces[0].Host != "windows" {
		t.Fatalf("snapshot workspaces %+v", snap.Workspaces)
	}
}

func TestStoreSessionDateIgnoresFileMtime(t *testing.T) {
	sessions := t.TempDir()
	t.Setenv("GROK_DAEMON_SESSIONS", sessions)
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	dir := filepath.Join(sessions, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"sessionId":"` + id + `","title":"old windows chat","workspacePaths":["D:\\demo-app"],"isArchived":false,"updatedAtMs":1700000000000}`)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "session.sqlite")
	if err := os.WriteFile(db, []byte("sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := os.Chtimes(filepath.Join(dir, "meta.json"), now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(db, now, now); err != nil {
		t.Fatal(err)
	}
	e := New(context.Background(), t.TempDir(), "cursor-agent", nil)
	e.Scan()
	lv := e.sessions[id]
	if lv == nil {
		t.Fatal("missing store session")
	}
	if lv.session.UpdatedAt != 1700000000000 {
		t.Fatalf("updatedAt %d", lv.session.UpdatedAt)
	}
}

func TestStoreRunningClearsAfterFileWindow(t *testing.T) {
	sessions := t.TempDir()
	t.Setenv("GROK_DAEMON_SESSIONS", sessions)
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	dir := filepath.Join(sessions, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"sessionId":"` + id + `","title":"review chat","workspacePaths":["/srv/demo-app"],"isArchived":false,"updatedAtMs":1700000000000}`)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "session.sqlite")
	if err := os.WriteFile(db, []byte("sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := New(context.Background(), t.TempDir(), "cursor-agent", nil)
	e.Scan()
	if e.sessions[id] == nil || e.sessions[id].session.Status != "running" {
		t.Fatalf("fresh store should look running, got %+v", e.sessions[id])
	}
	old := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(filepath.Join(dir, "meta.json"), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(db, old, old); err != nil {
		t.Fatal(err)
	}
	e.Scan()
	if e.sessions[id].session.Status != "idle" {
		t.Fatalf("status %s", e.sessions[id].session.Status)
	}
}

func TestFailedToolHookStaysAToolCall(t *testing.T) {
	e := New(context.Background(), t.TempDir(), "cursor-agent", nil)
	e.Hook([]byte(`{"hook_event_name":"sessionStart","conversation_id":"abc","workspace_roots":["/tmp/phonews/repo"]}`))
	e.Hook([]byte(`{"hook_event_name":"postToolUseFailure","conversation_id":"abc","tool_name":"Read","tool_input":{"path":"/tmp/missing"}}`))
	events := e.History("abc")
	if len(events) != 1 || events[0].Kind != "tool" {
		t.Fatalf("failed tool should stay a tool call, got %+v", events)
	}
}

func TestSameSessionIsListedOnce(t *testing.T) {
	e := New(context.Background(), t.TempDir(), "cursor-agent", nil)
	body := []byte(`{"hook_event_name":"sessionStart","conversation_id":"abc","workspace_roots":["/tmp/phonews/repo"]}`)
	e.Hook(body)
	e.Hook(body)
	snap := e.Snapshot()
	if len(snap.Sessions) != 1 || snap.Sessions[0].ID != "abc" {
		t.Fatalf("%+v", snap.Sessions)
	}
}

func TestMarshalSnapshotKeepsEmptyLists(t *testing.T) {
	raw, err := marshalSnapshot(msg.Envelope{Type: "snapshot"})
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"workspaces":[]`, `"sessions":[]`, `"models":[]`} {
		if !bytes.Contains(raw, []byte(key)) {
			t.Fatalf("missing %s in %s", key, raw)
		}
	}
}
