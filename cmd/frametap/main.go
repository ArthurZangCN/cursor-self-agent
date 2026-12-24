package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/coder/websocket"
)

func main() {
	url := os.Getenv("BRIDGE_URL")
	token := os.Getenv("BRIDGE_TOKEN")
	dir := os.Getenv("BRIDGE_FRAMES")
	if url == "" || token == "" || dir == "" {
		fmt.Fprintln(os.Stderr, "需要 BRIDGE_URL、BRIDGE_TOKEN、BRIDGE_FRAMES")
		os.Exit(2)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	conn.SetReadLimit(32 << 20)
	var sessionID string
	for {
		_, b, err := conn.Read(ctx)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		var env struct {
			Type     string `json:"type"`
			Sessions []struct {
				ID string `json:"id"`
			} `json:"sessions"`
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(b, &env) != nil {
			continue
		}
		if env.Type == "snapshot" && sessionID == "" && len(env.Sessions) > 0 {
			if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), b, 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			sessionID = env.Sessions[0].ID
			_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"watch","sessionId":"`+sessionID+`"}`))
		}
		if env.Type == "history" && env.SessionID == sessionID {
			if err := os.WriteFile(filepath.Join(dir, "history.json"), b, 0o644); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			fmt.Println("frames=2")
			return
		}
	}
}
