package run

import (
	"encoding/base64"
	"fmt"
	"testing"
	"time"
)

func TestPrintArgs(t *testing.T) {
	args := PrintArgs("/work", "sid", "hello", "plan", "grok-4.7", true)
	got := stringsJoin(args)
	for _, want := range []string{"--print", "--mode plan", "--model grok-4.7", "--force", "--resume sid", "-- hello"} {
		if !contains(got, want) {
			t.Fatalf("missing %s in %s", want, got)
		}
	}
	agent := stringsJoin(PrintArgs("/work", "", "hello", "agent", "", false))
	if contains(agent, "--mode") || contains(agent, "--force") || !contains(agent, "--sandbox enabled") {
		t.Fatalf("agent mode should be sandboxed without --force: %s", agent)
	}
}

func TestAccessTokenUsable(t *testing.T) {
	if accessTokenUsable("not-a-jwt", time.Minute) {
		t.Fatal("opaque token")
	}
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + fmt.Sprint(time.Now().Add(2*time.Hour).Unix()) + `}`))
	if !accessTokenUsable(header+"."+payload+".sig", 10*time.Minute) {
		t.Fatal("fresh jwt")
	}
	payload = base64.RawURLEncoding.EncodeToString([]byte(`{"exp":` + fmt.Sprint(time.Now().Add(2*time.Minute).Unix()) + `}`))
	if accessTokenUsable(header+"."+payload+".sig", 10*time.Minute) {
		t.Fatal("expiring jwt")
	}
}

func TestAuthAndModels(t *testing.T) {
	if !IsAuthError("Error: Authentication required. Please run 'agent login' first") {
		t.Fatal("auth")
	}
	if IsAuthError("开始执行") {
		t.Fatal("false auth")
	}
	if LoggedInText("Not logged in") || !LoggedInText("Logged in as someone") {
		t.Fatal("status text")
	}
	if !contains(ExtractLoginURL("open https://cursor.com/loginDeepControl?challenge=abc&uuid=1&mode=login"), "loginDeepControl") {
		t.Fatal("login url")
	}
	models := ParseIDEModels(`{"availableDefaultModels2":[
		{"name":"grok-4.7","clientDisplayName":"Grok 4.7","supportsAgent":true,"defaultOn":true,"parameterDefinitions":[{"id":"fast","name":"Fast","parameterType":{"booleanParameter":{"values":[{"value":"false"},{"value":"true"}]}}}]},
		{"name":"composer-2.5","clientDisplayName":"Composer 2.5","supportsAgent":true,"defaultOn":false,"parameterDefinitions":[{"id":"fast","name":"Fast","parameterType":{"booleanParameter":{"values":[{"value":"false"},{"value":"true"}]}}}]},
		{"name":"hidden","clientDisplayName":"Hidden","supportsAgent":true,"defaultOn":false}
	]}`)
	if len(models) != 2 || models[0].ID != "grok-4.7" || models[1].ID != "composer-2.5" {
		t.Fatalf("%+v", models)
	}
	if len(models[0].Parameters) != 1 || models[0].Parameters[0].Value != "false" {
		t.Fatalf("params %+v", models[0].Parameters)
	}
	parsed := ParseModels("No models available for this account.\n\ngrok-4.7 - Grok 4.7\n")
	if len(parsed) != 1 || parsed[0][0] != "grok-4.7" {
		t.Fatalf("%v", parsed)
	}
}

func TestSummarizeStream(t *testing.T) {
	kind, text, ok := SummarizeStream(`{"type":"assistant","message":{"content":[{"type":"text","text":"pong"}]}}`)
	if !ok || kind != "assistant" || text != "pong" {
		t.Fatalf("%s %s %v", kind, text, ok)
	}
	events := StreamEvents(`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"先读文件"},{"type":"text","text":"读完了。[REDACTED]"}]}}`)
	if len(events) != 2 || events[0].Kind != "thought" || events[1].Text != "读完了。" {
		t.Fatalf("%+v", events)
	}
	kind, text, ok = SummarizeStream(`{"type":"tool_call","subtype":"started","tool_call":{"readToolCall":{"args":{"path":"store_node.go"}}}}`)
	if !ok || kind != "tool" || !contains(text, "Read") || !contains(text, "store_node.go") {
		t.Fatalf("tool %s %s %v", kind, text, ok)
	}
	if _, _, ok = SummarizeStream(`{"type":"result","subtype":"success","result":"pong"}`); ok {
		t.Fatal("final result should not repeat the assistant reply")
	}
	if _, _, ok = SummarizeStream(`{"type":"user","message":{"content":[{"type":"text","text":"hi"}]}}`); ok {
		t.Fatal("user echo")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func stringsJoin(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}
