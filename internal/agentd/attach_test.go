package agentd

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wslbridge/internal/msg"
)

func TestSaveAttachmentsWritesWorkspaceFiles(t *testing.T) {
	dir := t.TempDir()
	paths, err := saveAttachments(dir, []msg.Attachment{{
		Name: "shot.png",
		Mime: "image/png",
		Data: base64.StdEncoding.EncodeToString([]byte("png-bytes")),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("paths %v", paths)
	}
	if !strings.Contains(paths[0], attachDirName) {
		t.Fatalf("path %s", paths[0])
	}
	raw, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "png-bytes" {
		t.Fatalf("body %q", raw)
	}
	note := withAttachmentNote("看这张图", paths)
	if !strings.Contains(note, "看这张图") || !strings.Contains(note, paths[0]) {
		t.Fatalf("note %s", note)
	}
}

func TestSaveAttachmentsRejectsOversizeFile(t *testing.T) {
	dir := t.TempDir()
	raw := make([]byte, maxAttachBytes+1)
	_, err := saveAttachments(dir, []msg.Attachment{{
		Name: "big.bin",
		Data: base64.StdEncoding.EncodeToString(raw),
	}})
	if err == nil {
		t.Fatal("expected oversize rejection")
	}
}

func TestSafeAttachNameDropsPath(t *testing.T) {
	if got := safeAttachName(`..\..\etc\passwd`, 0); got != "passwd" {
		t.Fatalf("name %s", got)
	}
	if got := safeAttachName("照片 1.jpg", 1); !strings.HasSuffix(got, ".jpg") {
		t.Fatalf("name %s", got)
	}
	_ = filepath.Separator
}
