package testrun

import "testing"

// A test file counts as inside the folder by Windows rules on Windows: case
// does not matter, both separators work, and `..\` leaves.
func TestWithinFor(t *testing.T) {
	for _, tc := range []struct {
		name, goos, path, dir string
		want                  bool
	}{
		{"unix inside", "linux", "/r/a_test.go", "/r", true},
		{"unix escape", "linux", "/r/../x/a_test.go", "/r", false},
		{"unix other case", "linux", "/R/a", "/r", false},
		{"windows inside", "windows", `C:\Src\App\a_test.go`, `C:\Src\App`, true},
		{"windows other case and slashes", "windows", `c:/src/app/a_test.go`, `C:\Src\App`, true},
		{"windows escape", "windows", `C:\Src\App\..\Other\a_test.go`, `C:\Src\App`, false},
		{"windows sibling prefix", "windows", `C:\Src\Application\a_test.go`, `C:\Src\App`, false},
		{"windows other drive", "windows", `D:\Src\App\a_test.go`, `C:\Src\App`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := withinFor(tc.goos, tc.path, tc.dir); got != tc.want {
				t.Errorf("withinFor = %v, want %v", got, tc.want)
			}
		})
	}
}
