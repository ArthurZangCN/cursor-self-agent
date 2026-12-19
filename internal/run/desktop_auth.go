package run

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"wslbridge/internal/msg"
)

// SyncDesktopAuth copies the desktop Cursor login into the CLI auth file.
// The IDE and cursor-agent keep tokens separately. This uses the IDE token
// already on this machine so a phone send does not need a new browser login.
func SyncDesktopAuth(ctx context.Context) (bool, error) {
	access, refresh, ok := readDesktopTokens(ctx)
	if !ok {
		return false, nil
	}
	dir := filepath.Join(configHome(), "cursor")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	body, err := json.Marshal(map[string]string{
		"accessToken":  access,
		"refreshToken": refresh,
	})
	if err != nil {
		return false, err
	}
	path := filepath.Join(dir, "auth.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func configHome() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "/root/.config"
	}
	return filepath.Join(home, ".config")
}

func readDesktopTokens(ctx context.Context) (access, refresh string, ok bool) {
	for _, db := range desktopStateDBs() {
		access, refresh, ok = queryAuthDB(ctx, db)
		if ok {
			return access, refresh, true
		}
	}
	return "", "", false
}

func desktopStateDBs() []string {
	var out []string
	users := "/mnt/c/Users"
	entries, err := os.ReadDir(users)
	if err != nil {
		return nil
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		path := filepath.Join(users, ent.Name(), "AppData", "Roaming", "Cursor", "User", "globalStorage", "state.vscdb")
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			out = append(out, path)
		}
	}
	return out
}

// ReadIDEModels reads the model picker Cursor shows in the IDE, including Grok.
// cursor-agent --list-models can be empty even when the IDE list is not.
func ReadIDEModels(ctx context.Context) []msg.Model {
	for _, db := range desktopStateDBs() {
		raw := queryItem(ctx, db, "src.vs.platform.reactivestorage.browser.reactiveStorageServiceImpl.persistentStorage.applicationUser")
		if raw == "" {
			continue
		}
		if models := ParseIDEModels(raw); len(models) > 0 {
			return models
		}
	}
	return nil
}

// ParseIDEModels keeps agent models that are on by default, plus Composer.
func ParseIDEModels(raw string) []msg.Model {
	var doc struct {
		Models []ideModel `json:"availableDefaultModels2"`
	}
	if json.Unmarshal([]byte(raw), &doc) != nil || len(doc.Models) == 0 {
		return nil
	}
	var out []msg.Model
	seen := map[string]bool{}
	for _, model := range doc.Models {
		if !model.SupportsAgent {
			continue
		}
		id := strings.TrimSpace(model.Name)
		if id == "" || id == "default" || seen[id] {
			continue
		}
		if !model.DefaultOn && !strings.Contains(id, "composer") {
			continue
		}
		seen[id] = true
		name := strings.TrimSpace(model.Display)
		if name == "" {
			name = id
		}
		out = append(out, msg.Model{ID: id, Name: name, Parameters: ideParameters(model.Parameters)})
	}
	return out
}

type ideModel struct {
	Name          string     `json:"name"`
	Display       string     `json:"clientDisplayName"`
	SupportsAgent bool       `json:"supportsAgent"`
	DefaultOn     bool       `json:"defaultOn"`
	Parameters    []ideParam `json:"parameterDefinitions"`
}

type ideParam struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type struct {
		Enum struct {
			Values []ideValue `json:"values"`
		} `json:"enumParameter"`
		Bool struct {
			Values []ideValue `json:"values"`
		} `json:"booleanParameter"`
	} `json:"parameterType"`
}

type ideValue struct {
	Value string `json:"value"`
}

func ideParameters(in []ideParam) []msg.Parameter {
	var out []msg.Parameter
	for _, param := range in {
		id := strings.TrimSpace(param.ID)
		if id == "" {
			continue
		}
		var options []string
		for _, value := range param.Type.Enum.Values {
			if value.Value != "" {
				options = append(options, value.Value)
			}
		}
		for _, value := range param.Type.Bool.Values {
			if value.Value != "" {
				options = append(options, value.Value)
			}
		}
		if len(options) == 0 {
			continue
		}
		current := options[0]
		for _, value := range options {
			if value == "false" || value == "medium" || value == "256k" {
				current = value
				break
			}
		}
		name := strings.TrimSpace(param.Name)
		if name == "" {
			name = id
		}
		out = append(out, msg.Parameter{ID: id, Name: name, Value: current, Options: options})
	}
	return out
}

func queryItem(ctx context.Context, path, key string) string {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return ""
	}
	uri := "file:" + path + "?mode=ro&immutable=1"
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sqlite3", uri, "SELECT value FROM ItemTable WHERE key = '"+strings.ReplaceAll(key, "'", "''")+"';")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func queryAuthDB(ctx context.Context, path string) (access, refresh string, ok bool) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return "", "", false
	}
	uri := "file:" + path + "?mode=ro&immutable=1"
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sqlite3", uri,
		"SELECT key, value FROM ItemTable WHERE key IN ('cursorAuth/accessToken','cursorAuth/refreshToken');")
	out, err := cmd.Output()
	if err != nil {
		return "", "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, found := strings.Cut(line, "|")
		if !found || value == "" {
			continue
		}
		switch key {
		case "cursorAuth/accessToken":
			access = value
		case "cursorAuth/refreshToken":
			refresh = value
		}
	}
	if access == "" || refresh == "" {
		return "", "", false
	}
	return access, refresh, true
}

// EnsureCLIAuth makes cursor-agent --print able to run.
// The desktop access token is not a JWT, and the CLI rejects it even when
// `cursor-agent status` says logged in. A user API key already stored by the
// IDE can be exchanged for a JWT without a browser login.
func EnsureCLIAuth(ctx context.Context) error {
	return ensureCLIAuth(ctx, false)
}

// RefreshCLIAuth exchanges a new JWT after a command was rejected.
func RefreshCLIAuth(ctx context.Context) error {
	return ensureCLIAuth(ctx, true)
}

func ensureCLIAuth(ctx context.Context, force bool) error {
	key := readStoredAPIKey()
	if key == "" {
		key = loadWorkerAPIKey(ctx)
		if key != "" {
			_ = writeStoredAPIKey(key)
		}
	}
	if key == "" {
		return errors.New("no cli api key")
	}
	cur := readCLIAuth()
	// The API key must not be written into auth.json. cursor-agent treats that
	// field as a reason to clear the login, which is how the file became signed out.
	if !force && cur.APIKey == "" && accessTokenUsable(cur.AccessToken, 10*time.Minute) {
		return nil
	}
	access, refresh, err := exchangeAPIKey(ctx, key)
	if err != nil {
		return err
	}
	return writeCLIAuth(cliAuth{AccessToken: access, RefreshToken: refresh})
}

func apiKeyPath() string {
	return filepath.Join(configHome(), "cursor", "cli-api-key")
}

func readStoredAPIKey() string {
	raw, err := os.ReadFile(apiKeyPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

func writeStoredAPIKey(key string) error {
	if err := os.MkdirAll(filepath.Dir(apiKeyPath()), 0o700); err != nil {
		return err
	}
	return os.WriteFile(apiKeyPath(), []byte(strings.TrimSpace(key)), 0o600)
}

type cliAuth struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
	APIKey       string `json:"apiKey,omitempty"`
}

func cliAuthPath() string {
	return filepath.Join(configHome(), "cursor", "auth.json")
}

func readCLIAuth() cliAuth {
	raw, err := os.ReadFile(cliAuthPath())
	if err != nil {
		return cliAuth{}
	}
	var cur cliAuth
	if json.Unmarshal(raw, &cur) != nil {
		return cliAuth{}
	}
	return cur
}

func writeCLIAuth(cur cliAuth) error {
	dir := filepath.Dir(cliAuthPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body, err := json.Marshal(cur)
	if err != nil {
		return err
	}
	return os.WriteFile(cliAuthPath(), body, 0o600)
}

// accessTokenUsable reports a CLI JWT that will still be valid after skew.
func accessTokenUsable(token string, skew time.Duration) bool {
	parts := strings.Split(token, ".")
	if len(parts) < 3 || !strings.HasPrefix(token, "eyJ") {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		raw, err = base64.URLEncoding.DecodeString(parts[1])
		if err != nil {
			return false
		}
	}
	var payload struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Exp == 0 {
		return false
	}
	return time.Until(time.Unix(payload.Exp, 0)) > skew
}

func exchangeAPIKey(ctx context.Context, apiKey string) (access, refresh string, err error) {
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, "https://api2.cursor.sh/auth/exchange_user_api_key", strings.NewReader("{}"))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", "", errors.New("cli token exchange failed")
	}
	var out struct {
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
	}
	if json.Unmarshal(body, &out) != nil || !strings.HasPrefix(out.AccessToken, "eyJ") || out.RefreshToken == "" {
		return "", "", errors.New("cli token exchange returned no jwt")
	}
	return out.AccessToken, out.RefreshToken, nil
}

func loadWorkerAPIKey(ctx context.Context) string {
	blob := workerKeyBlob(ctx)
	if len(blob) < 3+12+16 || string(blob[:3]) != "v10" {
		return ""
	}
	osKey := decryptDPAPI(ctx, osCryptKey())
	if len(osKey) != 32 {
		return ""
	}
	block, err := aes.NewCipher(osKey)
	if err != nil {
		return ""
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return ""
	}
	nonce, ct := blob[3:15], blob[15:]
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(plain))
}

func osCryptKey() []byte {
	for _, db := range desktopStateDBs() {
		path := filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(db))), "Local State")
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var doc struct {
			OSCrypt struct {
				EncryptedKey string `json:"encrypted_key"`
			} `json:"os_crypt"`
		}
		if json.Unmarshal(raw, &doc) != nil || doc.OSCrypt.EncryptedKey == "" {
			continue
		}
		enc, err := base64.StdEncoding.DecodeString(doc.OSCrypt.EncryptedKey)
		if err != nil || len(enc) < 5 || string(enc[:5]) != "DPAPI" {
			continue
		}
		return enc[5:]
	}
	return nil
}

func workerKeyBlob(ctx context.Context) []byte {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		return nil
	}
	const q = `SELECT value FROM ItemTable WHERE key='secret://{"extensionId":"anysphere.cursor-agent-worker","key":"cursor-agent-worker.apiKey"}';`
	for _, db := range desktopStateDBs() {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		cmd := exec.CommandContext(cctx, "sqlite3", "file:"+db+"?mode=ro&immutable=1", q)
		out, err := cmd.Output()
		cancel()
		if err != nil || len(out) == 0 {
			continue
		}
		var doc struct {
			Data []int `json:"data"`
		}
		if json.Unmarshal(out, &doc) != nil || len(doc.Data) == 0 {
			continue
		}
		blob := make([]byte, len(doc.Data))
		for i, n := range doc.Data {
			if n < 0 || n > 255 {
				return nil
			}
			blob[i] = byte(n)
		}
		return blob
	}
	return nil
}

func decryptDPAPI(ctx context.Context, blob []byte) []byte {
	if len(blob) == 0 {
		return nil
	}
	if _, err := exec.LookPath("powershell.exe"); err != nil {
		return nil
	}
	dir := windowsTempDir()
	if dir == "" {
		return nil
	}
	in := filepath.Join(dir, "wslbridge-dpapi-in.bin")
	out := filepath.Join(dir, "wslbridge-dpapi-out.bin")
	defer os.Remove(in)
	defer os.Remove(out)
	if os.WriteFile(in, blob, 0o600) != nil {
		return nil
	}
	winIn := windowsTempFile("wslbridge-dpapi-in.bin")
	winOut := windowsTempFile("wslbridge-dpapi-out.bin")
	if winIn == "" || winOut == "" {
		return nil
	}
	script := "Add-Type -AssemblyName System.Security; $b=[IO.File]::ReadAllBytes('" + winIn + "'); $d=[Security.Cryptography.ProtectedData]::Unprotect($b,$null,'CurrentUser'); [IO.File]::WriteAllBytes('" + winOut + "',$d)"
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell.exe", "-NoProfile", "-Command", script)
	if cmd.Run() != nil {
		return nil
	}
	plain, err := os.ReadFile(out)
	if err != nil {
		return nil
	}
	return plain
}

func windowsTempDir() string {
	for _, db := range desktopStateDBs() {
		parts := strings.Split(db, "/")
		for i, part := range parts {
			if part == "Users" && i+1 < len(parts) {
				return filepath.Join("/mnt/c/Users", parts[i+1], "AppData", "Local", "Temp")
			}
		}
	}
	return ""
}

func windowsTempFile(name string) string {
	for _, db := range desktopStateDBs() {
		parts := strings.Split(db, "/")
		for i, part := range parts {
			if part == "Users" && i+1 < len(parts) {
				return `C:\Users\` + parts[i+1] + `\AppData\Local\Temp\` + name
			}
		}
	}
	return ""
}
