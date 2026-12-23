//go:build windows

package workspace

import "testing"

func TestOneFolderInTwoSpellings(t *testing.T) {
	if got := TopLevel([]string{`C:\src\a`, `c:\SRC\A`}); len(got) != 1 || got[0] != `C:\src\a` {
		t.Errorf("TopLevel = %q, want the first spelling once", got)
	}
	if err := requireInside(`C:\src`, `c:\SRC\`); err == nil {
		t.Error("the root itself passed for a file inside it")
	}
}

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
