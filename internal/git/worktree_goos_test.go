package git

import "testing"

func TestParseWorktreesOSPaths(t *testing.T) {
	out := []byte("worktree C:/src/app\x00HEAD abc\x00branch refs/heads/main\x00\x00worktree C:/src/app.worktrees/x\x00HEAD def\x00branch refs/heads/x\x00\x00")
	for _, tc := range []struct {
		goos      string
		want0     string
		want1     string
		wantCurr0 bool
	}{
		{"windows", `C:\src\app`, `C:\src\app.worktrees\x`, true},
		{"linux", "C:/src/app", "C:/src/app.worktrees/x", true},
	} {
		list := parseWorktreesOS(tc.goos, out, tc.want0)
		if len(list) != 2 || list[0].Path != tc.want0 || list[1].Path != tc.want1 {
			t.Errorf("%s: %+v", tc.goos, list)
			continue
		}
		if list[0].Current != tc.wantCurr0 || list[1].Current {
			t.Errorf("%s: current = %v, %v", tc.goos, list[0].Current, list[1].Current)
		}
	}
}
