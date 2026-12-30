package agentd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"wslbridge/internal/daemon"
	"wslbridge/internal/msg"
	"wslbridge/internal/run"
	"wslbridge/internal/scan"
)

// Engine watches local Cursor sessions and carries out phone commands.
type Engine struct {
	mu           sync.Mutex
	projects     string
	projectRoots []string
	windows      []scan.WindowsCursor
	bin          string
	searchRoots  []string
	workspaces   []scan.Workspace
	groups       []scan.CodeWorkspace
	usage        *msg.Usage
	usageAt      time.Time
	extra        []string
	sessions     map[string]*live
	order        []string
	models       []msg.Model
	modes        []string
	cli          CLIState
	cliDetail    string
	pub          func(any)
	pending      []any
	runs         map[string]context.CancelFunc
	discovered   time.Time
	lastSnap     []byte
	sessionLimit map[string]int
	loginMu      sync.Mutex
	loginWait    chan struct{}
	loginURL     string
	loginErr     error
	seq          atomic.Uint64
	ctx          context.Context
}

type live struct {
	session    msg.Session
	events     []msg.Event
	seen       map[string]struct{}
	queue      []item
	path       string
	size       int64
	mtime      int64
	hookStatus string
	hookAt     int64
	steer      string
	parameters []msg.Parameter
}

type item struct {
	prompt     string
	mode       string
	model      string
	parameters []msg.Parameter
	force      bool
	preferCLI  bool
	requestID  string
}

func New(ctx context.Context, projects, bin string, searchRoots []string) *Engine {
	if bin == "" {
		bin = "cursor-agent"
	}
	return &Engine{
		ctx:          ctx,
		projects:     projects,
		projectRoots: []string{projects},
		bin:          bin,
		searchRoots:  append([]string(nil), searchRoots...),
		sessions:     map[string]*live{},
		runs:         map[string]context.CancelFunc{},
		modes:        []string{"agent", "plan", "ask"},
		cliDetail:    "已有会话和新建会话都通过本机 Cursor 会话服务处理。",
	}
}

// EnableWindows adds mounted Windows Cursor profiles to the scan.
func (e *Engine) EnableWindows(items []scan.WindowsCursor) {
	e.mu.Lock()
	e.windows = append([]scan.WindowsCursor(nil), items...)
	roots := []string{e.projects}
	for _, item := range items {
		if item.Projects != "" {
			roots = append(roots, item.Projects)
		}
		if item.Home != "" {
			e.searchRoots = append(e.searchRoots, item.Home)
		}
	}
	e.projectRoots = roots
	e.discovered = time.Time{}
	e.mu.Unlock()
}

// RefreshUsage reloads current-period model usage for the phone.
func (e *Engine) RefreshUsage() {
	usage, err := run.CurrentUsage(e.ctx)
	e.mu.Lock()
	if err == nil {
		copied := usage
		e.usage = &copied
		e.usageAt = time.Now()
	}
	e.mu.Unlock()
	if err == nil {
		e.emitSnapshot()
	}
}

// SetModes records the modes this terminal's cursor-agent accepts.
func (e *Engine) SetModes(modes []string) {
	if len(modes) == 0 {
		return
	}
	e.mu.Lock()
	e.modes = append([]string(nil), modes...)
	e.mu.Unlock()
	e.emitSnapshot()
}

// LoadLocalModels reads the terminal's saved model and its editable parameters.
func (e *Engine) LoadLocalModels() {
	for _, model := range run.ReadCursorModels(cursorConfigPath()) {
		e.mu.Lock()
		e.mergeModelLocked(model)
		e.mu.Unlock()
	}
	e.emitSnapshot()
}

// SetPublisher receives snapshots, events, histories, and results. Nil pauses output.
func (e *Engine) SetPublisher(pub func(any)) {
	e.mu.Lock()
	e.pub = pub
	pending := e.pending
	e.pending = nil
	e.mu.Unlock()
	if pub == nil {
		e.mu.Lock()
		e.pending = append(pending, e.pending...)
		e.mu.Unlock()
		return
	}
	for _, item := range pending {
		pub(item)
	}
	e.emit(e.Snapshot())
}

func (e *Engine) emit(v any) {
	e.mu.Lock()
	pub := e.pub
	if pub == nil {
		e.pending = append(e.pending, v)
		if len(e.pending) > 500 {
			e.pending = e.pending[len(e.pending)-500:]
		}
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()
	pub(v)
}

// Scan reloads workspaces and transcripts.
func (e *Engine) Scan() {
	e.mu.Lock()
	needDiscover := e.discovered.IsZero() || time.Since(e.discovered) > 5*time.Minute
	extra := append([]string{}, e.extra...)
	roots := append([]string(nil), e.searchRoots...)
	e.mu.Unlock()
	if needDiscover {
		e.mu.Lock()
		projectRoots := append([]string(nil), e.projectRoots...)
		windows := append([]scan.WindowsCursor(nil), e.windows...)
		e.mu.Unlock()
		if len(projectRoots) == 0 {
			projectRoots = []string{e.projects}
		}
		extra = append(extra, scan.TerminalCWDs(e.projects)...)
		found := scan.Discover(e.projects, extra, roots)
		for _, item := range windows {
			found = append(found, scan.DiscoverWindows(item.Projects, item.Storage, append(roots, item.Home))...)
		}
		e.mu.Lock()
		e.workspaces = found
		e.projectRoots = projectRoots
		e.discovered = time.Now()
		e.mu.Unlock()
	}
	e.mu.Lock()
	workspaces := append([]scan.Workspace(nil), e.workspaces...)
	projectRoots := append([]string(nil), e.projectRoots...)
	e.mu.Unlock()
	if len(projectRoots) == 0 {
		projectRoots = []string{e.projects}
	}

	for _, ws := range workspaces {
		for _, projectsDir := range projectRoots {
			root := filepath.Join(projectsDir, ws.ID, "agent-transcripts")
			entries, err := os.ReadDir(root)
			if err != nil {
				continue
			}
			for _, ent := range entries {
				if !ent.IsDir() {
					continue
				}
				id := ent.Name()
				path := filepath.Join(root, id, id+".jsonl")
				info, err := os.Stat(path)
				if err != nil {
					continue
				}
				e.observeFile(ws, id, path, info)
			}
		}
	}
	e.observeStores()
	e.mu.Lock()
	current := append([]scan.Workspace(nil), e.workspaces...)
	e.mu.Unlock()
	groups := scan.LoadCodeWorkspaces(current)
	e.mu.Lock()
	e.groups = groups
	e.mu.Unlock()
	e.overlayDaemon()
	e.overlayStoreTitles()
	e.emitSnapshot()
}

const storeLiveWindow = 2 * time.Minute

// observeStores lists daemon sessions that never wrote an IDE jsonl transcript.
func (e *Engine) observeStores() {
	now := time.Now()
	for _, item := range daemon.ListStores() {
		if item.Archived || item.ID == "" || len(item.WorkspacePaths) == 0 {
			continue
		}
		e.mu.Lock()
		ws := e.matchStoreWorkspaceLocked(item.WorkspacePaths)
		if ws.ID == "" {
			e.mu.Unlock()
			continue
		}
		found := false
		for _, existing := range e.workspaces {
			if existing.ID == ws.ID {
				found = true
				break
			}
		}
		if !found {
			e.workspaces = append(e.workspaces, ws)
		}
		lv := e.sessions[item.ID]
		if lv == nil {
			title := item.Title
			if title == "" {
				title = item.ID
				if len(title) > 8 {
					title = title[:8]
				}
			}
			lv = &live{seen: map[string]struct{}{}, session: msg.Session{
				ID: item.ID, WorkspaceID: ws.ID, Title: title, Status: "idle",
				UpdatedAt: item.UpdatedAtMs, Source: sessionSource(ws),
			}}
			e.sessions[item.ID] = lv
			e.rememberLocked(item.ID)
		}
		if lv.session.WorkspaceID == "" {
			lv.session.WorkspaceID = ws.ID
		}
		if lv.session.Source == "" {
			lv.session.Source = sessionSource(ws)
		}
		if item.Title != "" {
			lv.session.Title = item.Title
		}
		needModel := lv.session.Model == ""
		if item.UpdatedAtMs > 0 {
			lv.session.UpdatedAt = item.UpdatedAtMs
		}
		hookFresh := lv.hookStatus == "running" && time.Since(time.UnixMilli(lv.hookAt)) < 20*time.Second
		if (!item.ModTime.IsZero() && now.Sub(item.ModTime) < storeLiveWindow) || hookFresh {
			lv.session.Status = "running"
		} else if lv.path == "" && lv.session.Status == "running" {
			lv.session.Status = "idle"
		}
		e.mu.Unlock()
		if needModel {
			if model, params := daemon.LastModel(item.ID); model != "" {
				e.mu.Lock()
				if current := e.sessions[item.ID]; current != nil && current.session.Model == "" {
					current.session.Model = model
					if len(current.parameters) == 0 {
						current.parameters = params
					}
				}
				e.mu.Unlock()
			}
		}
	}
}

func (e *Engine) matchStoreWorkspaceLocked(paths []string) scan.Workspace {
	for _, path := range paths {
		id := scan.ProjectSlug(path)
		if id == "" {
			continue
		}
		for _, ws := range e.workspaces {
			if ws.ID == id {
				return ws
			}
		}
	}
	if len(paths) == 0 {
		return scan.Workspace{}
	}
	return workspaceFromStorePath(paths[0])
}

func workspaceFromStorePath(path string) scan.Workspace {
	if slug := scan.WindowsSlug(path); slug != "" {
		mount := scan.MountWindowsPath(path)
		if mount == "" {
			mount = path
		}
		name := filepath.Base(strings.ReplaceAll(strings.ReplaceAll(path, "\\", "/"), ":", ""))
		if name == "" || name == "." || name == "/" {
			name = slug
		}
		return scan.Workspace{ID: slug, Path: mount, Name: name, Host: "windows"}
	}
	id := scan.Slug(path)
	name := filepath.Base(path)
	if name == "" || name == "." || name == "/" {
		name = id
	}
	return scan.Workspace{ID: id, Path: path, Name: name}
}

func (e *Engine) overlayDaemon() {
	if !daemon.Available() {
		return
	}
	ctx, cancel := context.WithTimeout(e.ctx, 8*time.Second)
	defer cancel()
	list, err := daemon.New().ListSessions(ctx)
	if err != nil {
		return
	}
	var missing []string
	e.mu.Lock()
	for _, item := range list {
		lv := e.sessions[item.SessionID]
		if lv == nil {
			continue
		}
		if item.Title != "" {
			lv.session.Title = item.Title
		}
		if model := item.ModelID(); model != "" {
			lv.session.Model = model
			if params := item.Parameters(); len(params) > 0 {
				lv.parameters = params
			}
		} else if lv.session.Model == "" {
			missing = append(missing, item.SessionID)
		}
		if item.Running() {
			lv.session.Status = "running"
		} else if lv.session.Status == "running" && !e.liveTurnLocked(lv) {
			lv.session.Status = "idle"
		}
		if ts, err := time.Parse(time.RFC3339Nano, item.UpdatedAt); err == nil {
			lv.session.UpdatedAt = ts.UnixMilli()
		}
	}
	e.mu.Unlock()
	for _, id := range missing {
		model, params := daemon.LastModel(id)
		if model == "" {
			continue
		}
		e.mu.Lock()
		if lv := e.sessions[id]; lv != nil && lv.session.Model == "" {
			lv.session.Model = model
			if len(lv.parameters) == 0 {
				lv.parameters = params
			}
		}
		e.mu.Unlock()
	}
}

func (e *Engine) overlayStoreTitles() {
	e.mu.Lock()
	var missing []string
	for id, lv := range e.sessions {
		if lv == nil {
			continue
		}
		if lv.session.Title != "" && !isShortID(lv.session.Title, id) {
			continue
		}
		if title := daemon.SessionTitle(id); title != "" {
			lv.session.Title = title
			continue
		}
		missing = append(missing, id)
	}
	e.mu.Unlock()
	titles := map[string]string{}
	for _, id := range missing {
		if title := daemon.PreviewTitle(id); title != "" {
			titles[id] = title
		}
	}
	if len(titles) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for id, title := range titles {
		if lv := e.sessions[id]; lv != nil && (lv.session.Title == "" || isShortID(lv.session.Title, id)) {
			lv.session.Title = title
		}
	}
}

func (e *Engine) liveTurnLocked(lv *live) bool {
	if lv == nil {
		return false
	}
	hookAge := time.Since(time.UnixMilli(lv.hookAt))
	return lv.hookStatus == "running" && hookAge >= 0 && hookAge < 20*time.Second
}

func (e *Engine) observeFile(ws scan.Workspace, id, path string, info os.FileInfo) {
	e.mu.Lock()
	lv := e.sessions[id]
	if lv == nil {
		title := id
		if len(title) > 8 {
			title = title[:8]
		}
		lv = &live{seen: map[string]struct{}{}, session: msg.Session{
			ID: id, WorkspaceID: ws.ID, Title: title, Status: "idle",
			UpdatedAt: info.ModTime().UnixMilli(), Source: sessionSource(ws),
		}}
		e.sessions[id] = lv
		e.rememberLocked(id)
	}
	unchanged := lv.size == info.Size() && lv.mtime == info.ModTime().UnixNano()
	lv.path = path
	lv.size = info.Size()
	lv.mtime = info.ModTime().UnixNano()
	if lv.session.WorkspaceID == "" {
		lv.session.WorkspaceID = ws.ID
	}
	if lv.session.Source == "" {
		lv.session.Source = sessionSource(ws)
	}
	e.mu.Unlock()
	if unchanged {
		e.expireRunning(id, path)
		return
	}
	tr, err := scan.ParseFile(path, id, time.Now())
	if err != nil {
		return
	}
	for _, ev := range tr.Events {
		e.add(id, ev.Kind, ev.Text, false)
	}
	e.mu.Lock()
	lv = e.sessions[id]
	if lv != nil {
		if isShortID(lv.session.Title, id) && tr.Title != "" {
			lv.session.Title = tr.Title
		}
		status := tr.Status
		hookIsFresh := lv.hookStatus == "running" && time.Since(time.UnixMilli(lv.hookAt)) < 20*time.Second
		if tr.Status == "running" || hookIsFresh {
			status = "running"
		}
		if !hookIsFresh {
			lv.session.UpdatedAt = info.ModTime().UnixMilli()
		}
		lv.session.Status = status
	}
	e.mu.Unlock()
}

// Hook consumes one Cursor hook body. stop events may return a follow-up.
func (e *Engine) Hook(body []byte) []byte {
	var raw map[string]any
	defer func() { go e.emitSnapshot() }()
	if json.Unmarshal(body, &raw) != nil {
		return []byte("{}")
	}
	name, _ := raw["hook_event_name"].(string)
	id, _ := raw["conversation_id"].(string)
	if id == "" {
		id, _ = raw["session_id"].(string)
	}
	model, _ := raw["model"].(string)
	mode, _ := raw["composer_mode"].(string)
	roots := stringList(raw["workspace_roots"])
	e.noteRoots(roots)
	e.noteModel(model, model)
	if id == "" {
		return []byte("{}")
	}
	switch name {
	case "sessionStart":
		e.ensure(id, roots, model, mode, "idle")
	case "beforeSubmitPrompt":
		prompt, _ := raw["prompt"].(string)
		prompt = scan.VisibleText(prompt)
		if prompt == "" {
			e.ensure(id, roots, model, mode, "running")
			break
		}
		e.ensure(id, roots, model, mode, "running")
		e.add(id, "user", prompt, true)
	case "afterAgentResponse":
		text, _ := raw["text"].(string)
		e.add(id, "assistant", text, true)
	case "preToolUse", "postToolUse", "postToolUseFailure":
		tool, _ := raw["tool_name"].(string)
		e.ensure(id, roots, model, mode, "running")
		e.add(id, "tool", strings.TrimSpace(tool+" "+compact(raw["tool_input"])), true)
		if extra := e.takePending(id); extra != "" {
			return steerContext(extra)
		}
	case "afterAgentThought":
		text, _ := raw["text"].(string)
		e.ensure(id, roots, model, mode, "running")
		e.add(id, "thought", text, true)
		if extra := e.takePending(id); extra != "" {
			return steerContext(extra)
		}
	case "subagentStart":
		e.add(id, "status", "子任务开始", true)
	case "subagentStop":
		e.add(id, "status", "子任务结束", true)
	case "stop", "sessionEnd":
		status := "idle"
		hookStatus, _ := raw["status"].(string)
		if hookStatus == "error" || hookStatus == "aborted" {
			status = "error"
		}
		e.ensure(id, roots, model, mode, status)
		if name == "stop" && (hookStatus == "" || hookStatus == "completed") {
			extra := e.takeSteer(id)
			if extra == "" {
				extra = e.takeFollowupFile(id)
			}
			if extra != "" {
				raw, _ := json.Marshal(map[string]string{"followup_message": extra})
				return raw
			}
			return e.pop(id)
		}
	}
	return []byte("{}")
}

const sessionWindow = 10

// Command handles a phone command.
func (e *Engine) Command(env msg.Envelope) {
	if env.Type == "hello" {
		go e.ensureLogin()
		return
	}
	if env.Type == "sessions" {
		e.setSessionLimit(env.WorkspaceID, env.Limit)
		return
	}
	switch env.Command {
	case "refresh", "":
		if env.Type == "watch" {
			e.sendHistory(env.SessionID, env.Before)
			return
		}
		e.Scan()
	case "refresh_models":
		go e.refreshModels(env.RequestID)
	case "append":
		e.append(env)
	case "create":
		e.create(env)
	default:
		if env.Type == "watch" {
			e.sendHistory(env.SessionID, env.Before)
		}
	}
}

func (e *Engine) append(env msg.Envelope) {
	e.mu.Lock()
	lv := e.sessions[env.SessionID]
	source := "ide"
	var ws string
	cli := e.cli
	if lv != nil {
		source = lv.session.Source
		ws = lv.session.WorkspaceID
	}
	e.mu.Unlock()
	if lv == nil {
		e.result(env.RequestID, false, env.SessionID, "没有这个会话")
		return
	}
	if strings.TrimSpace(env.Model) == "" {
		e.mu.Lock()
		if current := e.sessions[env.SessionID]; current != nil {
			env.Model = strings.TrimSpace(current.session.Model)
			if len(env.Parameters) == 0 && len(current.parameters) > 0 {
				env.Parameters = append([]msg.Parameter(nil), current.parameters...)
			}
		}
		e.mu.Unlock()
		if env.Model == "" {
			if model, params := daemon.LastModel(env.SessionID); model != "" {
				env.Model = model
				if len(env.Parameters) == 0 {
					env.Parameters = params
				}
				e.mu.Lock()
				if current := e.sessions[env.SessionID]; current != nil && current.session.Model == "" {
					current.session.Model = model
					if len(current.parameters) == 0 {
						current.parameters = params
					}
				}
				e.mu.Unlock()
			}
		}
	}
	if len(env.Parameters) == 0 && strings.TrimSpace(env.Model) != "" {
		e.mu.Lock()
		if current := e.sessions[env.SessionID]; current != nil && current.session.Model == env.Model && len(current.parameters) > 0 {
			env.Parameters = append([]msg.Parameter(nil), current.parameters...)
		}
		e.mu.Unlock()
	}
	if e.windowsSession(env.SessionID, ws) {
		e.result(env.RequestID, false, env.SessionID, windowsContinueDetail)
		return
	}
	prompt, err := e.preparePrompt(env)
	if err != nil {
		e.result(env.RequestID, false, env.SessionID, err.Error())
		return
	}
	env.Prompt = prompt
	if e.sendDaemon(env) {
		return
	}
	if detail := e.modeError(env.Mode); detail != "" {
		e.result(env.RequestID, false, env.SessionID, detail)
		return
	}
	if env.Model != "" && !daemon.AllowedModel(env.Model) {
		e.result(env.RequestID, false, env.SessionID, "中继只能使用 Grok 或 Composer 模型")
		return
	}
	running := e.liveTurn(env.SessionID)
	action, prefer, detail := Decide(running, source, env.Mode, env.Model, cli)
	switch action {
	case ActLogin:
		e.result(env.RequestID, false, env.SessionID, detail)
	case ActFollowup, ActSteer:
		e.add(env.SessionID, "user", prompt, true)
		e.result(env.RequestID, true, env.SessionID, detail)
		e.setSteer(env.SessionID, prompt)
		e.saveFollowup(env.SessionID, prompt)
		go e.steerFallback(env.SessionID, ws, env.Mode, env.Model, env.Parameters, env.Force)
		_ = prefer
	case ActCLI:
		if prefer {
			e.enqueue(env.SessionID, item{prompt: prompt, mode: env.Mode, model: env.Model, parameters: env.Parameters, force: env.Force, preferCLI: true, requestID: env.RequestID})
			e.result(env.RequestID, true, env.SessionID, detail)
			return
		}
		path := e.workspacePath(ws)
		if path == "" {
			e.result(env.RequestID, false, env.SessionID, "工作区路径未能还原，不能在这台机器上继续该会话")
			return
		}
		e.add(env.SessionID, "user", prompt, true)
		e.result(env.RequestID, true, env.SessionID, detail)
		go e.runCLI(env.SessionID, path, prompt, env.Mode, env.Model, env.Parameters, env.Force)
	}
}

func (e *Engine) sendDaemon(env msg.Envelope) bool {
	if !daemon.Available() || !daemon.New().HasSession(e.ctx, env.SessionID) {
		return false
	}
	prompt := strings.TrimSpace(env.Prompt)
	if prompt == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
	defer cancel()
	modelID := strings.TrimSpace(env.Model)
	params := env.Parameters
	if modelID != "" && !daemon.AllowedModel(modelID) {
		e.result(env.RequestID, false, env.SessionID, "中继只能使用 Grok 或 Composer 模型")
		return true
	}
	if modelID == "" {
		if item, ok := daemon.New().Session(ctx, env.SessionID); ok {
			modelID = item.ModelID()
			params = item.Parameters()
		} else {
			params = nil
		}
		if modelID == "" {
			e.mu.Lock()
			if lv := e.sessions[env.SessionID]; lv != nil {
				modelID = strings.TrimSpace(lv.session.Model)
				if len(params) == 0 && len(lv.parameters) > 0 {
					params = append([]msg.Parameter(nil), lv.parameters...)
				}
			}
			e.mu.Unlock()
		}
		if modelID == "" {
			if model, stored := daemon.LastModel(env.SessionID); model != "" {
				modelID = model
				if len(params) == 0 {
					params = stored
				}
			}
		}
	}
	if modelID != "" && !daemon.AllowedModel(modelID) {
		e.result(env.RequestID, false, env.SessionID, "中继只能使用 Grok 或 Composer 模型")
		return true
	}
	_, err := daemon.New().SendMessage(ctx, env.SessionID, prompt, modelID, params)
	if err != nil {
		e.result(env.RequestID, false, env.SessionID, "没能送进这个会话："+err.Error())
		return true
	}
	e.add(env.SessionID, "user", prompt, true)
	detail := "已送进这个会话，正在处理。"
	if modelID != "" {
		detail = "已用 " + modelID + " 送进这个会话，正在处理。"
	}
	if env.Mode != "" && env.Mode != "agent" {
		detail += "模式仍沿用这个会话当前的设置。"
	}
	e.mu.Lock()
	if lv := e.sessions[env.SessionID]; lv != nil {
		lv.session.Status = "running"
		if modelID != "" {
			lv.session.Model = modelID
		}
		if len(params) > 0 {
			lv.parameters = append([]msg.Parameter(nil), params...)
		}
	}
	e.mu.Unlock()
	e.emitSnapshot()
	e.result(env.RequestID, true, env.SessionID, detail)
	go e.followDaemon(env.SessionID)
	return true
}

func (e *Engine) followDaemon(id string) {
	deadline := time.Now().Add(30 * time.Minute)
	idle := 0
	var lastMod time.Time
	for time.Now().Before(deadline) {
		select {
		case <-e.ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		mod := daemon.StoreModTime(id)
		if !mod.IsZero() && mod.Equal(lastMod) {
			// Store has not changed. Still refresh running state below.
		} else if tr, err := daemon.HistoryTail(id, time.Now(), 80); err == nil {
			lastMod = mod
			for _, ev := range tr.Events {
				e.add(id, ev.Kind, ev.Text, false)
			}
			e.mu.Lock()
			if lv := e.sessions[id]; lv != nil && tr.Title != "" {
				lv.session.Title = tr.Title
			}
			e.mu.Unlock()
			// The phone stays on the session page while the turn runs.
			// Push the ordered page so the reply is not stuck behind a thought.
			e.sendHistory(id, "")
		}
		running := false
		ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
		if item, ok := daemon.New().Session(ctx, id); ok {
			running = item.Running()
			e.mu.Lock()
			if lv := e.sessions[id]; lv != nil {
				if running {
					lv.session.Status = "running"
				} else {
					lv.session.Status = "idle"
				}
				if model := item.ModelID(); model != "" {
					lv.session.Model = model
				}
			}
			e.mu.Unlock()
		}
		cancel()
		e.emitSnapshot()
		if running {
			idle = 0
			continue
		}
		idle++
		if idle >= 3 {
			return
		}
	}
}

func (e *Engine) create(env msg.Envelope) {
	if e.workspaceHost(env.WorkspaceID) == "windows" {
		e.result(env.RequestID, false, "", windowsContinueDetail)
		return
	}
	prompt, err := e.preparePrompt(env)
	if err != nil {
		e.result(env.RequestID, false, "", err.Error())
		return
	}
	env.Prompt = prompt
	if detail := e.modeError(env.Mode); detail != "" {
		e.result(env.RequestID, false, "", detail)
		return
	}
	if env.Model != "" && !daemon.AllowedModel(env.Model) {
		e.result(env.RequestID, false, "", "中继只能使用 Grok 或 Composer 模型")
		return
	}
	paths := e.workspacePaths(env.WorkspaceID)
	if len(paths) == 0 {
		e.result(env.RequestID, false, "", "工作区路径未能还原，不能在这里新建会话")
		return
	}
	if daemon.Available() {
		id, err := newSessionID()
		if err != nil {
			e.result(env.RequestID, false, "", "没能生成会话编号")
			return
		}
		ctx, cancel := context.WithTimeout(e.ctx, 20*time.Second)
		err = daemon.New().CreateSession(ctx, id, paths)
		cancel()
		if err != nil {
			e.result(env.RequestID, false, "", "没能在 Cursor 里新建会话："+err.Error())
			return
		}
		now := time.Now().UnixMilli()
		e.mu.Lock()
		e.sessions[id] = &live{
			seen: map[string]struct{}{},
			session: msg.Session{
				ID: id, WorkspaceID: env.WorkspaceID, Title: truncate(oneLine(prompt), 80),
				Status: "running", UpdatedAt: now, Model: env.Model, Mode: env.Mode, Source: "ide",
			},
			parameters: append([]msg.Parameter(nil), env.Parameters...),
		}
		e.rememberLocked(id)
		e.mu.Unlock()
		e.add(id, "user", prompt, true)
		e.emitSnapshot()
		sendCtx, sendCancel := context.WithTimeout(e.ctx, 20*time.Second)
		_, err = daemon.New().SendMessage(sendCtx, id, prompt, env.Model, env.Parameters)
		sendCancel()
		if err != nil {
			e.result(env.RequestID, false, id, "会话已建好，但第一条消息没有送进去："+err.Error())
			return
		}
		e.result(env.RequestID, true, id, "已新建会话")
		go e.followDaemon(id)
		return
	}
	e.mu.Lock()
	cli := e.cli
	e.mu.Unlock()
	if cli != CLIReady {
		if err := e.ensureLogin(); err != nil {
			e.result(env.RequestID, false, "", "新建会话还不能开始。这台电脑上的 Cursor 登录没有被命令行读到。")
			return
		}
	}
	path := paths[0]
	id, err := run.CreateChat(e.ctx, e.bin, path)
	if err != nil {
		e.noteCLI(err)
		e.result(env.RequestID, false, "", err.Error())
		return
	}
	now := time.Now().UnixMilli()
	e.mu.Lock()
	e.sessions[id] = &live{
		seen: map[string]struct{}{},
		session: msg.Session{
			ID: id, WorkspaceID: env.WorkspaceID, Title: truncate(oneLine(prompt), 80),
			Status: "running", UpdatedAt: now, Model: env.Model, Mode: env.Mode, Source: "cli",
		},
		parameters: append([]msg.Parameter(nil), env.Parameters...),
	}
	e.rememberLocked(id)
	e.mu.Unlock()
	e.add(id, "user", prompt, true)
	e.emitSnapshot()
	e.result(env.RequestID, true, id, "已新建会话")
	go e.runCLI(id, path, prompt, env.Mode, env.Model, env.Parameters, env.Force)
}

func newSessionID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:]), nil
}

func (e *Engine) runCLI(sessionID, workspace, prompt, mode, model string, params []msg.Parameter, force bool) {
	if e.windowsSession(sessionID, "") {
		return
	}
	ide := e.sessionSource(sessionID) != "cli"
	if ide {
		// The phone used to send --force for every message. That auto-approved
		// an unbounded scan after the resumed agent lost the IDE transcript.
		force = false
	}
	marker, backup := e.snapshotTranscript(sessionID)
	_ = e.ensureLogin()
	ctx, cancel := context.WithCancel(e.ctx)
	e.mu.Lock()
	if prev, ok := e.runs[sessionID]; ok {
		prev()
	}
	e.runs[sessionID] = cancel
	if lv := e.sessions[sessionID]; lv != nil {
		lv.session.Status = "running"
		if model != "" {
			lv.session.Model = model
		}
		if mode != "" {
			lv.session.Mode = mode
		}
		if len(params) > 0 {
			lv.parameters = append([]msg.Parameter(nil), params...)
		}
	}
	e.mu.Unlock()
	e.emitSnapshot()
	runPrint := func() error {
		return run.WithCursorModel(cursorConfigPath(), model, params, func() error {
			return run.RunPrint(ctx, e.bin, workspace, sessionID, prompt, mode, model, force, func(kind, text string) {
				e.add(sessionID, kind, text, true)
			})
		})
	}
	err := runPrint()
	if err != nil && run.IsAuthError(err.Error()) && run.RefreshCLIAuth(e.ctx) == nil {
		err = runPrint()
	}
	if kept, restoreErr := e.keepTranscript(sessionID, marker, backup); !kept {
		if restoreErr != nil {
			err = restoreErr
		} else if err == nil {
			err = errors.New("命令行改写了原会话，已把记录恢复")
		}
	}
	e.mu.Lock()
	delete(e.runs, sessionID)
	if lv := e.sessions[sessionID]; lv != nil {
		if err != nil {
			lv.session.Status = "error"
		} else {
			lv.session.Status = "idle"
		}
		lv.hookStatus = lv.session.Status
		lv.hookAt = time.Now().UnixMilli()
	}
	e.mu.Unlock()
	if err != nil {
		text := err.Error()
		if run.IsAuthError(text) {
			text = "命令行没有拿到可用的 Cursor 凭证，这条消息没有执行。"
		} else {
			e.noteCLI(err)
		}
		e.add(sessionID, "error", text, true)
	} else {
		e.mu.Lock()
		e.cli = CLIReady
		e.mu.Unlock()
	}
	e.emitSnapshot()
}

// ReplaceCatalog prefers the models the local Cursor daemon lists.
// cursor-agent and the IDE catalog stay as fallbacks.
func (e *Engine) ReplaceCatalog(requestID string) {
	if daemon.Available() {
		ctx, cancel := context.WithTimeout(e.ctx, 15*time.Second)
		models, _, err := daemon.New().ListModels(ctx)
		cancel()
		if err == nil && len(models) > 0 {
			e.mu.Lock()
			e.models = filterRelayModels(models)
			e.mu.Unlock()
			e.emitSnapshot()
			if requestID != "" {
				e.result(requestID, true, "", "模型列表已更新")
			}
			return
		}
	}
	localModels := run.ReadCursorModels(cursorConfigPath())
	if ide := run.ReadIDEModels(e.ctx); len(ide) > 0 {
		e.mu.Lock()
		e.models = filterRelayModels(ide)
		e.mu.Unlock()
		e.emitSnapshot()
		return
	}
	list, err := run.ListModels(e.ctx, e.bin)
	if err != nil {
		e.noteCLI(err)
	}
	if len(list) == 0 {
		e.mu.Lock()
		if len(localModels) > 0 {
			e.models = filterRelayModels(localModels)
		}
		e.mu.Unlock()
		e.emitSnapshot()
		if requestID != "" && len(localModels) == 0 {
			detail := "cursor-agent 没有返回可选模型"
			if err != nil {
				detail = err.Error()
			}
			e.result(requestID, false, "", detail)
		}
		return
	}
	local := map[string]msg.Model{}
	for _, model := range localModels {
		local[model.ID] = model
	}
	e.mu.Lock()
	e.models = nil
	for _, pair := range list {
		if !daemon.AllowedModel(pair[0]) {
			continue
		}
		model := msg.Model{ID: pair[0], Name: pair[1]}
		if extra, ok := local[pair[0]]; ok {
			if extra.Name != "" && extra.Name != extra.ID {
				model.Name = extra.Name
			}
			model.Parameters = extra.Parameters
		}
		e.models = append(e.models, model)
	}
	e.mu.Unlock()
	e.emitSnapshot()
}

func (e *Engine) refreshModels(requestID string) {
	e.ReplaceCatalog(requestID)
}

func filterRelayModels(models []msg.Model) []msg.Model {
	out := make([]msg.Model, 0, len(models))
	for _, model := range models {
		if daemon.AllowedModel(model.ID) {
			out = append(out, model)
		}
	}
	return out
}

func (e *Engine) noteCLI(err error) {
	if err == nil || !run.IsAuthError(err.Error()) {
		return
	}
	e.mu.Lock()
	e.cli = CLILoggedOut
	e.cliDetail = loginDetail
	e.mu.Unlock()
	e.emitSnapshot()
}

func steerContext(text string) []byte {
	raw, _ := json.Marshal(map[string]string{
		"additional_context": "用户刚刚发来引导，请立刻按这句话调整当前步骤：\n" + text,
	})
	return raw
}

// EnsureLogin makes the CLI use the desktop Cursor login already stored on this machine.
// It does not open a browser and does not need anyone at the computer.
func (e *Engine) EnsureLogin() error {
	return e.ensureLogin()
}

func (e *Engine) ensureLogin() error {
	if err := run.EnsureCLIAuth(e.ctx); err != nil {
		return errLogin
	}
	e.mu.Lock()
	e.cli = CLIReady
	e.cliDetail = ""
	e.mu.Unlock()
	e.emit(map[string]string{"type": "login", "url": ""})
	return nil
}

var errLogin = errors.New("cursor-agent login did not finish")

func (e *Engine) continueAfterLogin(id, ws, mode, model string, params []msg.Parameter, force bool) {
	if err := e.ensureLogin(); err != nil {
		e.result("", false, id, "这条消息没有执行：命令行还没有可用的 Cursor 凭证。")
		return
	}
	text := e.takeSteer(id)
	if text == "" {
		return
	}
	path := e.workspacePath(ws)
	if path == "" {
		e.setSteer(id, text)
		e.result("", false, id, "工作区路径未能还原，这句话会在会话下次活动时送入")
		return
	}
	e.runCLI(id, path, text, mode, model, params, force)
}

func followupPath(id string) string {
	return filepath.Join("/var/lib/wslbridge/followup", id)
}

func (e *Engine) saveFollowup(id, prompt string) {
	if id == "" || strings.TrimSpace(prompt) == "" {
		return
	}
	if err := os.MkdirAll("/var/lib/wslbridge/followup", 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(followupPath(id), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(strings.TrimSpace(prompt) + "\n")
}

func (e *Engine) takeFollowupFile(id string) string {
	path := followupPath(id)
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	_ = os.Remove(path)
	return strings.TrimSpace(string(raw))
}

func (e *Engine) setSteer(id, prompt string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	lv := e.sessions[id]
	if lv == nil {
		return
	}
	if lv.steer != "" {
		lv.steer += "\n" + prompt
		return
	}
	lv.steer = prompt
}

// liveTurn reports whether this IDE chat is still inside a turn.
// A status left over after the turn ended does not count.
func (e *Engine) liveTurn(id string) bool {
	e.mu.Lock()
	lv := e.sessions[id]
	if lv == nil {
		e.mu.Unlock()
		return false
	}
	path := lv.path
	hookStatus := lv.hookStatus
	hookAge := time.Since(time.UnixMilli(lv.hookAt))
	cached := lv.session.Status
	e.mu.Unlock()
	fileStatus := cached
	if daemon.Available() {
		ctx, cancel := context.WithTimeout(e.ctx, 5*time.Second)
		if item, ok := daemon.New().Session(ctx, id); ok {
			cancel()
			if item.Running() {
				e.mu.Lock()
				if lv := e.sessions[id]; lv != nil {
					lv.session.Status = "running"
				}
				e.mu.Unlock()
				return true
			}
			fileStatus = "idle"
		} else {
			cancel()
		}
	}
	if path != "" {
		if tr, err := scan.ParseFile(path, id, time.Now()); err == nil && tr.Status != "" {
			fileStatus = tr.Status
		}
	}
	live := turnIsLive(fileStatus, hookStatus, hookAge)
	e.mu.Lock()
	if lv := e.sessions[id]; lv != nil {
		if live {
			lv.session.Status = "running"
		} else if fileStatus == "error" {
			lv.session.Status = "error"
		} else {
			lv.session.Status = "idle"
		}
	}
	e.mu.Unlock()
	return live
}

// expireRunning clears a running flag that no fresh hook and no transcript still support.
func (e *Engine) expireRunning(id, path string) {
	e.mu.Lock()
	lv := e.sessions[id]
	if lv == nil || lv.session.Status != "running" {
		e.mu.Unlock()
		return
	}
	fresh := lv.hookStatus == "running" && time.Since(time.UnixMilli(lv.hookAt)) < 20*time.Second
	e.mu.Unlock()
	if fresh {
		return
	}
	status := "idle"
	if path != "" {
		if tr, err := scan.ParseFile(path, id, time.Now()); err == nil && tr.Status != "" {
			status = tr.Status
		}
	}
	if status != "running" {
		if mod := daemon.StoreModTime(id); !mod.IsZero() && time.Since(mod) < storeLiveWindow {
			status = "running"
		}
	}
	if status == "running" {
		return
	}
	e.mu.Lock()
	if lv := e.sessions[id]; lv != nil && lv.session.Status == "running" {
		lv.session.Status = status
	}
	e.mu.Unlock()
	e.emitSnapshot()
}

// steerFallback delivers a message the live turn never picked up.
// IDE chats are not resumed here. cursor-agent --print --resume rewrites the
// window transcript and runs without that conversation.
func (e *Engine) steerFallback(id, ws, mode, model string, params []msg.Parameter, force bool) {
	if e.sessionSource(id) != "cli" {
		return
	}
	for i := 0; i < 10; i++ {
		timer := time.NewTimer(12 * time.Second)
		select {
		case <-e.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		e.mu.Lock()
		pending := false
		if lv := e.sessions[id]; lv != nil && lv.steer != "" {
			pending = true
		}
		e.mu.Unlock()
		pendingFile := false
		if st, err := os.Stat(followupPath(id)); err == nil && st.Size() > 0 {
			pendingFile = true
		}
		if !pending && !pendingFile {
			return
		}
		if e.liveTurn(id) {
			continue
		}
		path := e.workspacePath(ws)
		text := e.takePending(id)
		if text == "" || path == "" {
			return
		}
		e.runCLI(id, path, text, mode, model, params, force)
		return
	}
}

func (e *Engine) sessionSource(id string) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	lv := e.sessions[id]
	if lv == nil || lv.session.Source == "" {
		return "ide"
	}
	return lv.session.Source
}

// snapshotTranscript copies the IDE transcript before a CLI resume. marker is
// a piece of the existing user text that must still be present afterwards.
func (e *Engine) snapshotTranscript(id string) (marker, backup string) {
	e.mu.Lock()
	path := ""
	if lv := e.sessions[id]; lv != nil {
		path = lv.path
	}
	e.mu.Unlock()
	if path == "" {
		return "", ""
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		return "", ""
	}
	marker = transcriptMarker(raw)
	backup = path + ".phonebak"
	if err := os.WriteFile(backup, raw, 0o600); err != nil {
		return marker, ""
	}
	return marker, backup
}

func transcriptMarker(raw []byte) string {
	text := string(raw)
	const open = "<user_query>"
	i := strings.Index(text, open)
	if i < 0 {
		if len(text) > 80 {
			return text[:80]
		}
		return text
	}
	text = text[i+len(open):]
	if j := strings.Index(text, "</user_query>"); j >= 0 {
		text = text[:j]
	}
	text = strings.TrimSpace(text)
	if len(text) > 80 {
		text = text[:80]
	}
	return text
}

// keepTranscript restores the backup when a resume drops the previous user text.
func (e *Engine) keepTranscript(id, marker, backup string) (bool, error) {
	if marker == "" || backup == "" {
		return true, nil
	}
	e.mu.Lock()
	path := ""
	if lv := e.sessions[id]; lv != nil {
		path = lv.path
	}
	e.mu.Unlock()
	if path == "" {
		return true, nil
	}
	raw, err := os.ReadFile(path)
	if err == nil && strings.Contains(string(raw), marker) {
		_ = os.Remove(backup)
		return true, nil
	}
	prev, readErr := os.ReadFile(backup)
	if readErr != nil {
		return false, readErr
	}
	if err := os.WriteFile(path, prev, 0o644); err != nil {
		return false, err
	}
	_ = os.Remove(backup)
	return false, nil
}

func (e *Engine) takePending(id string) string {
	if text := e.takeSteer(id); text != "" {
		return text
	}
	return e.takeFollowupFile(id)
}

func (e *Engine) takeSteer(id string) string {
	e.mu.Lock()
	lv := e.sessions[id]
	if lv == nil || lv.steer == "" {
		e.mu.Unlock()
		return ""
	}
	text := lv.steer
	lv.steer = ""
	e.mu.Unlock()
	_ = os.Remove(followupPath(id))
	return text
}

func (e *Engine) enqueue(id string, it item) {
	e.mu.Lock()
	if lv := e.sessions[id]; lv != nil {
		lv.queue = append(lv.queue, it)
	}
	e.mu.Unlock()
}

func (e *Engine) pop(id string) []byte {
	e.mu.Lock()
	lv := e.sessions[id]
	if lv == nil || len(lv.queue) == 0 {
		e.mu.Unlock()
		return []byte("{}")
	}
	it := lv.queue[0]
	lv.queue = lv.queue[1:]
	ws := lv.session.WorkspaceID
	e.mu.Unlock()
	if it.preferCLI {
		path := e.workspacePath(ws)
		if path != "" {
			go e.runCLI(id, path, it.prompt, it.mode, it.model, it.parameters, it.force)
		} else {
			e.add(id, "error", "工作区路径未能还原，排队的命令没有执行", true)
		}
		return []byte("{}")
	}
	b, _ := json.Marshal(map[string]string{"followup_message": it.prompt})
	e.add(id, "status", "已把排队消息送入会话", true)
	return b
}

func (e *Engine) emitSnapshot() {
	raw, err := marshalSnapshot(e.Snapshot())
	if err != nil {
		return
	}
	e.mu.Lock()
	if bytes.Equal(raw, e.lastSnap) {
		e.mu.Unlock()
		return
	}
	e.lastSnap = append([]byte(nil), raw...)
	e.mu.Unlock()
	e.emit(json.RawMessage(raw))
}

func marshalSnapshot(env msg.Envelope) ([]byte, error) {
	workspaces := env.Workspaces
	if workspaces == nil {
		workspaces = []msg.Workspace{}
	}
	sessions := env.Sessions
	if sessions == nil {
		sessions = []msg.Session{}
	}
	models := env.Models
	if models == nil {
		models = []msg.Model{}
	}
	wire := struct {
		Type       string          `json:"type"`
		CLI        string          `json:"cli,omitempty"`
		CLIDetail  string          `json:"cliDetail,omitempty"`
		Workspaces []msg.Workspace `json:"workspaces"`
		Sessions   []msg.Session   `json:"sessions"`
		Models     []msg.Model     `json:"models"`
		Modes      []string        `json:"modes,omitempty"`
		Usage      *msg.Usage      `json:"usage,omitempty"`
		Node       bool            `json:"node"`
	}{
		Type: "snapshot", CLI: env.CLI, CLIDetail: env.CLIDetail,
		Workspaces: workspaces, Sessions: sessions, Models: models,
		Modes: env.Modes, Usage: env.Usage, Node: true,
	}
	return json.Marshal(wire)
}

func (e *Engine) setSessionLimit(workspaceID string, limit int) {
	if workspaceID == "" {
		return
	}
	if limit < sessionWindow {
		limit = sessionWindow
	}
	if limit > 500 {
		limit = 500
	}
	e.mu.Lock()
	if e.sessionLimit == nil {
		e.sessionLimit = map[string]int{}
	}
	e.sessionLimit[workspaceID] = limit
	e.mu.Unlock()
	e.emitSnapshot()
}

func (e *Engine) sendHistory(id, before string) {
	events, hasMore, ready := e.HistoryPage(id, before)
	if events == nil {
		events = []msg.Event{}
	}
	e.emit(struct {
		Type      string      `json:"type"`
		SessionID string      `json:"sessionId"`
		Events    []msg.Event `json:"events"`
		Before    string      `json:"before,omitempty"`
		HasMore   bool        `json:"hasMore"`
		Ready     bool        `json:"ready"`
	}{Type: "history", SessionID: id, Events: events, Before: before, HasMore: hasMore, Ready: ready})
}

func (e *Engine) HistoryPage(id, before string) ([]msg.Event, bool, bool) {
	e.mu.Lock()
	lv := e.sessions[id]
	path := ""
	var live []msg.Event
	if lv != nil {
		path = lv.path
		live = append([]msg.Event(nil), lv.events...)
	}
	e.mu.Unlock()
	if path == "" {
		path = e.findTranscript(id)
		if path != "" {
			e.mu.Lock()
			if lv := e.sessions[id]; lv != nil && lv.path == "" {
				lv.path = path
			}
			e.mu.Unlock()
		}
	}
	var fileEvents []msg.Event
	daemonHistory := false
	truncated := false
	if daemon.HasStore(id) {
		events, older, err := e.daemonHistory(id, before)
		if err == nil && len(events) > 0 {
			daemonHistory = true
			truncated = older
			fileEvents = events
		}
	}
	if len(fileEvents) == 0 && path != "" {
		if tr, err := scan.ReadEvents(path, id, time.Now()); err == nil {
			for _, ev := range tr {
				fileEvents = append(fileEvents, msg.Event{ID: ev.ID, SessionID: ev.SessionID, Kind: ev.Kind, Text: ev.Text, At: ev.At})
			}
		}
	}
	seen := map[string]struct{}{}
	seenText := map[string]struct{}{}
	var all []msg.Event
	for _, ev := range fileEvents {
		if _, ok := seen[ev.ID]; ok {
			continue
		}
		seen[ev.ID] = struct{}{}
		seenText[scan.Fingerprint(ev.Kind, ev.Text)] = struct{}{}
		all = append(all, ev)
	}
	// Daemon history is the current session. The jsonl scan is often days
	// behind, and appending it after the daemon tail hides the last reply
	// behind an old pile of tool calls.
	if !daemonHistory {
		for _, ev := range live {
			if _, ok := seen[ev.ID]; ok {
				continue
			}
			fp := scan.Fingerprint(ev.Kind, ev.Text)
			if _, ok := seenText[fp]; ok {
				continue
			}
			seen[ev.ID] = struct{}{}
			seenText[fp] = struct{}{}
			all = append(all, ev)
		}
	}
	all = reorderTurns(all)
	var events []msg.Event
	var hasMore bool
	if before == "" {
		events, hasMore = latestTurn(all)
	} else {
		events, hasMore = pageWindow(all, before, 40)
	}
	if truncated && len(all) > 0 && (len(events) == 0 || events[0].ID == all[0].ID) {
		hasMore = true
	}
	return events, hasMore, path != "" || len(all) > 0
}

// daemonHistory reads enough of the session store to answer this page.
// The newest 240 prompts stay the default so a live refresh stays cheap.
// Older pages widen that window until the requested record is inside it.
func (e *Engine) daemonHistory(id, before string) ([]msg.Event, bool, error) {
	total, err := daemon.PromptCount(id)
	if err != nil {
		return nil, false, err
	}
	limit := 240
	if total > 0 && total < limit {
		limit = total
	}
	for {
		tr, err := daemon.HistoryTail(id, time.Now(), limit)
		if err != nil {
			return nil, false, err
		}
		events := make([]msg.Event, 0, len(tr.Events))
		for _, ev := range tr.Events {
			events = append(events, msg.Event{ID: ev.ID, SessionID: ev.SessionID, Kind: ev.Kind, Text: ev.Text, At: ev.At})
		}
		truncated := total > limit
		if before == "" {
			if hasUserEvent(events) || !truncated {
				return events, truncated, nil
			}
		} else if !truncated {
			return events, truncated, nil
		}
		if hasEvent(events, before) {
			page, _ := pageWindow(events, before, 40)
			if len(page) > 0 {
				return events, truncated, nil
			}
		}
		if limit >= total {
			return events, false, nil
		}
		limit *= 2
		if limit > total {
			limit = total
		}
	}
}

func hasEvent(events []msg.Event, id string) bool {
	for _, ev := range events {
		if ev.ID == id {
			return true
		}
	}
	return false
}

func (e *Engine) findTranscript(id string) string {
	if id == "" {
		return ""
	}
	e.mu.Lock()
	roots := append([]string(nil), e.projectRoots...)
	e.mu.Unlock()
	if len(roots) == 0 && e.projects != "" {
		roots = []string{e.projects}
	}
	for _, projects := range roots {
		entries, err := os.ReadDir(projects)
		if err != nil {
			continue
		}
		for _, ent := range entries {
			if !ent.IsDir() {
				continue
			}
			path := filepath.Join(projects, ent.Name(), "agent-transcripts", id, id+".jsonl")
			info, err := os.Stat(path)
			if err == nil && !info.IsDir() {
				return path
			}
		}
	}
	return ""
}

func pageWindow(all []msg.Event, before string, limit int) ([]msg.Event, bool) {
	if limit <= 0 {
		limit = 40
	}
	end := len(all)
	if before != "" {
		end = -1
		for i, ev := range all {
			if ev.ID == before {
				end = i
				break
			}
		}
		if end < 0 {
			// A live event id is not in the file page. Step back one chat
			// window from the newest events instead of returning nothing.
			end = len(all)
			chat := 0
			for end > 0 && chat < limit {
				end--
				if chatLine(all[end]) {
					chat++
				}
			}
			if end <= 0 {
				return []msg.Event{}, false
			}
		}
	}
	// Collapsed tool calls and thoughts stay on the page, but they do not
	// consume the 40 chat lines. A tool-heavy turn otherwise fills the window
	// and pushes the question behind "更早".
	start := end
	chat := 0
	for start > 0 && chat < limit {
		start--
		if chatLine(all[start]) {
			chat++
		}
	}
	return append([]msg.Event(nil), all[start:end]...), start > 0
}

func chatLine(ev msg.Event) bool {
	if ev.Kind == "tool" || ev.Kind == "thought" {
		return false
	}
	return strings.TrimSpace(ev.Text) != ""
}

// reorderTurns puts thoughts and tools ahead of the replies in the same turn.
// Transcripts often store a progress sentence before the tool calls, which
// otherwise leaves the conclusion sitting above a pile of tools.
func reorderTurns(all []msg.Event) []msg.Event {
	if len(all) == 0 {
		return all
	}
	out := make([]msg.Event, 0, len(all))
	i := 0
	for i < len(all) {
		if all[i].Kind != "user" {
			out = append(out, all[i])
			i++
			continue
		}
		out = append(out, all[i])
		i++
		var thoughts, tools, assistants, other []msg.Event
		for i < len(all) && all[i].Kind != "user" {
			switch all[i].Kind {
			case "thought":
				thoughts = append(thoughts, all[i])
			case "tool":
				tools = append(tools, all[i])
			case "assistant":
				assistants = append(assistants, all[i])
			default:
				other = append(other, all[i])
			}
			i++
		}
		out = append(out, thoughts...)
		out = append(out, tools...)
		out = append(out, assistants...)
		out = append(out, other...)
	}
	return out
}

func hasUserEvent(events []msg.Event) bool {
	for _, ev := range events {
		if ev.Kind == "user" && strings.TrimSpace(ev.Text) != "" {
			return true
		}
	}
	return false
}

// latestTurn opens the phone on the newest real question and everything after it.
// A fixed 40-event tail is mostly tool calls, so the session otherwise opens on
// collapsed tools with the question left behind "更早".
func latestTurn(all []msg.Event) ([]msg.Event, bool) {
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Kind == "user" && strings.TrimSpace(all[i].Text) != "" {
			return append([]msg.Event(nil), all[i:]...), i > 0
		}
	}
	page, more := pageWindow(all, "", 40)
	return keepLastConclusion(all, page, more)
}

// keepLastConclusion grows the first page backward until the latest assistant
// reply is included. A long tool run otherwise fills the 40-event window and
// the phone opens on collapsed tools with no conclusion.
func keepLastConclusion(all, page []msg.Event, hasMore bool) ([]msg.Event, bool) {
	for _, ev := range page {
		if ev.Kind == "assistant" && strings.TrimSpace(ev.Text) != "" {
			return page, hasMore
		}
	}
	last := -1
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Kind == "assistant" && strings.TrimSpace(all[i].Text) != "" {
			last = i
			break
		}
	}
	if last < 0 {
		return page, hasMore
	}
	start := last
	if start > 0 && all[start-1].Kind == "user" {
		start--
	}
	return append([]msg.Event(nil), all[start:]...), start > 0
}

func (e *Engine) History(id string) []msg.Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	lv := e.sessions[id]
	if lv == nil {
		return nil
	}
	events := lv.events
	if len(events) > 80 {
		events = events[len(events)-80:]
	}
	return append([]msg.Event(nil), events...)
}

func (e *Engine) Snapshot() msg.Envelope {
	e.mu.Lock()
	defer e.mu.Unlock()
	env := msg.Envelope{Type: "snapshot", CLI: cliName(e.cli), CLIDetail: e.cliDetail, Models: append([]msg.Model(nil), e.models...), Modes: append([]string(nil), e.modes...)}
	memberGroup := map[string]scan.CodeWorkspace{}
	grouped := map[string]struct{}{}
	for _, group := range e.groups {
		for member := range group.Members {
			memberGroup[member] = group
			grouped[member] = struct{}{}
		}
	}
	latest := map[string]int64{}
	counts := map[string]int{}
	groupedSessions := map[string][]msg.Session{}
	for _, id := range e.order {
		lv := e.sessions[id]
		if lv == nil {
			continue
		}
		session := lv.session
		if len(lv.parameters) > 0 {
			session.Parameters = append([]msg.Parameter(nil), lv.parameters...)
			for i := range session.Parameters {
				if session.Parameters[i].Name == "" {
					session.Parameters[i].Name = session.Parameters[i].ID
				}
			}
		}
		if group, ok := memberGroup[session.WorkspaceID]; ok {
			session.WorkspaceID = group.ID
		}
		groupedSessions[session.WorkspaceID] = append(groupedSessions[session.WorkspaceID], session)
		counts[session.WorkspaceID]++
		if session.UpdatedAt > latest[session.WorkspaceID] {
			latest[session.WorkspaceID] = session.UpdatedAt
		}
	}
	for workspaceID, list := range groupedSessions {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].UpdatedAt == list[j].UpdatedAt {
				return list[i].ID < list[j].ID
			}
			return list[i].UpdatedAt > list[j].UpdatedAt
		})
		limit := sessionWindow
		if n := e.sessionLimit[workspaceID]; n > limit {
			limit = n
		}
		if len(list) > limit {
			list = list[:limit]
		}
		env.Sessions = append(env.Sessions, list...)
	}
	sort.SliceStable(env.Sessions, func(i, j int) bool {
		if env.Sessions[i].WorkspaceID == env.Sessions[j].WorkspaceID {
			if env.Sessions[i].UpdatedAt == env.Sessions[j].UpdatedAt {
				return env.Sessions[i].ID < env.Sessions[j].ID
			}
			return env.Sessions[i].UpdatedAt > env.Sessions[j].UpdatedAt
		}
		return env.Sessions[i].WorkspaceID < env.Sessions[j].WorkspaceID
	})
	for _, group := range e.groups {
		if counts[group.ID] == 0 {
			continue
		}
		path := group.File
		if path == "" {
			path = group.Path
		}
		env.Workspaces = append(env.Workspaces, msg.Workspace{
			ID: group.ID, Path: path, Name: group.Name, Detail: group.Detail, Kind: "workspace",
			Host: groupHost(group, e.workspaces), Folders: groupFolders(group), SessionCount: counts[group.ID],
		})
	}
	for _, ws := range e.workspaces {
		if _, hide := grouped[ws.ID]; hide || counts[ws.ID] == 0 {
			continue
		}
		kind := "folder"
		host := "wsl"
		if ws.Host == "windows" {
			kind = "windows"
			host = "windows"
		}
		folders := []msg.Folder{}
		if ws.Path != "" {
			folders = append(folders, msg.Folder{Name: ws.Name, Path: ws.Path})
		}
		env.Workspaces = append(env.Workspaces, msg.Workspace{ID: ws.ID, Path: ws.Path, Name: ws.Name, Kind: kind, Host: host, Folders: folders, SessionCount: counts[ws.ID]})
	}
	sort.SliceStable(env.Workspaces, func(i, j int) bool {
		return latest[env.Workspaces[i].ID] > latest[env.Workspaces[j].ID]
	})
	if e.usage != nil {
		copied := *e.usage
		env.Usage = &copied
	}
	return env
}

func groupFolders(group scan.CodeWorkspace) []msg.Folder {
	out := make([]msg.Folder, 0, len(group.Folders))
	for _, folder := range group.Folders {
		out = append(out, msg.Folder{Name: folder.Name, Path: folder.Path})
	}
	return out
}

func groupHost(group scan.CodeWorkspace, workspaces []scan.Workspace) string {
	for _, ws := range workspaces {
		if _, ok := group.Members[ws.ID]; ok && ws.Host == "windows" {
			return "windows"
		}
	}
	return "wsl"
}

func sessionSource(ws scan.Workspace) string {
	if ws.Host == "windows" {
		return "windows"
	}
	return "ide"
}

func (e *Engine) ensure(id string, roots []string, model, mode, status string) {
	e.noteRoots(roots)
	e.mu.Lock()
	defer e.mu.Unlock()
	lv := e.sessions[id]
	if lv == nil {
		ws := e.workspaceLocked(roots)
		title := id
		if len(title) > 8 {
			title = title[:8]
		}
		lv = &live{seen: map[string]struct{}{}, session: msg.Session{
			ID: id, WorkspaceID: ws, Title: title, Source: "ide", Status: status, UpdatedAt: time.Now().UnixMilli(),
		}}
		e.sessions[id] = lv
		e.rememberLocked(id)
	}
	if model != "" {
		lv.session.Model = model
	}
	if mode != "" {
		lv.session.Mode = mode
	}
	if status != "" {
		lv.session.Status = status
		lv.hookStatus = status
		lv.hookAt = time.Now().UnixMilli()
		lv.session.UpdatedAt = lv.hookAt
	}
}

func (e *Engine) workspaceLocked(roots []string) string {
	for _, root := range roots {
		slug := scan.Slug(root)
		for _, ws := range e.workspaces {
			if ws.ID == slug {
				return slug
			}
		}
	}
	if len(roots) > 0 {
		return scan.Slug(roots[0])
	}
	if len(e.workspaces) == 1 {
		return e.workspaces[0].ID
	}
	return ""
}

const windowsContinueDetail = "这是 Windows 上的会话，只能在 Windows 里继续，不能改到 WSL 执行。"

func (e *Engine) windowsSession(sessionID, workspaceID string) bool {
	if e.sessionSource(sessionID) == "windows" {
		return true
	}
	if workspaceID == "" {
		e.mu.Lock()
		if lv := e.sessions[sessionID]; lv != nil {
			workspaceID = lv.session.WorkspaceID
		}
		e.mu.Unlock()
	}
	return e.workspaceHost(workspaceID) == "windows"
}

func (e *Engine) workspaceHost(id string) string {
	if id == "" {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, group := range e.groups {
		if group.ID == id {
			return groupHost(group, e.workspaces)
		}
	}
	for _, ws := range e.workspaces {
		if ws.ID == id {
			if ws.Host == "windows" {
				return "windows"
			}
			return "wsl"
		}
	}
	return ""
}

func (e *Engine) workspacePath(id string) string {
	paths := e.workspacePaths(id)
	if len(paths) == 0 {
		return ""
	}
	return paths[0]
}

func (e *Engine) workspacePaths(id string) []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, group := range e.groups {
		if group.ID != id {
			continue
		}
		var paths []string
		for _, folder := range group.Folders {
			if folder.Path != "" {
				paths = append(paths, folder.Path)
			}
		}
		if len(paths) > 0 {
			return paths
		}
		if group.Path != "" {
			return []string{group.Path}
		}
	}
	for _, ws := range e.workspaces {
		if ws.ID == id && ws.Path != "" {
			return []string{ws.Path}
		}
	}
	return nil
}

func (e *Engine) add(id, kind, text string, emit bool) {
	text = strings.TrimSpace(text)
	if text == "" || id == "" {
		return
	}
	if kind == "status" && (text == "开始执行" || text == "执行结束" || strings.HasPrefix(text, "回合结束")) {
		return
	}
	if kind == "assistant" || kind == "user" || kind == "thought" {
		text = scan.DisplayText(text)
		if kind == "user" {
			text = scan.VisibleText(text)
		}
		if text == "" {
			return
		}
	}
	text = truncate(text, 24000)
	fp := scan.Fingerprint(kind, text)
	e.mu.Lock()
	lv := e.sessions[id]
	if lv == nil {
		e.mu.Unlock()
		return
	}
	if n := len(lv.events); n > 0 {
		last := lv.events[n-1]
		if last.Kind == kind && (kind == "assistant" || kind == "thought") {
			if strings.HasPrefix(text, last.Text) || strings.HasPrefix(last.Text, text) {
				if len(text) >= len(last.Text) {
					lv.events[n-1].Text = text
					lv.events[n-1].At = time.Now().UnixMilli()
					ev := lv.events[n-1]
					if emit {
						lv.session.UpdatedAt = ev.At
					}
					e.mu.Unlock()
					if emit {
						e.emit(msg.Envelope{Type: "event", Event: &ev})
					}
					return
				}
				e.mu.Unlock()
				return
			}
		}
	}
	if kind == "thought" {
		for _, ev := range lv.events {
			if ev.Kind == "thought" && ev.Text == text {
				e.mu.Unlock()
				return
			}
		}
	}
	if _, ok := lv.seen[fp]; ok {
		e.mu.Unlock()
		return
	}
	lv.seen[fp] = struct{}{}
	if len(lv.seen) > 400 {
		lv.seen = map[string]struct{}{fp: {}}
	}
	ev := msg.Event{ID: e.nextID(), SessionID: id, Kind: kind, Text: text, At: time.Now().UnixMilli()}
	lv.events = append(lv.events, ev)
	if len(lv.events) > 80 {
		lv.events = lv.events[len(lv.events)-80:]
	}
	if kind == "user" && isShortID(lv.session.Title, id) {
		lv.session.Title = truncate(oneLine(scan.VisibleText(text)), 80)
	}
	if emit {
		lv.session.UpdatedAt = ev.At
	}
	e.mu.Unlock()
	if emit {
		e.emit(msg.Envelope{Type: "event", Event: &ev})
	}
}

func (e *Engine) rememberLocked(id string) {
	for _, have := range e.order {
		if have == id {
			return
		}
	}
	e.order = append(e.order, id)
}

func (e *Engine) nextID() string {
	return strings.TrimPrefix(strings.ReplaceAll(time.Now().Format("150405.000"), ".", ""), "") + "-" + itoa(e.seq.Add(1))
}

func (e *Engine) noteRoots(roots []string) {
	if len(roots) == 0 {
		return
	}
	e.mu.Lock()
	for _, root := range roots {
		if root == "" {
			continue
		}
		found := false
		for _, have := range e.extra {
			if have == root {
				found = true
				break
			}
		}
		if !found {
			e.extra = append(e.extra, root)
			e.discovered = time.Time{}
		}
	}
	e.mu.Unlock()
}

func (e *Engine) noteModel(id, name string) {
	// The picker only offers models from cursor-agent. A name seen in one
	// session is not added, so a custom id cannot be selected from the phone.
}

func (e *Engine) mergeModelLocked(model msg.Model) {
	if model.ID == "" {
		return
	}
	if model.Name == "" {
		model.Name = model.ID
	}
	for i, have := range e.models {
		if have.ID != model.ID {
			continue
		}
		if model.Name != model.ID {
			e.models[i].Name = model.Name
		}
		if len(model.Parameters) > 0 {
			e.models[i].Parameters = model.Parameters
		}
		return
	}
	e.models = append(e.models, model)
}

func (e *Engine) addModelLocked(id, name string) {
	if name == "" {
		name = id
	}
	for _, m := range e.models {
		if m.ID == id {
			return
		}
	}
	e.models = append(e.models, msg.Model{ID: id, Name: name})
}

func (e *Engine) result(requestID string, ok bool, sessionID, detail string) {
	if requestID == "" && detail == "" {
		return
	}
	e.emit(msg.Result{Type: "result", RequestID: requestID, OK: ok, SessionID: sessionID, Detail: detail})
}

func cliName(s CLIState) string {
	switch s {
	case CLIReady:
		return "ready"
	case CLILoggedOut:
		return "logged_out"
	default:
		return "unknown"
	}
}

func validMode(mode string) bool {
	switch mode {
	case "", "agent", "plan", "ask", "debug":
		return true
	default:
		return false
	}
}

func (e *Engine) modeError(mode string) string {
	if mode == "" || mode == "agent" {
		return ""
	}
	if !validMode(mode) {
		return "模式只能是 Agent、Plan、Debug 或 Ask"
	}
	e.mu.Lock()
	modes := append([]string(nil), e.modes...)
	e.mu.Unlock()
	for _, item := range modes {
		if item == mode {
			return ""
		}
	}
	return "这台终端上的 cursor-agent 还不能切换到 " + mode + "。当前可选的是 Agent、Plan、Ask。"
}

func cursorConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		if current, err2 := user.Current(); err2 == nil {
			home = current.HomeDir
		}
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".cursor", "cli-config.json")
}

func stringList(v any) []string {
	switch t := v.(type) {
	case []any:
		var out []string
		for _, item := range t {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return t
	default:
		return nil
	}
}

func compact(v any) string {
	switch t := v.(type) {
	case string:
		return truncate(t, 500)
	case map[string]any:
		for _, key := range []string{"command", "path", "file_path", "pattern", "query"} {
			if s, ok := t[key].(string); ok && s != "" {
				return truncate(s, 500)
			}
		}
		b, _ := json.Marshal(t)
		return truncate(string(b), 500)
	default:
		b, _ := json.Marshal(v)
		if string(b) == "null" {
			return ""
		}
		return truncate(string(b), 500)
	}
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, "\n", " ")), " ")
}

func isShortID(title, id string) bool {
	if title == "" || title == id {
		return true
	}
	return len(id) >= 8 && title == id[:8]
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
