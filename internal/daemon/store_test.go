package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestListStoresReadsMeta(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GROK_DAEMON_SESSIONS", root)
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := []byte(`{"sessionId":"` + id + `","title":"demo session","workspacePaths":["/srv/demo-app"],"isArchived":false,"updatedAtMs":1700000000000}`)
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.sqlite"), []byte("sqlite"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := ListStores()
	if len(list) != 1 || list[0].ID != id || list[0].Title != "demo session" {
		t.Fatalf("stores %+v", list)
	}
}

func TestSQLiteLinesReadsStore(t *testing.T) {
	if _, err := exec.LookPath("sqlite3"); err != nil {
		t.Skip("sqlite3 is required")
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "session.sqlite")
	cmd := exec.Command("sqlite3", db, "create table cursorDiskKV(key text, value blob); insert into cursorDiskKV values('agentHost:prompt:1', x'7b7d');")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sqlite3: %v %s", err, out)
	}
	lines, err := sqliteLines(db, "select count(*) from cursorDiskKV")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "1" {
		t.Fatalf("lines %v", lines)
	}
	copied, snap, err := snapshotStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(snap)
	copiedLines, err := sqliteQuery(copied, "select count(*) from cursorDiskKV")
	if err != nil {
		t.Fatal(err)
	}
	if len(copiedLines) != 1 || copiedLines[0] != "1" {
		t.Fatalf("copied %v", copiedLines)
	}
}
