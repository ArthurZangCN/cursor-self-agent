package hub

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"wslbridge/internal/msg"
)

func TestPhoneReceivesSnapshotAndEvents(t *testing.T) {
	h := New()
	node := make(chan []byte, 4)
	h.SetNode(func(b []byte) { node <- b })
	phone := make(chan []byte, 4)
	h.FromNode(must(msg.Envelope{Type: "snapshot", CLI: "logged_out", CLIDetail: "需要登录"}))
	h.AddPhone(phone)
	got := recvUntil(t, phone, "snapshot")
	var snap msg.Envelope
	if json.Unmarshal(got, &snap) != nil || snap.CLI != "logged_out" {
		t.Fatalf("snap %s", got)
	}
	h.FromNode(must(msg.Envelope{Type: "event", Event: &msg.Event{ID: "1", SessionID: "s", Kind: "tool", Text: "Read a.go"}}))
	ev := recv(t, phone)
	if !json.Valid(ev) || len(ev) == 0 {
		t.Fatal(ev)
	}
	h.FromPhone([]byte(`{"type":"watch","sessionId":"s"}`), func(b []byte) {
		phone <- b
	})
	hist := recv(t, phone)
	if !contains(string(hist), "Read a.go") {
		t.Fatalf("history %s", hist)
	}
	select {
	case <-node:
	case <-time.After(time.Second):
		t.Fatal("watch was not forwarded")
	}
}

func TestHistoryIsNotBuriedBySnapshots(t *testing.T) {
	h := New()
	phone := make(chan []byte, 1)
	h.AddPhone(phone)
	for i := 0; i < 30; i++ {
		h.FromNode(must(msg.Envelope{Type: "snapshot", CLIDetail: "snap"}))
	}
	h.FromNode(must(msg.Envelope{Type: "history", SessionID: "s", Events: []msg.Event{{
		ID: "1", SessionID: "s", Kind: "user", Text: "hello idle",
	}}}))
	deadline := time.After(2 * time.Second)
	for n := 0; n < 6; n++ {
		select {
		case b := <-phone:
			if bytes.Contains(b, []byte("hello idle")) {
				return
			}
		case <-deadline:
			t.Fatalf("history missing after %d messages", n)
		}
	}
	t.Fatal("history was behind the snapshots")
}

func must(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func TestPresenceSaysWhenNodeDrops(t *testing.T) {
	h := New()
	phone := make(chan []byte, 4)
	h.AddPhone(phone)
	first := recvUntil(t, phone, "presence")
	if !bytes.Contains(first, []byte(`"node":false`)) {
		t.Fatalf("initial %s", first)
	}
	h.SetNode(func([]byte) {})
	up := recvUntil(t, phone, "presence")
	if !bytes.Contains(up, []byte(`"node":true`)) {
		t.Fatalf("up %s", up)
	}
	h.SetNode(nil)
	down := recvUntil(t, phone, "presence")
	if !bytes.Contains(down, []byte(`"node":false`)) {
		t.Fatalf("down %s", down)
	}
}

func recvUntil(t *testing.T, ch chan []byte, typ string) []byte {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		select {
		case b := <-ch:
			var env msg.Envelope
			if json.Unmarshal(b, &env) == nil && env.Type == typ {
				return b
			}
		case <-deadline:
			t.Fatalf("missing %s", typ)
			return nil
		}
	}
}

func recv(t *testing.T, ch chan []byte) []byte {
	t.Helper()
	select {
	case b := <-ch:
		return b
	case <-time.After(time.Second):
		t.Fatal("timeout")
		return nil
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || index(s, sub) >= 0)
}

func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
