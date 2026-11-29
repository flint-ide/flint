package main

import (
	"strings"
	"testing"
)

// The checks of the workspace, prompt and extension-tool APIs, with Windows
// paths on any system: case and both separators fold, and `..\` leaves the
// folder (docs/design/windows.md, stage c).
func TestWithinForWindowsPaths(t *testing.T) {
	for _, tc := range []struct {
		name, goos, path, dir string
		want                  bool
	}{
		{"unix inside", "linux", "/r/a", "/r", true},
		{"unix escape", "linux", "/r/../x", "/r", false},
		{"windows inside", "windows", `C:\Src\App\a.go`, `C:\Src\App`, true},
		{"windows case", "windows", `c:\src\APP\a.go`, `C:\Src\App`, true},
		{"windows forward slashes", "windows", `C:/Src/App/a.go`, `C:\Src\App`, true},
		{"windows escape", "windows", `C:\Src\App\..\Other\a.go`, `C:\Src\App`, false},
		{"windows sibling prefix", "windows", `C:\Src\App2\a.go`, `C:\Src\App`, false},
		{"windows other drive", "windows", `D:\Src\App\a.go`, `C:\Src\App`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := withinFor(tc.goos, tc.path, tc.dir); got != tc.want {
				t.Errorf("withinFor = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDisplayPathForWindowsPaths(t *testing.T) {
	for _, tc := range []struct {
		name, goos, file, root, want string
	}{
		{"unix inside", "linux", "/r/a/b.go", "/r", "a/b.go"},
		{"unix outside", "linux", "/x/b.go", "/r", "/x/b.go"},
		{"no file", "linux", "", "/r", "(no file open)"},
		{"windows inside", "windows", `C:\Src\App\a\b.go`, `C:\Src\App`, "a/b.go"},
		{"windows case", "windows", `c:\src\app\a\b.go`, `C:\Src\App`, "a/b.go"},
		{"windows outside", "windows", `C:\Src\Other\b.go`, `C:\Src\App`, `C:\Src\Other\b.go`},
		{"windows no root", "windows", `C:\Src\Other\b.go`, "", `C:\Src\Other\b.go`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := displayPathFor(tc.goos, tc.file, tc.root); got != tc.want {
				t.Errorf("displayPathFor = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestContainedInRootWindowsPaths(t *testing.T) {
	for _, tc := range []struct {
		name, goos, root, path string
		ok                     bool
	}{
		{"unix inside", "linux", "/r", "/r/a.go", true},
		{"unix escape", "linux", "/r", "/r/../a.go", false},
		{"windows inside", "windows", `C:\Src\App`, `C:\Src\App\a.go`, true},
		{"windows case", "windows", `C:\Src\App`, `c:\src\app\a.go`, true},
		{"windows escape", "windows", `C:\Src\App`, `C:\Src\App\..\a.go`, false},
		{"windows elsewhere", "windows", `C:\Src\App`, `C:\Windows\System32\a.dll`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := containedInRoot(tc.goos, tc.root, tc.path)
			if (err == nil) != tc.ok {
				t.Fatalf("containedInRoot = %v, want ok=%v", err, tc.ok)
			}
			if err != nil && !strings.Contains(err.Error(), "is not inside the workspace folder") {
				t.Errorf("message = %v", err)
			}
		})
	}
}
