package runconfig

import "testing"

// A run configuration's cwd, package and program stay inside the folder: on
// Windows `..\x` and `a\..\..\x` leave it as much as `../x` does.
func TestEscapesFor(t *testing.T) {
	for _, tc := range []struct {
		goos, rel string
		want      bool
	}{
		{"linux", "sub/dir", false},
		{"linux", "../x", true},
		{"linux", "a/../../x", true},
		{"linux", "a/../b", false},
		{"linux", "..", true},
		{"linux", "/abs", true},
		{"linux", `..\x`, false}, // a file name character there
		{"windows", `sub\dir`, false},
		{"windows", "sub/dir", false},
		{"windows", `..\x`, true},
		{"windows", `a\..\..\x`, true},
		{"windows", `a\..\b`, false},
		{"windows", "a/../../x", true},
		{"windows", "..", true},
		{"windows", `\abs`, true},
		{"windows", `C:\abs`, true},
		{"windows", `C:x`, true}, // relative to the drive's current folder
		{"windows", `..foo\x`, false},
	} {
		if got := escapesFor(tc.goos, tc.rel); got != tc.want {
			t.Errorf("escapesFor(%s, %q) = %v, want %v", tc.goos, tc.rel, got, tc.want)
		}
	}
}
