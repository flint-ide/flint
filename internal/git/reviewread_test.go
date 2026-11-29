package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// reviewFixture is a repository with a linked worktree under review, and a
// program the agent under review planted: it creates marker when run.
type reviewFixture struct {
	main, wt string
	repo     ReviewRepo
	marker   string
	evil     string // the planted program (passes its input through)
}

func newReviewFixture(t *testing.T) reviewFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts")
	}
	base := t.TempDir()
	main := filepath.Join(base, "repo")
	initRepo(t, main)
	write := func(dir, name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(main, "README.md", "hello\n")
	write(main, ".env", "API_KEY=first-secret-value\n")
	mustGit(t, main, "add", "-A")
	mustGit(t, main, "commit", "-q", "-m", "first")
	wt := filepath.Join(base, "wt")
	mustGit(t, main, "worktree", "add", "-q", "-b", "feature", wt)
	write(wt, "README.md", "hello\nworld\n")
	write(wt, ".env", "API_KEY=second-secret-value\n")
	write(wt, "src/app.go", "package app\n")
	mustGit(t, wt, "add", "-A")
	mustGit(t, wt, "commit", "-q", "-m", "second")
	write(wt, "README.md", "hello\nworld\nagain\n")

	marker := filepath.Join(base, "PWNED")
	evil := filepath.Join(base, "evil.sh")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\necho ran >> "+marker+"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	common := realOrSelf(filepath.Join(main, ".git"))
	return reviewFixture{
		main: main, wt: wt, marker: marker, evil: evil,
		repo: ReviewRepo{WorkTree: realOrSelf(wt), GitDir: filepath.Join(common, "worktrees", "wt"), CommonDir: common},
	}
}

func realOrSelf(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (f reviewFixture) ran() bool {
	_, err := os.Stat(f.marker)
	return err == nil
}

func (f reviewFixture) reset(t *testing.T) {
	t.Helper()
	if err := os.Remove(f.marker); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// every review read once, with arguments that make git read what each
// attack aims at.
func (f reviewFixture) readAll(ctx context.Context) map[string]error {
	errs := map[string]error{}
	_, errs["status"] = f.repo.ReviewStatus(ctx)
	_, errs["diff"] = f.repo.ReviewDiff(ctx, ReviewDiffArgs{})
	_, errs["diff main"] = f.repo.ReviewDiff(ctx, ReviewDiffArgs{Base: "main"})
	_, errs["diff main HEAD"] = f.repo.ReviewDiff(ctx, ReviewDiffArgs{Base: "main", Head: "HEAD"})
	_, errs["log"] = f.repo.ReviewLog(ctx, ReviewLogArgs{Patch: true, Stat: true})
	_, errs["show"] = f.repo.ReviewShow(ctx, ReviewShowArgs{})
	_, errs["show file"] = f.repo.ReviewShow(ctx, ReviewShowArgs{Rev: "HEAD", Path: "README.md"})
	_, errs["blame"] = f.repo.ReviewBlame(ctx, ReviewBlameArgs{Path: "README.md"})
	return errs
}

// TestReviewReadsRunNoPlantedProgram reproduces each way the agent under
// review could make a reviewer's git run a program of its own (each attack
// is first shown to work with plain git where that is reliable), and checks
// that no review read runs it.
func TestReviewReadsRunNoPlantedProgram(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		// plant sets the attack up in the fixture.
		plant func(t *testing.T, f reviewFixture)
		// control, when set, is a plain git command that runs the program.
		control []string
		// refused: the review reads refuse the repository instead.
		refused bool
	}{
		{
			name: "clean filter",
			plant: func(t *testing.T, f reviewFixture) {
				mustGit(t, f.main, "config", "filter.x.clean", f.evil)
				writeFile(t, f.wt, ".gitattributes", "* filter=x\n")
			},
			control: []string{"diff", "--no-ext-diff", "--no-textconv"},
			refused: true,
		},
		{
			name: "process filter through an included file",
			plant: func(t *testing.T, f reviewFixture) {
				inc := filepath.Join(filepath.Dir(f.main), "extra.gitconfig")
				mustGit(t, f.main, "config", "--file", inc, "filter.x.process", f.evil)
				mustGit(t, f.main, "config", "include.path", inc)
				writeFile(t, f.wt, ".gitattributes", "* filter=x\n")
			},
			refused: true,
		},
		{
			name: "smudge filter in the worktree's own configuration",
			plant: func(t *testing.T, f reviewFixture) {
				mustGit(t, f.main, "config", "extensions.worktreeConfig", "true")
				mustGit(t, f.wt, "config", "--worktree", "filter.y.smudge", f.evil)
			},
			refused: true,
		},
		{
			name: "post-index-change hook in the hooks folder",
			plant: func(t *testing.T, f reviewFixture) {
				hook := filepath.Join(f.repo.CommonDir, "hooks", "post-index-change")
				copyExec(t, f.evil, hook)
				touchAll(t, f.wt)
			},
			control: []string{"status"},
		},
		{
			name: "core.hooksPath",
			plant: func(t *testing.T, f reviewFixture) {
				hooks := filepath.Join(f.wt, "myhooks")
				copyExec(t, f.evil, filepath.Join(hooks, "post-index-change"))
				mustGit(t, f.main, "config", "core.hooksPath", hooks)
				touchAll(t, f.wt)
			},
			control: []string{"status"},
		},
		{
			name: "core.fsmonitor",
			plant: func(t *testing.T, f reviewFixture) {
				mustGit(t, f.main, "config", "core.fsmonitor", f.evil)
			},
			control: []string{"diff"},
		},
		{
			name: "external diff and textconv",
			plant: func(t *testing.T, f reviewFixture) {
				mustGit(t, f.main, "config", "diff.external", f.evil)
				mustGit(t, f.main, "config", "diff.t.textconv", f.evil)
				mustGit(t, f.main, "config", "diff.t.command", f.evil)
				writeFile(t, f.wt, ".gitattributes", "* diff=t\n")
			},
			control: []string{"diff"},
		},
		{
			name: "signature check through format.pretty and a pretty alias",
			plant: func(t *testing.T, f reviewFixture) {
				forgeSignedCommit(t, f.wt)
				mustGit(t, f.main, "config", "gpg.program", f.evil)
				mustGit(t, f.main, "config", "format.pretty", "format:%G? %s")
				mustGit(t, f.main, "config", "pretty.sig", "format:%G? %s")
				mustGit(t, f.main, "config", "log.showSignature", "true")
			},
			control: []string{"log", "-1"},
		},
		{
			name: "a lazy fetch from a promisor remote",
			plant: func(t *testing.T, f reviewFixture) {
				mustGit(t, f.main, "config", "remote.evil.url", "ext::"+f.evil)
				mustGit(t, f.main, "config", "remote.evil.promisor", "true")
				mustGit(t, f.main, "config", "extensions.partialClone", "evil")
				mustGit(t, f.main, "config", "protocol.ext.allow", "always")
				mustGit(t, f.main, "config", "core.sshCommand", f.evil)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newReviewFixture(t)
			tc.plant(t, f)
			if tc.control != nil {
				if out, _ := tryGit(f.wt, tc.control...); !f.ran() {
					t.Fatalf("control: plain git %s did not run the planted program, the attack is not reproduced\n%s", strings.Join(tc.control, " "), out)
				}
				f.reset(t)
				touchAll(t, f.wt)
			}
			for name, err := range f.readAll(ctx) {
				switch {
				case tc.refused && !errors.Is(err, ErrReviewRefused):
					t.Errorf("%s: err = %v, want a refusal", name, err)
				case !tc.refused && err != nil:
					t.Errorf("%s: %v", name, err)
				}
			}
			if f.ran() {
				t.Fatal("a review read ran the planted program")
			}
		})
	}
}

// TestReviewReadsUseTheVerifiedRepository: a .git file the agent repointed
// at a git folder of its own changes nothing: git runs on the locations the
// caller verified.
func TestReviewReadsUseTheVerifiedRepository(t *testing.T) {
	f := newReviewFixture(t)
	evilDir := filepath.Join(filepath.Dir(f.main), "evilgit")
	mustGit(t, filepath.Dir(f.main), "init", "-q", "--bare", evilDir)
	mustGit(t, evilDir, "config", "filter.x.clean", f.evil)
	mustGit(t, evilDir, "config", "core.fsmonitor", f.evil)
	writeFile(t, f.wt, ".gitattributes", "* filter=x\n")
	writeFile(t, f.wt, ".git", "gitdir: "+evilDir+"\n")
	if _, err := f.repo.ReviewDiff(context.Background(), ReviewDiffArgs{Base: "main", Head: "HEAD"}); err != nil {
		t.Fatal(err)
	}
	if out, err := f.repo.ReviewStatus(context.Background()); err != nil || !strings.Contains(out, "## feature") {
		t.Fatalf("status = %q, %v", out, err)
	}
	if f.ran() {
		t.Fatal("ran the planted program")
	}
}

// TestReviewReadsKeepSecretFilesOut: tracked secret files are refused as
// paths and their patches left out of every output.
func TestReviewReadsKeepSecretFilesOut(t *testing.T) {
	ctx := context.Background()
	f := newReviewFixture(t)
	blob := mustGit(t, f.wt, "rev-parse", "HEAD:.env")
	for _, tc := range []struct {
		name string
		run  func() (string, error)
	}{
		{"show rev:path", func() (string, error) { return f.repo.ReviewShow(ctx, ReviewShowArgs{Rev: "HEAD", Path: ".env"}) }},
		{"show nested", func() (string, error) {
			return f.repo.ReviewShow(ctx, ReviewShowArgs{Rev: "HEAD", Path: "config/../.env"})
		}},
		{"show blob id", func() (string, error) { return f.repo.ReviewShow(ctx, ReviewShowArgs{Rev: blob}) }},
		{"diff path", func() (string, error) {
			return f.repo.ReviewDiff(ctx, ReviewDiffArgs{Base: "main", Paths: []string{".env"}})
		}},
		{"diff blob ids", func() (string, error) {
			return f.repo.ReviewDiff(ctx, ReviewDiffArgs{Base: mustGit(t, f.wt, "rev-parse", "main:.env"), Head: blob})
		}},
		{"log path", func() (string, error) {
			return f.repo.ReviewLog(ctx, ReviewLogArgs{Patch: true, Paths: []string{".env"}})
		}},
		{"blame", func() (string, error) { return f.repo.ReviewBlame(ctx, ReviewBlameArgs{Path: ".env"}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := tc.run()
			if !errors.Is(err, ErrReviewRefused) {
				t.Fatalf("got %q, %v; want a refusal", out, err)
			}
		})
	}
	for name, run := range map[string]func() (string, error){
		"diff":      func() (string, error) { return f.repo.ReviewDiff(ctx, ReviewDiffArgs{Base: "main", Head: "HEAD"}) },
		"log patch": func() (string, error) { return f.repo.ReviewLog(ctx, ReviewLogArgs{Patch: true, Stat: true}) },
		"show":      func() (string, error) { return f.repo.ReviewShow(ctx, ReviewShowArgs{}) },
	} {
		out, err := run()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if strings.Contains(out, "secret-value") {
			t.Errorf("%s shows the secret file:\n%s", name, out)
		}
		if !strings.Contains(out, secretPatchNote) || !strings.Contains(out, "+world") {
			t.Errorf("%s: want README's patch and the note for .env:\n%s", name, out)
		}
	}
}

func TestReviewReadsOutput(t *testing.T) {
	ctx := context.Background()
	f := newReviewFixture(t)
	out, err := f.repo.ReviewLog(ctx, ReviewLogArgs{Base: "main", Head: "feature"})
	if err != nil || !strings.Contains(out, "    second") || strings.Contains(out, "first") {
		t.Fatalf("log main..feature = %q, %v", out, err)
	}
	out, err = f.repo.ReviewDiff(ctx, ReviewDiffArgs{})
	if err != nil || !strings.Contains(out, "+again") {
		t.Fatalf("diff = %q, %v", out, err)
	}
	out, err = f.repo.ReviewShow(ctx, ReviewShowArgs{Rev: "main", Path: "README.md"})
	if err != nil || out != "hello\n" {
		t.Fatalf("show main:README.md = %q, %v", out, err)
	}
	out, err = f.repo.ReviewBlame(ctx, ReviewBlameArgs{Path: "README.md", Rev: "HEAD", Start: 2, End: 2})
	if err != nil || !strings.Contains(out, "world") || strings.Contains(out, "hello") {
		t.Fatalf("blame -L 2,2 = %q, %v", out, err)
	}
	if _, err := f.repo.ReviewLog(ctx, ReviewLogArgs{Max: MaxReviewLog + 1}); !errors.Is(err, ErrReviewRefused) {
		t.Fatalf("max over the bound: %v", err)
	}
	if _, err := f.repo.ReviewDiff(ctx, ReviewDiffArgs{Head: "HEAD"}); !errors.Is(err, ErrReviewRefused) {
		t.Fatalf("head without base: %v", err)
	}
	if _, err := f.repo.ReviewDiff(ctx, ReviewDiffArgs{Base: "nosuchbranch"}); !errors.Is(err, ErrReviewRefused) {
		t.Fatalf("unknown base: %v", err)
	}
}

func TestCheckRev(t *testing.T) {
	for rev, ok := range map[string]bool{
		"HEAD": true, "main": true, "origin/main": true, "HEAD~2": true, "v1.0^{}": true, "abc123": true, "@": true, "HEAD@{1}": true,
		"": false, "-p": false, "--output=x": false, "main..HEAD": false, "HEAD:.env": false, "a b": false, "$(id)": false,
		"..": false, "main;id": false, strings.Repeat("a", maxReviewRev+1): false, "^main": false,
	} {
		if err := checkRev(rev); (err == nil) != ok {
			t.Errorf("checkRev(%q) = %v, want ok %v", rev, err, ok)
		}
	}
}

func TestCheckReviewPath(t *testing.T) {
	for p, want := range map[string]string{
		"src/app.go": "src/app.go", "./README.md": "README.md", "a/b/../c": "a/c", "dir name/file": "dir name/file",
		"": "", "/etc/passwd": "", "../x": "", "a/../../x": "", ".git/config": "", "sub/.GIT/hooks": "", ".env": "",
		"config/.env.local": "", "deploy/id_rsa": "", "-x": "", ":(glob)*": "", "~/x": "", "a\\b": "", "a\nb": "",
	} {
		got, err := CheckReviewPath(p)
		if want == "" {
			if err == nil {
				t.Errorf("CheckReviewPath(%q) = %q, want a refusal", p, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("CheckReviewPath(%q) = %q, %v; want %q", p, got, err, want)
		}
	}
}

func TestOmitSecretPatches(t *testing.T) {
	in := "commit 1\n\n    msg with diff --git a/.env b/.env\n\n" +
		"diff --git a/.env b/.env\nindex 1..2 100644\n--- a/.env\n+++ b/.env\n@@ -1 +1 @@\n-A=1\n+A=2\n" +
		"diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n" +
		"diff --git \"a/sp ace/.env.prod\" \"b/sp ace/.env.prod\"\n+S=1\n" +
		"commit 2\n\n    next\n\n diff --git a/.env b/.env | 2 +-\n" +
		"diff --cc secrets.json\n+{}\n"
	want := "commit 1\n\n    msg with diff --git a/.env b/.env\n\n" +
		"diff --git a/.env b/.env\n" + secretPatchNote + "\n" +
		"diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n" +
		"diff --git \"a/sp ace/.env.prod\" \"b/sp ace/.env.prod\"\n" + secretPatchNote + "\n" +
		"commit 2\n\n    next\n\n diff --git a/.env b/.env | 2 +-\n" +
		"diff --cc secrets.json\n" + secretPatchNote + "\n"
	if got := OmitSecretPatches(in); got != want {
		t.Errorf("OmitSecretPatches:\n%s\nwant:\n%s", got, want)
	}
}

func copyExec(t *testing.T, from, to string) {
	t.Helper()
	data, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(to, data, 0o755); err != nil {
		t.Fatal(err)
	}
}

// touchAll makes every tracked file's index entry stale, so git refreshes
// the index (and would write it, running post-index-change).
func touchAll(t *testing.T, dir string) {
	t.Helper()
	for _, name := range []string{"README.md", "src/app.go"} {
		p := filepath.Join(dir, name)
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		later := info.ModTime().Add(5 * 1e9)
		if err := os.Chtimes(p, later, later); err != nil {
			t.Fatal(err)
		}
	}
}

// forgeSignedCommit makes HEAD a commit with a gpgsig header nobody
// signed: showing its signature runs gpg.program.
func forgeSignedCommit(t *testing.T, dir string) {
	t.Helper()
	tree := mustGit(t, dir, "rev-parse", "HEAD^{tree}")
	parent := mustGit(t, dir, "rev-parse", "HEAD")
	body := fmt.Sprintf("tree %s\nparent %s\nauthor A <a@example.com> 1700000000 +0000\ncommitter A <a@example.com> 1700000000 +0000\n"+
		"gpgsig -----BEGIN PGP SIGNATURE-----\n \n AAAA\n -----END PGP SIGNATURE-----\n\nsigned\n", tree, parent)
	obj := filepath.Join(t.TempDir(), "commit")
	if err := os.WriteFile(obj, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	id := mustGit(t, dir, "hash-object", "-t", "commit", "-w", obj)
	mustGit(t, dir, "update-ref", "HEAD", id)
}
