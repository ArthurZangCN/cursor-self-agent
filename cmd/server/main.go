package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"wslbridge/internal/hub"
	"wslbridge/internal/msg"
)

func main() {
	listen := flag.String("listen", ":8080", "listen address")
	token := flag.String("token", os.Getenv("BRIDGE_TOKEN"), "shared bearer token")
	cert := flag.String("tls-cert", "", "TLS certificate")
	key := flag.String("tls-key", "", "TLS private key")
	devicesPath := flag.String("devices", "", "phone grant file; empty disables device binding")
	appDir := flag.String("app-dir", "", "directory with app.json and WSLBridge.ipa")
	flag.Parse()
	if *token == "" {
		log.Fatal("需要 -token 或环境变量 BRIDGE_TOKEN")
	}
	h := hub.New()
	guard := newGuard(24)
	devices := &deviceBook{path: *devicesPath}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/v1/status", func(w http.ResponseWriter, r *http.Request) {
		if !guard.allow(w, r, *token) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"relay": true, "node": h.NodeOnline()})
	})
	mux.HandleFunc("/v1/app", func(w http.ResponseWriter, r *http.Request) {
		serveApp(w, r, *appDir)
	})
	serveIPA := func(w http.ResponseWriter, r *http.Request) {
		if *appDir == "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Disposition", "attachment; filename=\"cursor-self-agent.ipa\"")
		http.ServeFile(w, r, filepath.Join(*appDir, "WSLBridge.ipa"))
	}
	mux.HandleFunc("/v1/cursor-self-agent.ipa", serveIPA)
	mux.HandleFunc("/v1/app.ipa", serveIPA)
	mux.HandleFunc("/v1/ws", func(w http.ResponseWriter, r *http.Request) {
		if !guard.allow(w, r, *token) {
			return
		}
		if !guard.enter() {
			http.Error(w, "too many connections", http.StatusServiceUnavailable)
			return
		}
		defer guard.leave()
		serve(h, devices, w, r)
	})
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	ln = &proxyListener{Listener: ln}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Printf("relay listening on %s", *listen)
	if *cert != "" || *key != "" {
		err = srv.ServeTLS(ln, *cert, *key)
	} else {
		err = srv.Serve(ln)
	}
	log.Fatal(err)
}

// guard slows password guessing and caps how many sockets the relay holds.
type guard struct {
	mu      sync.Mutex
	fails   map[string][]time.Time
	open    int
	maxOpen int
}

func newGuard(maxOpen int) *guard {
	return &guard{fails: map[string][]time.Time{}, maxOpen: maxOpen}
}

func (g *guard) allow(w http.ResponseWriter, r *http.Request, token string) bool {
	ip := clientIP(r)
	local := ip == "127.0.0.1" || ip == "::1"
	if !local && g.blocked(ip) {
		http.Error(w, "too many attempts", http.StatusTooManyRequests)
		return false
	}
	if authorized(r, token) {
		return true
	}
	g.fail(ip)
	// frpc delivers every public client as 127.0.0.1, so a lockout here would
	// also cut off the terminal. Failures from the proxy are only slowed down.
	if local {
		time.Sleep(200 * time.Millisecond)
	}
	http.Error(w, "unauthorized", http.StatusUnauthorized)
	return false
}

func (g *guard) blocked(ip string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fails[ip] = recent(g.fails[ip], time.Now().Add(-time.Minute))
	return len(g.fails[ip]) >= 8
}

func (g *guard) fail(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fails[ip] = append(recent(g.fails[ip], time.Now().Add(-time.Minute)), time.Now())
}

func (g *guard) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open >= g.maxOpen {
		return false
	}
	g.open++
	return true
}

func (g *guard) leave() {
	g.mu.Lock()
	if g.open > 0 {
		g.open--
	}
	g.mu.Unlock()
}

func recent(in []time.Time, after time.Time) []time.Time {
	out := in[:0]
	for _, item := range in {
		if item.After(after) {
			out = append(out, item)
		}
	}
	return out
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host == "" {
		return r.RemoteAddr
	}
	return host
}

func authorized(r *http.Request, token string) bool {
	header := r.Header.Get("Authorization")
	got := strings.TrimPrefix(header, "Bearer ")
	if got == header {
		got = ""
	}
	if len(got) != len(token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

func serveApp(w http.ResponseWriter, r *http.Request, dir string) {
	info := struct {
		Version string `json:"version"`
		Note    string `json:"note,omitempty"`
		URL     string `json:"url,omitempty"`
	}{}
	if dir != "" {
		if raw, err := os.ReadFile(filepath.Join(dir, "app.json")); err == nil {
			_ = json.Unmarshal(raw, &info)
		}
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		info.URL = scheme + "://" + r.Host + "/v1/cursor-self-agent.ipa"
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(info)
}

func serve(h *hub.Hub, devices *deviceBook, w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		log.Printf("accept: %v", err)
		return
	}
	conn.SetReadLimit(32 << 20)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.Close(websocket.StatusNormalClosure, "")

	log.Printf("accept %s", clientIP(r))
	role := r.URL.Query().Get("role")
	if role != "node" && role != "phone" {
		role = readRole(ctx, conn)
	}
	if role == "phone" {
		ok, detail := devices.allow(r.Header.Get("X-Device-Id"), r.Header.Get("X-Device-Login") == "1", time.Now())
		if !ok {
			raw, _ := json.Marshal(msg.Result{Type: "result", OK: false, Detail: detail})
			wctx, cancelWrite := context.WithTimeout(ctx, 3*time.Second)
			_ = conn.Write(wctx, websocket.MessageText, raw)
			cancelWrite()
			return
		}
	}
	buf := 256
	if role == "phone" {
		buf = 1
	}
	send := make(chan []byte, buf)
	go writeLoop(ctx, conn, send)
	switch role {
	case "node":
		h.SetNode(func(b []byte) {
			select {
			case send <- b:
			case <-ctx.Done():
			}
		})
		defer h.SetNode(nil)
		readLoop(ctx, conn, func(b []byte) { h.FromNode(b) })
	case "phone":
		h.AddPhone(send)
		defer h.RemovePhone(send)
		readLoop(ctx, conn, func(b []byte) {
			h.FromPhone(b, func(out []byte) {
				select {
				case send <- out:
				case <-ctx.Done():
				}
			})
		})
	default:
		log.Printf("rejected role %q", role)
	}
}

func readRole(ctx context.Context, conn *websocket.Conn) string {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, b, err := conn.Read(cctx)
	if err != nil {
		return ""
	}
	var env msg.Envelope
	if json.Unmarshal(b, &env) != nil {
		return ""
	}
	if env.Role != "" {
		return env.Role
	}
	if env.Type == "hello" {
		return "phone"
	}
	return ""
}

func readLoop(ctx context.Context, conn *websocket.Conn, fn func([]byte)) {
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			return
		}
		fn(b)
	}
}

func writeLoop(ctx context.Context, conn *websocket.Conn, send chan []byte) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case b := <-send:
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := conn.Write(wctx, websocket.MessageText, b)
			cancel()
			if err != nil {
				return
			}
		case <-ticker.C:
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pctx)
			cancel()
			if err != nil {
				misses++
				if misses >= 3 {
					return
				}
				continue
			}
			misses = 0
		}
	}
}
