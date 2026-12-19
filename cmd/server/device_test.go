package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDeviceGrantIsOnePhoneForSevenDays(t *testing.T) {
	book := &deviceBook{path: filepath.Join(t.TempDir(), "devices.json")}
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if ok, detail := book.allow("phone-a", false, now); ok || detail == "" {
		t.Fatalf("missing grant ok=%v detail=%q", ok, detail)
	}
	if ok, detail := book.allow("phone-a", true, now); !ok || detail != "" {
		t.Fatalf("login ok=%v detail=%q", ok, detail)
	}
	if ok, _ := book.allow("phone-a", false, now.Add(6*24*time.Hour)); !ok {
		t.Fatal("same phone should stay inside 7 days")
	}
	if ok, detail := book.allow("phone-b", false, now); ok || detail == "" {
		t.Fatalf("other phone ok=%v detail=%q", ok, detail)
	}
	if ok, _ := book.allow("phone-a", false, now.Add(8*24*time.Hour)); ok {
		t.Fatal("expired phone should need a new login")
	}
	if ok, _ := book.allow("phone-b", true, now.Add(8*24*time.Hour)); !ok {
		t.Fatal("explicit login should replace the device")
	}
	if ok, _ := book.allow("phone-a", false, now.Add(8*24*time.Hour)); ok {
		t.Fatal("replaced phone should be rejected")
	}
}
