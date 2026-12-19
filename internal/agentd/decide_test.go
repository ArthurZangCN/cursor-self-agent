package agentd

import (
	"strings"
	"testing"
	"time"
)

func TestTurnIsLive(t *testing.T) {
	if turnIsLive("idle", "running", 30*time.Second) {
		t.Fatal("stale hook must not keep the turn live")
	}
	if !turnIsLive("idle", "running", 5*time.Second) {
		t.Fatal("fresh hook is live")
	}
	if !turnIsLive("running", "idle", time.Minute) {
		t.Fatal("transcript running is live")
	}
	if turnIsLive("idle", "idle", 0) {
		t.Fatal("idle")
	}
}

func TestDecide(t *testing.T) {
	action, prefer, detail := Decide(true, "ide", "agent", "", CLIUnknown)
	if action != ActSteer || prefer || detail == "" {
		t.Fatalf("running ide steer: %v %v %s", action, prefer, detail)
	}
	action, prefer, _ = Decide(true, "ide", "plan", "composer-2", CLIReady)
	if action != ActSteer || prefer {
		t.Fatalf("running stays steer: %v %v", action, prefer)
	}
	action, prefer, detail = Decide(false, "ide", "agent", "", CLILoggedOut)
	if action != ActLogin || detail == "" {
		t.Fatalf("idle ide needs login: %v %v %s", action, prefer, detail)
	}
	action, prefer, detail = Decide(false, "ide", "agent", "grok-4.7", CLIReady)
	if action != ActCLI || prefer || !strings.Contains(detail, "grok-4.7") {
		t.Fatalf("idle ide runs the chosen model: %v %v %s", action, prefer, detail)
	}
	action, _, detail = Decide(false, "cli", "agent", "", CLILoggedOut)
	if action != ActLogin || detail == "" {
		t.Fatalf("cli login: %v %s", action, detail)
	}
	action, prefer, _ = Decide(false, "cli", "ask", "", CLIUnknown)
	if action != ActCLI || prefer {
		t.Fatalf("idle try cli: %v %v", action, prefer)
	}
}
