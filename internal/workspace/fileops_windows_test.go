//go:build windows

package workspace

import "testing"

func TestWithinWindowsPaths(t *testing.T) {
	for _, tc := range []struct {
		root, p string
		want    bool
	}{
		{`C:\Src\App`, `c:\src\app\a.go`, true},
		{`C:\Src\App`, `C:\Src\App\..\other\a.go`, false},
		{`C:\Src\App`, `C:\Src\App\..\App\a.go`, true},
		{`C:\Src\App`, `D:\Src\App\a.go`, false},
	} {
		if got := Within(tc.root, tc.p); got != tc.want {
			t.Errorf("Within(%q, %q) = %v", tc.root, tc.p, got)
		}
	}
}
