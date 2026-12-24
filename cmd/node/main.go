package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"wslbridge/internal/agentd"
	"wslbridge/internal/hooks"
	"wslbridge/internal/msg"
	"wslbridge/internal/run"
	"wslbridge/internal/scan"
)

func main() {
	server := flag.String("server", os.Getenv("BRIDGE_URL"), "relay websocket URL")
	token := flag.String("token", os.Getenv("BRIDGE_TOKEN"), "shared bearer token")
	home := nodeHome()
	projects := flag.String("projects", filepath.Join(home, ".cursor", "projects"), "Cursor projects directory")
	hookAddr := flag.String("hook", "127.0.0.1:8791", "local hook listen address")
	hookFile := flag.String("hooks", filepath.Join(home, ".cursor", "hooks.json"), "Cursor hooks.json")
	hookScript := flag.String("hook-script", "", "path to bridge_hook.py")
	bin := flag.String("agent", "cursor-agent", "cursor-agent binary")
	install := flag.Bool("install-hooks", true, "merge the bridge hook into hooks.json")
	var searchRoots []string
	flag.Func("search", "directory to scan for .code-workspace files; repeatable, default is the home directory", func(v string) error {
		searchRoots = append(searchRoots, v)
		return nil
	})
	flag.Parse()
	if len(searchRoots) == 0 && home != "" {
		searchRoots = []string{home}
	}
	if *server == "" || *token == "" {
		log.Fatal("需要 -server 和 -token")
	}
	if *hookScript == "" {
		*hookScript = defaultScript()
	}
	if *install {
		cmd := "python3 " + *hookScript
		if err := hooks.Install(*hookFile, cmd); err != nil {
			log.Printf("安装 hook 失败，实时过程暂时不可用: %v", err)
		} else {
			log.Printf("hook 已写入 %s", *hookFile)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	engine := agentd.New(ctx, *projects, *bin, searchRoots)
	engine.EnableWindows(scan.WindowsCursors())
	go func() {
		engine.SetModes(run.DetectModes(*bin))
		engine.ReplaceCatalog("")
		for {
			if engine.EnsureLogin() == nil {
				engine.RefreshUsage()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(20 * time.Second):
			}
		}
	}()
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				engine.RefreshUsage()
			}
		}
	}()
	go func() {
		engine.Scan()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				engine.Scan()
			}
		}
	}()
	mux := http.NewServeMux()
	mux.HandleFunc("/hook", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "post", http.StatusMethodNotAllowed)
			return
		}
		defer r.Body.Close()
		body := make([]byte, 0, 4096)
		buf := make([]byte, 32<<10)
		for len(body) < 2<<20 {
			n, err := r.Body.Read(buf)
			body = append(body, buf[:n]...)
			if err != nil {
				break
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(engine.Hook(body))
	})
	go func() {
		log.Printf("hook server %s", *hookAddr)
		if err := http.ListenAndServe(*hookAddr, mux); err != nil {
			log.Printf("hook server: %v", err)
		}
	}()

	for {
		if ctx.Err() != nil {
			return
		}
		err := connect(ctx, engine, *server, *token)
		if ctx.Err() != nil {
			return
		}
		log.Printf("relay disconnected: %v", err)
		engine.SetPublisher(nil)
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func connect(ctx context.Context, engine *agentd.Engine, url, token string) error {
	conn, _, err := websocket.Dial(ctx, withRole(url, "node"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		return err
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(32 << 20)
	log.Printf("connected %s", url)
	send := make(chan []byte, 256)
	writeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		for {
			select {
			case <-writeCtx.Done():
				return
			case b := <-send:
				wctx, done := context.WithTimeout(writeCtx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, b)
				done()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	engine.SetPublisher(func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		select {
		case send <- b:
		case <-writeCtx.Done():
		}
	})
	cmds := make(chan msg.Envelope, 32)
	go func() {
		for {
			select {
			case <-writeCtx.Done():
				return
			case env := <-cmds:
				engine.Command(env)
			}
		}
	}()
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env msg.Envelope
		if json.Unmarshal(b, &env) != nil {
			continue
		}
		// Reading must stay free while a transcript or a scan is in progress.
		// Otherwise a slow reply fills the socket and the relay stops forwarding
		// the next watch, which is how idle sessions never opened.
		if env.Type == "watch" || env.Type == "sessions" {
			go engine.Command(env)
			continue
		}
		select {
		case cmds <- env:
		case <-writeCtx.Done():
			return writeCtx.Err()
		}
	}
}

// nodeHome works when systemd does not set HOME.
func nodeHome() string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	if current, err := user.Current(); err == nil && current.HomeDir != "" {
		return current.HomeDir
	}
	return ""
}

func withRole(raw, role string) string {
	if strings.Contains(raw, "role=") {
		return raw
	}
	if strings.Contains(raw, "?") {
		return raw + "&role=" + role
	}
	return raw + "?role=" + role
}

func defaultScript() string {
	wd, err := os.Getwd()
	if err != nil {
		return "bridge_hook.py"
	}
	candidate := filepath.Join(wd, "hooks", "bridge_hook.py")
	if _, err := os.Stat(candidate); err == nil {
		return candidate
	}
	exe, err := os.Executable()
	if err != nil {
		return candidate
	}
	return filepath.Join(filepath.Dir(exe), "..", "hooks", "bridge_hook.py")
}
