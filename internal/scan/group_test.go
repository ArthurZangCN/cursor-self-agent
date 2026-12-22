package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCodeWorkspacesGroupsMemberFolders(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"alpha", "beta"} {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "suite.code-workspace")
	body := []byte(`{"folders":[{"path":"alpha"},{"path":"beta"}]}`)
	if err := os.WriteFile(file, body, 0o644); err != nil {
		t.Fatal(err)
	}
	projects := []Workspace{
		{ID: Slug(filepath.Join(dir, "alpha")), Path: filepath.Join(dir, "alpha"), Name: "alpha"},
		{ID: Slug(filepath.Join(dir, "beta")), Path: filepath.Join(dir, "beta"), Name: "beta"},
	}
	got := LoadCodeWorkspaces(projects)
	if len(got) != 1 || got[0].Name != "suite" {
		t.Fatalf("%+v", got)
	}
	if _, ok := got[0].Members[projects[0].ID]; !ok {
		t.Fatalf("missing alpha member: %+v", got[0].Members)
	}
	if got[0].Path != dir {
		t.Fatalf("path %s", got[0].Path)
	}
	if got[0].File != file {
		t.Fatalf("file %s", got[0].File)
	}
	if got[0].Detail != "alpha · beta" {
		t.Fatalf("detail %s", got[0].Detail)
	}
	if len(got[0].Folders) != 2 || got[0].Folders[0].Name != "alpha" || got[0].Folders[1].Name != "beta" {
		t.Fatalf("folders %+v", got[0].Folders)
	}
}
