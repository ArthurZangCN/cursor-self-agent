package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wslbridge/internal/msg"
)

const defaultTimeout = 15 * time.Second

// AllowedModel keeps the phone relay on Grok and Composer only.
// Grok 4.5 and 4.6 ids from cursor-agent start with cursor-grok-.
func AllowedModel(id string) bool {
	id = strings.ToLower(strings.TrimSpace(id))
	return strings.HasPrefix(id, "grok") || strings.HasPrefix(id, "cursor-grok") || strings.HasPrefix(id, "composer")
}

// Sock is the agent-host daemon socket used by the local Grok/Cursor host.
func Sock() string {
	if p := strings.TrimSpace(os.Getenv("GROK_DAEMON_SOCK")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".grok", "agent-host-daemon", "daemon.sock")
}

// SessionsDir is where the daemon stores one sqlite database per session.
func SessionsDir() string {
	if p := strings.TrimSpace(os.Getenv("GROK_DAEMON_SESSIONS")); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".grok", "agent-host-daemon", "sessions")
}

// SessionRoots includes the local daemon store and any mounted Windows stores.
func SessionRoots() []string {
	var out []string
	if dir := SessionsDir(); dir != "" {
		out = append(out, dir)
	}
	if strings.TrimSpace(os.Getenv("GROK_DAEMON_SESSIONS")) != "" {
		return out
	}
	for _, item := range scanWindowsSessions() {
		out = append(out, item)
	}
	return out
}

func scanWindowsSessions() []string {
	entries, err := os.ReadDir("/mnt/c/Users")
	if err != nil {
		return nil
	}
	var out []string
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		name := strings.ToLower(ent.Name())
		if name == "public" || name == "default" || name == "default user" || name == "all users" {
			continue
		}
		dir := filepath.Join("/mnt/c/Users", ent.Name(), ".grok", "agent-host-daemon", "sessions")
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			out = append(out, dir)
		}
	}
	return out
}

var (
	sessionDirMu    sync.Mutex
	sessionDirCache = map[string]string{}
)

func sessionDir(sessionID string) string {
	sessionDirMu.Lock()
	if dir, ok := sessionDirCache[sessionID]; ok {
		sessionDirMu.Unlock()
		return dir
	}
	sessionDirMu.Unlock()
	for _, root := range SessionRoots() {
		dir := filepath.Join(root, sessionID)
		if _, err := os.Stat(filepath.Join(dir, "session.sqlite")); err == nil {
			sessionDirMu.Lock()
			sessionDirCache[sessionID] = dir
			sessionDirMu.Unlock()
			return dir
		}
	}
	if dir := SessionsDir(); dir != "" {
		return filepath.Join(dir, sessionID)
	}
	return sessionID
}

// Available reports whether the local daemon socket is present.
func Available() bool {
	sock := Sock()
	if sock == "" {
		return false
	}
	info, err := os.Stat(sock)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

type Client struct {
	sock   string
	client *http.Client
}

func New() *Client {
	sock := Sock()
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	return &Client{
		sock: sock,
		client: &http.Client{
			Timeout: defaultTimeout,
			Transport: &http.Transport{
				Protocols: protocols,
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					var d net.Dialer
					return d.DialContext(ctx, "unix", sock)
				},
			},
		},
	}
}

func (c *Client) Call(ctx context.Context, method string, req any, resp any) error {
	if c == nil || c.sock == "" {
		return fmt.Errorf("daemon socket missing")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/agent.v1.AgentHostService/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpResp, err := c.client.Do(httpReq)
	if err != nil {
		return err
	}
	defer httpResp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(httpResp.Body, 8<<20))
	if err != nil {
		return err
	}
	if httpResp.StatusCode >= 300 {
		return fmt.Errorf("daemon %s: HTTP %d %s", method, httpResp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if resp == nil {
		return nil
	}
	if err := json.Unmarshal(raw, resp); err != nil {
		return fmt.Errorf("daemon %s: %w", method, err)
	}
	var fail struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &fail) == nil && fail.Code != "" && fail.Message != "" {
		return fmt.Errorf("daemon %s: %s", method, fail.Message)
	}
	return nil
}

type Session struct {
	SessionID       string `json:"sessionId"`
	Status          string `json:"status"`
	Title           string `json:"title"`
	UpdatedAt       string `json:"updatedAt"`
	RunningTurnID   string `json:"runningTurnId"`
	LastTurnOutcome string `json:"lastTurnOutcome"`
	RequestedModel  *struct {
		ModelID    string `json:"modelId"`
		Parameters []struct {
			ID    string `json:"id"`
			Value string `json:"value"`
		} `json:"parameters"`
	} `json:"requestedModel"`
	Workspace *struct {
		WorkspacePaths []string `json:"workspacePaths"`
	} `json:"workspace"`
}

func (s Session) Running() bool {
	return strings.Contains(s.Status, "RUNNING")
}

func (s Session) ModelID() string {
	if s.RequestedModel == nil {
		return ""
	}
	return s.RequestedModel.ModelID
}

func (s Session) Parameters() []msg.Parameter {
	if s.RequestedModel == nil {
		return nil
	}
	var out []msg.Parameter
	for _, param := range s.RequestedModel.Parameters {
		if param.ID == "" {
			continue
		}
		out = append(out, msg.Parameter{ID: param.ID, Value: param.Value})
	}
	return out
}

func (c *Client) ListSessions(ctx context.Context) ([]Session, error) {
	var resp struct {
		Sessions []Session `json:"sessions"`
	}
	if err := c.Call(ctx, "ListSessions", map[string]any{"allWorkspaces": true}, &resp); err != nil {
		return nil, err
	}
	return resp.Sessions, nil
}

func (c *Client) HasSession(ctx context.Context, id string) bool {
	if id == "" || !Available() {
		return false
	}
	var resp struct {
		Exists bool `json:"exists"`
	}
	if err := c.Call(ctx, "HasSession", map[string]string{"sessionId": id}, &resp); err != nil {
		return false
	}
	return resp.Exists
}

func (c *Client) Session(ctx context.Context, id string) (Session, bool) {
	list, err := c.ListSessions(ctx)
	if err != nil {
		return Session{}, false
	}
	for _, item := range list {
		if item.SessionID == id {
			return item, true
		}
	}
	return Session{}, false
}

type Model struct {
	ModelID     string `json:"modelId"`
	DisplayName string `json:"displayName"`
	Parameters  []struct {
		ID          string `json:"id"`
		DisplayName string `json:"displayName"`
		IsBoolean   bool   `json:"isBoolean"`
		Options     []struct {
			Value       string `json:"value"`
			DisplayName string `json:"displayName"`
		} `json:"options"`
	} `json:"parameters"`
}

func (c *Client) ListModels(ctx context.Context) ([]msg.Model, string, error) {
	var resp struct {
		Models         []Model `json:"models"`
		DefaultModelID string  `json:"defaultModelId"`
	}
	if err := c.Call(ctx, "ListModels", map[string]any{"refresh": true}, &resp); err != nil {
		return nil, "", err
	}
	out := make([]msg.Model, 0, len(resp.Models))
	for _, item := range resp.Models {
		id := strings.TrimSpace(item.ModelID)
		if id == "" || id == "default" || !AllowedModel(id) {
			continue
		}
		name := strings.TrimSpace(item.DisplayName)
		if name == "" {
			name = id
		}
		model := msg.Model{ID: id, Name: name}
		for _, param := range item.Parameters {
			p := msg.Parameter{ID: param.ID, Name: param.DisplayName}
			for _, opt := range param.Options {
				if opt.Value != "" {
					p.Options = append(p.Options, opt.Value)
				}
			}
			if len(p.Options) > 0 {
				p.Value = p.Options[0]
			}
			if param.IsBoolean {
				p.Value = "false"
			}
			if p.ID != "" {
				model.Parameters = append(model.Parameters, p)
			}
		}
		out = append(out, model)
	}
	return out, resp.DefaultModelID, nil
}

type SendResult struct {
	TurnID      string `json:"turnId"`
	DeliveredAs string `json:"deliveredAs"`
}

// CreateSession asks the local Cursor session service to open a host-native session.
// Cursor lists these sessions. The caller supplies the id.
func (c *Client) CreateSession(ctx context.Context, sessionID string, workspacePaths []string) error {
	if strings.TrimSpace(sessionID) == "" {
		return fmt.Errorf("session id missing")
	}
	if len(workspacePaths) == 0 {
		return fmt.Errorf("workspace path missing")
	}
	req := map[string]any{
		"sessionId": sessionID,
		"sessionOptions": map[string]any{
			"workspacePaths": workspacePaths,
		},
		"local": map[string]any{},
	}
	return c.Call(ctx, "CreateSession", req, nil)
}

func (c *Client) SendMessage(ctx context.Context, sessionID, text, modelID string, params []msg.Parameter) (SendResult, error) {
	req := map[string]any{
		"sessionId": sessionID,
		"text":      text,
	}
	if modelID != "" {
		req["modelId"] = modelID
		requested := map[string]any{"modelId": modelID}
		if len(params) > 0 {
			var values []map[string]string
			for _, param := range params {
				if param.ID == "" {
					continue
				}
				values = append(values, map[string]string{"id": param.ID, "value": param.Value})
			}
			if len(values) > 0 {
				requested["parameters"] = values
			}
		}
		req["requestedModel"] = requested
	}
	var resp SendResult
	if err := c.Call(ctx, "SendMessage", req, &resp); err != nil {
		return SendResult{}, err
	}
	if resp.TurnID == "" {
		return resp, fmt.Errorf("daemon SendMessage returned no turn")
	}
	return resp, nil
}
