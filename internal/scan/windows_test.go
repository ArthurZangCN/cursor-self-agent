package scan

import "testing"

func TestWindowsSlugAndMountPath(t *testing.T) {
	if got := MountWindowsPath(`D:\demo-app`); got != "/mnt/d/demo-app" {
		t.Fatalf("windows mount %s", got)
	}
	if got := WindowsSlug(`D:\demo-app`); got != "d-demo-app" {
		t.Fatalf("windows slug %s", got)
	}
	if got := WindowsSlug("/mnt/d/demo-app"); got != "d-demo-app" {
		t.Fatalf("mount slug %s", got)
	}
	if got := ResolveWindowsPath("d-demo-app"); got != "" && got != "/mnt/d/demo-app" {
		t.Fatalf("mount %s", got)
	}
	if got := windowsURIPath("file:///d%3A/demo-app"); got != "/mnt/d/demo-app" {
		t.Fatalf("uri %s", got)
	}
	if ProjectSlug("/srv/demo/app") != "srv-demo-app" {
		t.Fatal(ProjectSlug("/srv/demo/app"))
	}
}
