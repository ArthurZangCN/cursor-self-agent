package msg

// Envelope is one websocket message between the phone, the relay, and the node.
type Envelope struct {
	Type        string       `json:"type"`
	Role        string       `json:"role,omitempty"`
	CLI         string       `json:"cli,omitempty"`
	CLIDetail   string       `json:"cliDetail,omitempty"`
	Workspaces  []Workspace  `json:"workspaces,omitempty"`
	Sessions    []Session    `json:"sessions,omitempty"`
	Models      []Model      `json:"models,omitempty"`
	Usage       *Usage       `json:"usage,omitempty"`
	Event       *Event       `json:"event,omitempty"`
	Events      []Event      `json:"events,omitempty"`
	SessionID   string       `json:"sessionId,omitempty"`
	WorkspaceID string       `json:"workspaceId,omitempty"`
	Before      string       `json:"before,omitempty"`
	HasMore     bool         `json:"hasMore,omitempty"`
	RequestID   string       `json:"requestId,omitempty"`
	Command     string       `json:"command,omitempty"`
	Prompt      string       `json:"prompt,omitempty"`
	Mode        string       `json:"mode,omitempty"`
	Model       string       `json:"model,omitempty"`
	Parameters  []Parameter  `json:"parameters,omitempty"`
	Modes       []string     `json:"modes,omitempty"`
	Node        *bool        `json:"node,omitempty"`
	Force       bool         `json:"force,omitempty"`
	Limit       int          `json:"limit,omitempty"`
	OK          bool         `json:"ok,omitempty"`
	Detail      string       `json:"detail,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Attachment is one photo or file the phone sends with a prompt.
// Data is standard base64. The node writes it under the temp directory.
type Attachment struct {
	Name string `json:"name"`
	Mime string `json:"mime,omitempty"`
	Data string `json:"data"`
}

type Workspace struct {
	ID           string   `json:"id"`
	Path         string   `json:"path"`
	Name         string   `json:"name"`
	Detail       string   `json:"detail,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Host         string   `json:"host,omitempty"`
	Folders      []Folder `json:"folders,omitempty"`
	SessionCount int      `json:"sessionCount,omitempty"`
}

// Folder is one code directory inside a workspace.
type Folder struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// Usage is the current billing-period model usage shown on the phone.
// CursorModels is the Auto/Cursor pool. OtherModels is the named-model pool.
type Usage struct {
	Plan         string  `json:"plan,omitempty"`
	CursorModels float64 `json:"cursorModels"`
	OtherModels  float64 `json:"otherModels"`
	Total        float64 `json:"total,omitempty"`
	CycleEnd     int64   `json:"cycleEnd,omitempty"`
}

type Session struct {
	ID          string      `json:"id"`
	WorkspaceID string      `json:"workspaceId"`
	Title       string      `json:"title"`
	Status      string      `json:"status"`
	UpdatedAt   int64       `json:"updatedAt"`
	Model       string      `json:"model,omitempty"`
	Mode        string      `json:"mode,omitempty"`
	Source      string      `json:"source,omitempty"`
	Parameters  []Parameter `json:"parameters,omitempty"`
}

type Event struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	Kind      string `json:"kind"`
	Text      string `json:"text"`
	At        int64  `json:"at"`
}

type Model struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Parameters []Parameter `json:"parameters,omitempty"`
}

// Parameter is one editable selector on a Cursor model, such as fast.
type Parameter struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Value   string   `json:"value"`
	Options []string `json:"options,omitempty"`
}

// Result is encoded separately so ok:false is not dropped.
type Result struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	OK        bool   `json:"ok"`
	SessionID string `json:"sessionId,omitempty"`
	Detail    string `json:"detail,omitempty"`
}
