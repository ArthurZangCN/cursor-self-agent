package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const deviceGrantFor = 7 * 24 * time.Hour

// deviceBook keeps one phone grant. A login replaces the device and starts
// another 7 days. A reconnect is accepted only for that device before expiry.
type deviceBook struct {
	path string
	mu   sync.Mutex
}

type deviceGrant struct {
	ID    string `json:"id"`
	Until int64  `json:"until"`
}

func (b *deviceBook) allow(id string, login bool, now time.Time) (bool, string) {
	if b == nil || b.path == "" {
		return true, ""
	}
	if id == "" {
		return false, "这台手机没有设备标识，请重新登录"
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	grant, err := b.load()
	if err != nil {
		return false, "设备授权暂时读不出来，请稍后再试"
	}
	if login {
		next := deviceGrant{ID: id, Until: now.Add(deviceGrantFor).Unix()}
		if err := b.save(next); err != nil {
			return false, "设备授权没有写上，请稍后再试"
		}
		return true, ""
	}
	if grant.ID == "" {
		return false, "这台手机还没有授权，请重新登录"
	}
	if grant.ID != id {
		return false, "这台手机不在已授权设备上，请重新登录"
	}
	if now.Unix() >= grant.Until {
		return false, "授权已过7天，请重新登录"
	}
	return true, ""
}

func (b *deviceBook) load() (deviceGrant, error) {
	raw, err := os.ReadFile(b.path)
	if os.IsNotExist(err) {
		return deviceGrant{}, nil
	}
	if err != nil {
		return deviceGrant{}, err
	}
	var grant deviceGrant
	if len(raw) == 0 {
		return grant, nil
	}
	if err := json.Unmarshal(raw, &grant); err != nil {
		return deviceGrant{}, err
	}
	return grant, nil
}

func (b *deviceBook) save(grant deviceGrant) error {
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	raw, err := json.Marshal(grant)
	if err != nil {
		return err
	}
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}
