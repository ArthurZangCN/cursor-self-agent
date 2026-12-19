package run

import (
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"wslbridge/internal/msg"
)

var choiceRE = regexp.MustCompile(`"([a-zA-Z0-9_-]+)"`)

// ModesFromHelp reads cursor-agent --help. Agent is the default and is not a --mode choice.
// This CLI's help says: choices: "plan", "ask".
func ModesFromHelp(text string) []string {
	out := []string{"agent"}
	seen := map[string]bool{"agent": true}
	i := strings.Index(text, "choices:")
	if i < 0 {
		return append(out, "plan", "ask")
	}
	line := text[i:]
	if n := strings.IndexByte(line, '\n'); n >= 0 {
		line = line[:n]
	}
	for _, match := range choiceRE.FindAllStringSubmatch(line, -1) {
		mode := match[1]
		if mode == "" || seen[mode] {
			continue
		}
		seen[mode] = true
		out = append(out, mode)
	}
	if len(out) == 1 {
		return append(out, "plan", "ask")
	}
	return out
}

// DetectModes asks the local cursor-agent which --mode values it accepts.
func DetectModes(bin string) []string {
	if bin == "" {
		bin = "cursor-agent"
	}
	out, err := exec.Command(bin, "--help").CombinedOutput()
	if err != nil && len(out) == 0 {
		return []string{"agent", "plan", "ask"}
	}
	return ModesFromHelp(string(out))
}

// ReadCursorModels reads the model and its saved parameters from cli-config.json.
// It does not return account or credential fields from that file.
func ReadCursorModels(path string) []msg.Model {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var doc struct {
		Model struct {
			ModelID     string `json:"modelId"`
			DisplayName string `json:"displayName"`
		} `json:"model"`
		Selected struct {
			ModelID    string          `json:"modelId"`
			Parameters []msg.Parameter `json:"parameters"`
		} `json:"selectedModel"`
		Saved map[string][]msg.Parameter `json:"modelParameters"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	byID := map[string]*msg.Model{}
	add := func(id, name string) *msg.Model {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
		}
		if existing, ok := byID[id]; ok {
			if existing.Name == "" || existing.Name == id {
				if strings.TrimSpace(name) != "" {
					existing.Name = name
				}
			}
			return existing
		}
		if strings.TrimSpace(name) == "" {
			name = id
		}
		item := msg.Model{ID: id, Name: name}
		byID[id] = &item
		return byID[id]
	}
	selectedID := doc.Selected.ModelID
	if selectedID == "" {
		selectedID = doc.Model.ModelID
	}
	selected := add(selectedID, doc.Model.DisplayName)
	if selected != nil && selectedID == doc.Model.ModelID && doc.Model.DisplayName != "" {
		selected.Name = doc.Model.DisplayName
	}
	for id, params := range doc.Saved {
		item := add(id, "")
		if item == nil {
			continue
		}
		item.Parameters = normalizeParameters(params)
	}
	if selected != nil && len(doc.Selected.Parameters) > 0 {
		selected.Parameters = normalizeParameters(doc.Selected.Parameters)
	}
	var out []msg.Model
	if selected != nil {
		out = append(out, *selected)
	}
	for id, item := range byID {
		if selected != nil && id == selected.ID {
			continue
		}
		out = append(out, *item)
	}
	return out
}

func normalizeParameters(in []msg.Parameter) []msg.Parameter {
	var out []msg.Parameter
	for _, param := range in {
		param.ID = strings.TrimSpace(param.ID)
		param.Value = strings.TrimSpace(param.Value)
		if param.ID == "" {
			continue
		}
		if param.Name == "" {
			param.Name = param.ID
		}
		if len(param.Options) == 0 && (param.Value == "true" || param.Value == "false") {
			param.Options = []string{"true", "false"}
		}
		out = append(out, param)
	}
	return out
}

// OverlayCursorModel returns a copy of cli-config with the selected model and
// parameters replaced. Every other field, including credentials, is left as it was.
func OverlayCursorModel(original []byte, model string, params []msg.Parameter) ([]byte, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(original, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	selected := struct {
		ModelID    string          `json:"modelId"`
		Parameters []msg.Parameter `json:"parameters"`
	}{ModelID: model, Parameters: params}
	rawSel, err := json.Marshal(selected)
	if err != nil {
		return nil, err
	}
	doc["selectedModel"] = rawSel
	saved := map[string]json.RawMessage{}
	if existing := doc["modelParameters"]; len(existing) > 0 {
		_ = json.Unmarshal(existing, &saved)
	}
	if saved == nil {
		saved = map[string]json.RawMessage{}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	saved[model] = rawParams
	rawSaved, err := json.Marshal(saved)
	if err != nil {
		return nil, err
	}
	doc["modelParameters"] = rawSaved
	return json.Marshal(doc)
}

// WithCursorModel runs fn while cli-config.json points at model and params, then restores the file bytes.
func WithCursorModel(configPath, model string, params []msg.Parameter, fn func() error) error {
	if model == "" || configPath == "" {
		return fn()
	}
	original, err := os.ReadFile(configPath)
	if err != nil {
		return fn()
	}
	updated, err := OverlayCursorModel(original, model, params)
	if err != nil {
		return fn()
	}
	if jsonEqual(original, updated) {
		return fn()
	}
	if err := os.WriteFile(configPath, updated, 0o600); err != nil {
		return fn()
	}
	defer func() { _ = os.WriteFile(configPath, original, 0o600) }()
	return fn()
}

func jsonEqual(a, b []byte) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return string(a) == string(b)
	}
	lb, err1 := json.Marshal(left)
	rb, err2 := json.Marshal(right)
	return err1 == nil && err2 == nil && string(lb) == string(rb)
}
