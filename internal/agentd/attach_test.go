package agentd

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wslbridge/internal/msg"
)

func TestSaveAttachmentsWritesTempFiles(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	paths, err := saveAttachments([]msg.Attachment{{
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
	if !strings.HasPrefix(paths[0], attachRoot()+string(os.PathSeparator)) {
		t.Fatalf("path %s", paths[0])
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

func TestSaveAttachmentsKeepsDuplicateNames(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	paths, err := saveAttachments([]msg.Attachment{
		{Name: "photo.jpg", Data: base64.StdEncoding.EncodeToString([]byte("one"))},
		{Name: "photo.jpg", Data: base64.StdEncoding.EncodeToString([]byte("two"))},
		{Name: "photo.jpg", Data: base64.StdEncoding.EncodeToString([]byte("three"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 3 {
		t.Fatalf("paths %v", paths)
	}
	seen := map[string]struct{}{}
	for i, path := range paths {
		if _, ok := seen[path]; ok {
			t.Fatalf("duplicate path %s", path)
		}
		seen[path] = struct{}{}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"one", "two", "three"}[i]
		if string(raw) != want {
			t.Fatalf("file %s body %q", path, raw)
		}
	}
}

func TestSaveAttachmentsRejectsOversizeFile(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	raw := make([]byte, maxAttachBytes+1)
	_, err := saveAttachments([]msg.Attachment{{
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
