package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wslbridge/internal/msg"
)

func TestModesFromHelp(t *testing.T) {
	text := `Start in the given execution mode. plan: read-only. ask: Q&A. (choices: "plan", "ask")`
	got := strings.Join(ModesFromHelp(text), ",")
	if got != "agent,plan,ask" {
		t.Fatalf("%s", got)
	}
	debug := `choices: "plan", "ask", "debug"`
	if !strings.Contains(strings.Join(ModesFromHelp(debug), ","), "debug") {
		t.Fatal(ModesFromHelp(debug))
	}
}

func TestReadCursorModelsSkipsCredentials(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cli-config.json")
	body := []byte(`{
	  "authInfo": {"email": "person@example.com", "token": "secret-value"},
	  "model": {"modelId": "composer-2", "displayName": "Composer 2 Fast"},
	  "selectedModel": {"modelId": "composer-2", "parameters": [{"id": "fast", "value": "true"}]},
	  "modelParameters": {"composer-2": [{"id": "fast", "value": "true"}]}
	}`)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	models := ReadCursorModels(path)
	if len(models) != 1 || models[0].ID != "composer-2" || models[0].Name != "Composer 2 Fast" {
		t.Fatalf("%+v", models)
	}
	if len(models[0].Parameters) != 1 || models[0].Parameters[0].ID != "fast" {
		t.Fatalf("%+v", models[0].Parameters)
	}
	if len(models[0].Parameters[0].Options) != 2 {
		t.Fatalf("options %+v", models[0].Parameters[0].Options)
	}
	encoded := models[0].ID + models[0].Name + models[0].Parameters[0].Value
	if strings.Contains(encoded, "secret-value") || strings.Contains(encoded, "person@example.com") {
		t.Fatal("credential leaked into model catalog")
	}
}

func TestOverlayKeepsOtherFields(t *testing.T) {
	original := []byte(`{"authInfo":{"token":"secret-value"},"selectedModel":{"modelId":"old","parameters":[]}}`)
	updated, err := OverlayCursorModel(original, "composer-2", []msg.Parameter{{ID: "fast", Name: "fast", Value: "false"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(updated), `"token":"secret-value"`) {
		t.Fatalf("auth field changed: %s", updated)
	}
	if !strings.Contains(string(updated), "composer-2") || !strings.Contains(string(updated), "false") {
		t.Fatalf("%s", updated)
	}
}
