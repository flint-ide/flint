package agentsession

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestReviewGitAllows(t *testing.T) {
	for _, tc := range []struct {
		cmd  string
		want []string // nil: just check it is allowed
	}{
		{"git diff", []string{"git", "diff"}},
		{"git diff main...HEAD -- internal/x.go", []string{"git", "diff", "main...HEAD", "--", "internal/x.go"}},
		{"git --no-pager diff --stat --cached", nil},
		{"git -P diff -U5 --no-ext-diff --no-textconv", nil},
		{"git --no-optional-locks status --porcelain=v2 -uno", nil},
		{"git status -s -b", nil},
		{"git log --oneline -20 main..HEAD", nil},
		{"git log -n 5 --format='%h %an %s'", []string{"git", "log", "-n", "5", "--format=%h %an %s"}},
		{`git log --pretty="format:%h %s" --since=2.weeks`, []string{"git", "log", "--pretty=format:%h %s", "--since=2.weeks"}},
		{"git log -L10,20:internal/x.go", nil},
		{"git log -S'needle' --all", []string{"git", "log", "-Sneedle", "--all"}},
		{"git show HEAD~1 --stat", nil},
		{"git show HEAD:internal/x.go", nil},
		{"git show abc123 -M50% --diff-filter=AM", nil},
		{"git blame -L 10,20 -w -- internal/x.go", nil},
		{"git blame --porcelain --no-textconv internal/x.go", nil},
		{"git\tdiff  --name-only", []string{"git", "diff", "--name-only"}},
	} {
		got, err := ReviewGit(tc.cmd)
		if err != nil {
			t.Errorf("ReviewGit(%q) refused: %v", tc.cmd, err)
			continue
		}
		if tc.want != nil && !slices.Equal(got, tc.want) {
			t.Errorf("ReviewGit(%q) = %q, want %q", tc.cmd, got, tc.want)
		}
	}
}

func TestReviewGitRefuses(t *testing.T) {
	for _, cmd := range []string{
		"",
		"   ",
		"git",
		"ls -la",
		"/usr/bin/git diff",
		"./git diff",
		"GIT_PAGER=less git diff",
		"git diff | head",
		"git diff; rm -rf .",
		"git diff && git push",
		"git diff & sleep 1",
		"git diff > out.txt",
		"git diff < in",
		"git diff $(echo x)",
		"git diff `echo x`",
		"git log --format=\"$HOME\"",
		"git diff *.go",
		"git diff ?.go",
		"git diff [ab].go",
		"git diff {a,b}.go",
		"git diff # comment",
		"git diff !x",
		"git diff\nrm x",
		"git diff \\x",
		"git diff 'unterminated",
		"git diff (x)",
		"git diff\x00",
		"git diff ünï",
		"git diff '\x1b[31m'",
		"git -c core.pager=sh diff",
		"git -C /tmp diff",
		"git --git-dir=/tmp/x diff",
		"git --work-tree=/tmp diff",
		"git --exec-path=/tmp diff",
		"git --paginate diff",
		"git -p diff",
		"git --config-env=a=b diff",
		"git push",
		"git commit -m x",
		"git grep foo",
		"git config --list",
		"git checkout main",
		"git diff --output=x.txt",
		"git diff --ext-diff",
		"git diff --textconv",
		"git diff --no-index a b",
		"git diff -Oorder.txt",
		"git diff -O order.txt",
		"git log --show-signature",
		"git log --format=%G?",
		"git log --pretty=format:%GS",
		"git diff --submodule=diff",
		"git blame --contents=x a.go",
		"git blame --ignore-revs-file=x a.go",
		"git diff -- /etc/passwd",
		"git diff -- ../other/x",
		"git diff -- a/../../x",
		"git diff ..",
		"git log -L1,2:/etc/passwd",
		"git diff --relative=../x",
		"git diff ~/x",
		"git diff =ls",
		"git diff --unknown-option",
		"git log -n",
		"git log -n x",
		"git diff --unified",
		"git status --open-files-in-pager",
		"git diff -c",
		"git diff " + strings.Repeat("a ", 70),
		"git diff " + strings.Repeat("a", 4100),
	} {
		got, err := ReviewGit(cmd)
		if err == nil {
			t.Errorf("ReviewGit(%q) = %q, want refused", cmd, got)
		} else if !errors.Is(err, ErrReviewGit) {
			t.Errorf("ReviewGit(%q): %v does not wrap ErrReviewGit", cmd, err)
		}
	}
}

// The option table is a security limit: these stay out of it.
func TestReviewGitOptionTable(t *testing.T) {
	for sub, specs := range reviewGitOptions {
		for _, bad := range []string{"--output=", "--ext-diff", "--textconv", "-O#", "--no-index", "--show-signature", "--submodule=?", "--contents=", "--ignore-revs-file=", "--open-files-in-pager=?", "-c"} {
			if slices.Contains(specs, bad) {
				t.Errorf("git %s allows %s", sub, bad)
			}
		}
	}
	if len(reviewGitOptions) != len(ReviewGitCommands) {
		t.Errorf("option table has %d subcommands, want %v", len(reviewGitOptions), ReviewGitCommands)
	}
}
