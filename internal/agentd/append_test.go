package agentd

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wslbridge/internal/msg"
	"wslbridge/internal/scan"
)

func TestIdleIDEAppendRunsChosenModel(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	dir := t.TempDir()
	workspace := filepath.Join(dir, "repo")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	projects := filepath.Join(dir, "projects")
	slug := scan.Slug(workspace)
	folder := filepath.Join(projects, slug, "agent-transcripts", id)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(folder, id+".jsonl")
	body := []byte("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>先看这个仓库</user_query>\"}]}}\n{\"type\":\"turn_ended\",\"status\":\"success\"}\n")
	if err := os.WriteFile(transcript, body, 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "agent.log")
	bin := filepath.Join(dir, "cursor-agent")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n" +
		"echo '{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"收到\"}]}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	e := New(context.Background(), projects, bin, nil)
	e.workspaces = []scan.Workspace{{ID: slug, Path: workspace, Name: "repo"}}
	e.discovered = time.Now()
	e.cli = CLIReady
	e.Scan()
	if e.sessions[id] == nil {
		t.Fatal("session missing")
	}

	done := make(chan msg.Result, 1)
	e.SetPublisher(func(v any) {
		if item, ok := v.(msg.Result); ok {
			done <- item
		}
	})
	e.Command(msg.Envelope{
		Type: "command", Command: "append", RequestID: "r1",
		SessionID: id, Prompt: "测试，收到回复即可", Mode: "agent", Model: "grok-4.7", Force: true,
	})
	select {
	case result := <-done:
		if !result.OK || !strings.Contains(result.Detail, "grok-4.7") {
			t.Fatalf("append: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result")
	}
	deadline := time.Now().Add(3 * time.Second)
	var args string
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(raw), "--resume "+id) {
			args = string(raw)
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(args, "--resume "+id) || !strings.Contains(args, "--model grok-4.7") {
		t.Fatalf("did not run the chosen model: %s", args)
	}
	if strings.Contains(args, "--force") {
		t.Fatalf("IDE resume must not force commands: %s", args)
	}
	if !strings.Contains(args, "--sandbox enabled") {
		t.Fatalf("IDE resume must be sandboxed: %s", args)
	}
	saved, err := os.ReadFile(transcript)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "先看这个仓库") {
		t.Fatalf("original transcript lost: %s", saved)
	}
}

func TestAppendSavesAttachmentIntoTemp(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	dir := t.TempDir()
	workspace := filepath.Join(dir, "repo")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	projects := filepath.Join(dir, "projects")
	slug := scan.Slug(workspace)
	folder := filepath.Join(projects, slug, "agent-transcripts", id)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(folder, id+".jsonl")
	body := []byte("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>先看这个仓库</user_query>\"}]}}\n{\"type\":\"turn_ended\",\"status\":\"success\"}\n")
	if err := os.WriteFile(transcript, body, 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "agent.log")
	bin := filepath.Join(dir, "cursor-agent")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n" +
		"echo '{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"收到\"}]}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	e := New(context.Background(), projects, bin, nil)
	e.workspaces = []scan.Workspace{{ID: slug, Path: workspace, Name: "repo"}}
	e.discovered = time.Now()
	e.cli = CLIReady
	e.Scan()

	done := make(chan msg.Result, 1)
	e.SetPublisher(func(v any) {
		if item, ok := v.(msg.Result); ok {
			done <- item
		}
	})
	e.Command(msg.Envelope{
		Type: "command", Command: "append", RequestID: "r2",
		SessionID: id, Prompt: "", Mode: "agent", Model: "grok-4.7",
		Attachments: []msg.Attachment{{
			Name: "note.txt", Mime: "text/plain",
			Data: base64.StdEncoding.EncodeToString([]byte("hello-attach")),
		}},
	})
	select {
	case result := <-done:
		if !result.OK {
			t.Fatalf("append: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result")
	}
	deadline := time.Now().Add(3 * time.Second)
	var args string
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(raw), attachDirName) {
			args = string(raw)
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(args, attachDirName) || !strings.Contains(args, "note.txt") {
		t.Fatalf("cli prompt missing attachment path: %s", args)
	}
	if !strings.Contains(args, attachRoot()) {
		t.Fatalf("attachment path is not under temp: %s", args)
	}
	entries, err := os.ReadDir(attachRoot())
	if err != nil || len(entries) != 1 {
		t.Fatalf("inbox %v %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(workspace, ".wslbridge-inbox")); !os.IsNotExist(err) {
		t.Fatalf("workspace inbox should stay empty: %v", err)
	}
	if _, err := os.Stat(filepath.Join(workspace, attachDirName)); !os.IsNotExist(err) {
		t.Fatalf("workspace inbox should stay empty: %v", err)
	}
}

func TestWindowsAppendDoesNotRunInWSL(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	dir := t.TempDir()
	workspace := filepath.Join(dir, "cursor-worker")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "e629c2b6-67d7-4fa9-aca5-c1897e89ab07"
	logPath := filepath.Join(dir, "agent.log")
	bin := filepath.Join(dir, "cursor-agent")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n" +
		"echo '{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"收到\"}]}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	e := New(context.Background(), filepath.Join(dir, "projects"), bin, nil)
	e.workspaces = []scan.Workspace{{ID: "d-cursor-worker", Path: workspace, Name: "cursor-worker", Host: "windows"}}
	e.discovered = time.Now()
	e.cli = CLIReady
	e.sessions[id] = &live{
		seen: map[string]struct{}{},
		session: msg.Session{
			ID: id, WorkspaceID: "d-cursor-worker", Title: "Agent Reach update",
			Status: "idle", Source: "windows",
		},
	}

	done := make(chan msg.Result, 1)
	e.SetPublisher(func(v any) {
		if item, ok := v.(msg.Result); ok {
			done <- item
		}
	})
	e.Command(msg.Envelope{
		Type: "command", Command: "append", RequestID: "r-win",
		SessionID: id, Prompt: "测试一下", Mode: "agent", Model: "grok-4.7",
	})
	select {
	case result := <-done:
		if result.OK || !strings.Contains(result.Detail, "Windows") {
			t.Fatalf("append: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result")
	}
	time.Sleep(200 * time.Millisecond)
	if raw, err := os.ReadFile(logPath); err == nil && len(raw) > 0 {
		t.Fatalf("windows session ran in WSL: %s", raw)
	}
}

func TestWindowsCreateDoesNotRunInWSL(t *testing.T) {
	dir := t.TempDir()
	workspace := filepath.Join(dir, "cursor-worker")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "agent.log")
	bin := filepath.Join(dir, "cursor-agent")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	e := New(context.Background(), filepath.Join(dir, "projects"), bin, nil)
	e.workspaces = []scan.Workspace{{ID: "d-cursor-worker", Path: workspace, Name: "cursor-worker", Host: "windows"}}
	e.cli = CLIReady

	done := make(chan msg.Result, 1)
	e.SetPublisher(func(v any) {
		if item, ok := v.(msg.Result); ok {
			done <- item
		}
	})
	e.Command(msg.Envelope{
		Type: "command", Command: "create", RequestID: "r-win-create",
		WorkspaceID: "d-cursor-worker", Prompt: "新建", Mode: "agent", Model: "grok-4.7",
	})
	select {
	case result := <-done:
		if result.OK || !strings.Contains(result.Detail, "Windows") {
			t.Fatalf("create: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result")
	}
	time.Sleep(200 * time.Millisecond)
	if raw, err := os.ReadFile(logPath); err == nil && len(raw) > 0 {
		t.Fatalf("windows create ran in WSL: %s", raw)
	}
}

func TestAppendEmptyModelKeepsSessionModel(t *testing.T) {
	t.Setenv("GROK_DAEMON_SESSIONS", t.TempDir())
	t.Setenv("GROK_DAEMON_SOCK", filepath.Join(t.TempDir(), "missing.sock"))
	dir := t.TempDir()
	workspace := filepath.Join(dir, "repo")
	if err := os.MkdirAll(workspace, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	projects := filepath.Join(dir, "projects")
	slug := scan.Slug(workspace)
	folder := filepath.Join(projects, slug, "agent-transcripts", id)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(folder, id+".jsonl")
	body := []byte("{\"role\":\"user\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"<user_query>先看这个仓库</user_query>\"}]}}\n{\"type\":\"turn_ended\",\"status\":\"success\"}\n")
	if err := os.WriteFile(transcript, body, 0o644); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "agent.log")
	bin := filepath.Join(dir, "cursor-agent")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\n" +
		"echo '{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"收到\"}]}}'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	e := New(context.Background(), projects, bin, nil)
	e.workspaces = []scan.Workspace{{ID: slug, Path: workspace, Name: "repo"}}
	e.discovered = time.Now()
	e.cli = CLIReady
	e.Scan()
	if e.sessions[id] == nil {
		t.Fatal("session missing")
	}
	e.sessions[id].session.Model = "cursor-grok-4.6-medium"
	e.sessions[id].parameters = []msg.Parameter{{ID: "reasoning_effort", Value: "medium"}}

	done := make(chan msg.Result, 1)
	e.SetPublisher(func(v any) {
		if item, ok := v.(msg.Result); ok {
			done <- item
		}
	})
	e.Command(msg.Envelope{
		Type: "command", Command: "append", RequestID: "r-default",
		SessionID: id, Prompt: "继续", Mode: "agent",
	})
	select {
	case result := <-done:
		if !result.OK || !strings.Contains(result.Detail, "cursor-grok-4.6-medium") {
			t.Fatalf("append: %+v", result)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no result")
	}
	deadline := time.Now().Add(3 * time.Second)
	var args string
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(logPath)
		if err == nil && strings.Contains(string(raw), "--resume "+id) {
			args = string(raw)
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !strings.Contains(args, "--model cursor-grok-4.6-medium") {
		t.Fatalf("empty model did not keep the session model: %s", args)
	}
	if strings.Contains(args, "grok-4.7") {
		t.Fatalf("empty model fell back to another default: %s", args)
	}
}
