package git

import "testing"

// Paths inside a repository are reported with "/", on every system; the
// `..\` of a Windows escape is not missed.
func TestRelInsideFor(t *testing.T) {
	for _, tc := range []struct {
		name, goos, root, path string
		want                   string
		ok                     bool
	}{
		{"unix inside", "linux", "/r", "/r/a/b.go", "a/b.go", true},
		{"unix outside", "linux", "/r", "/x/a", "", false},
		{"unix escape", "darwin", "/r", "/r/../x", "", false},
		{"windows inside", "windows", `C:\Src\App`, `C:\Src\App\pkg\b.go`, "pkg/b.go", true},
		{"windows case", "windows", `C:\Src\App`, `c:\src\app\pkg\b.go`, "pkg/b.go", true},
		{"windows escape", "windows", `C:\Src\App`, `C:\Src\App\..\Other\b.go`, "", false},
		{"windows outside", "windows", `C:\Src\App`, `C:\Src\Other\b.go`, "", false},
		{"windows other drive", "windows", `C:\Src\App`, `D:\Src\App\b.go`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := relInsideFor(tc.goos, tc.root, tc.path)
			if got != tc.want || ok != tc.ok {
				t.Errorf("relInsideFor = %q, %v; want %q, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
