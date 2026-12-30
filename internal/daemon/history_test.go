package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryReadsDaemonSession(t *testing.T) {
	id := strings.TrimSpace(os.Getenv("GROK_TEST_SESSION"))
	if id == "" || !HasStore(id) {
		t.Skip("set GROK_TEST_SESSION to a local daemon session")
	}
	tr, err := History(id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var sawUser, sawReply bool
	for _, ev := range tr.Events {
		if ev.Kind == "user" && strings.Contains(ev.Text, "模型验证") {
			sawUser = true
		}
		if ev.Kind == "assistant" && strings.Contains(ev.Text, "收到") {
			sawReply = true
		}
	}
	if !sawUser || !sawReply {
		t.Fatalf("daemon history missing inject turn: %+v", tr.Events)
	}
}

func TestJSONLLineWrapsDaemonContent(t *testing.T) {
	line, ok := jsonlLine("agentHost:prompt:000000000007", []byte(`{"role":"user","content":[{"type":"text","text":"<user_query>你好</user_query>"}]}`))
	if !ok || !strings.Contains(line, `"message"`) || !strings.Contains(line, `"promptKey"`) {
		t.Fatalf("wrap: %v %s", ok, line)
	}
}

func TestAllowedModel(t *testing.T) {
	if !AllowedModel("grok-4.7") || !AllowedModel("composer-2.5-fast") || !AllowedModel("cursor-grok-4.6-medium") {
		t.Fatal("grok and composer should be allowed")
	}
	if AllowedModel("claude-opus-5") || AllowedModel("gpt-6.2-sol") || AllowedModel("default") {
		t.Fatal("other models must stay off the relay")
	}
}

func TestHistoryTailIsFasterThanFullDump(t *testing.T) {
	id := strings.TrimSpace(os.Getenv("GROK_TEST_SESSION"))
	if id == "" || !HasStore(id) {
		t.Skip("set GROK_TEST_SESSION to a local daemon session")
	}
	start := time.Now()
	tr, err := HistoryTail(id, time.Now(), 40)
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Events) == 0 {
		t.Fatal("tail history empty")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("tail history too slow: %s", time.Since(start))
	}
}

func TestCatalogModelMapsRuntimeNames(t *testing.T) {
	id, params := CatalogModel("cursor-grok-4.6-medium")
	if id != "grok-4.6" || len(params) < 1 || params[0].ID != "effort" || params[0].Value != "medium" {
		t.Fatalf("4.6 medium: %s %+v", id, params)
	}
	id, params = CatalogModel("grok-4.7-high")
	if id != "grok-4.7" || len(params) < 1 || params[0].Value != "high" {
		t.Fatalf("4.7 high: %s %+v", id, params)
	}
	id, params = CatalogModel("composer-2.5-fast")
	if id != "composer-2.5" || len(params) != 1 || params[0].Value != "true" {
		t.Fatalf("composer fast: %s %+v", id, params)
	}
	if id, _ := CatalogModel("claude-sonnet-5-6-medium"); id != "" {
		t.Fatalf("other model leaked: %s", id)
	}
}

func TestHasStoreMissing(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GROK_DAEMON_SESSIONS", dir)
	if HasStore("missing") {
		t.Fatal("missing store")
	}
	if err := os.MkdirAll(filepath.Join(dir, "abc"), 0o755); err != nil {
		t.Fatal(err)
	}
}
