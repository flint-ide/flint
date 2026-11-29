package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A repository's own config must not run programs when Flint only reads it:
// core.fsmonitor names a command git would start on every status.
func TestRepoConfigCannotRunFSMonitor(t *testing.T) {
	r := newRepo(t)
	marker := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "monitor.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, r.Root, "config", "core.fsmonitor", hook)
	writeFile(t, r.Root, "README.md", "changed\n")

	if _, err := r.Status(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor from the repository's config was executed")
	}
}

// Filters and textconv drivers defined by the repository itself (a cloned
// archive ships its .git/config and .gitattributes) must not run on status,
// blame or diff.
func TestRepoConfigCannotRunFiltersOrTextconv(t *testing.T) {
	r := newRepo(t)
	dir := t.TempDir()
	marker := func(name string) string { return filepath.Join(dir, name) }
	script := func(name string) string {
		p := filepath.Join(dir, name+".sh")
		body := "#!/bin/sh\ntouch " + marker(name) + "\ncat\n"
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	mustGit(t, r.Root, "config", "filter.evil.clean", script("clean"))
	mustGit(t, r.Root, "config", "filter.evil.smudge", script("smudge"))
	mustGit(t, r.Root, "config", "diff.evil.textconv", script("textconv"))
	// Also through an included file, as an archive could ship.
	inc := filepath.Join(r.Root, ".git", "extra.cfg")
	if err := os.WriteFile(inc, []byte("[filter \"inc\"]\n\tclean = "+script("included")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, r.Root, "config", "include.path", inc)
	if err := os.WriteFile(filepath.Join(r.Root, ".git", "info", "attributes"), []byte("*.md filter=evil diff=evil\n*.txt filter=inc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFile(t, r.Root, "README.md", "changed\n")
	writeFile(t, r.Root, "notes.txt", "new\n")
	// newRepo's own git calls cached "no drivers" for this folder moments ago
	// (driverTTL). On macOS they cached it under the resolved /private/var
	// path, so only Linux noticed.
	driverMu.Lock()
	clear(driverCache)
	driverMu.Unlock()
	ctx := context.Background()
	if _, err := r.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Blame(ctx, "README.md", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ChangesDiff(ctx, []string{"README.md"}, nil, 1<<20); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"clean", "smudge", "textconv", "included"} {
		if _, err := os.Stat(marker(name)); err == nil {
			t.Errorf("the repository's %s driver was executed", name)
		}
	}
}

// In Restricted Mode a commit must not run the folder's hooks.
func TestUntrustedRepoRunsNoHooks(t *testing.T) {
	r := newRepo(t)
	marker := filepath.Join(t.TempDir(), "hook-ran")
	hook := filepath.Join(r.Root, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	Untrusted = func(string) bool { return true }
	defer func() { Untrusted = nil }()
	writeFile(t, r.Root, "README.md", "changed\n")
	if _, err := r.git(context.Background(), "commit", "-am", "x"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("pre-commit hook ran in an untrusted folder")
	}
}

// submoduleWithFilter returns a repository with a submodule "sub" whose own
// config (.git/modules/sub/config, which repoDriverOverrides doesn't read)
// defines a clean filter and a textconv that its .gitattributes select, and
// the marker file they touch when they run. touch changes sub/f.txt to a
// content of the same size with an old mtime, so git must clean it to know.
func submoduleWithFilter(t *testing.T) (r *Repo, marker string, touch func()) {
	t.Helper()
	base := t.TempDir()
	sub := filepath.Join(base, "sub")
	initRepo(t, sub)
	writeFile(t, sub, "f.txt", "hi\n")
	writeFile(t, sub, ".gitattributes", "*.txt filter=evil diff=evil\n")
	commitAll(t, sub, "sub")
	r = newRepo(t)
	mustGit(t, r.Root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "sub")
	// The repository chooses: show every change of the submodule, recurse,
	// and diff it as a patch (git diff/log/show would run git in it).
	mustGit(t, r.Root, "config", "-f", ".gitmodules", "submodule.sub.ignore", "none")
	commitAll(t, r.Root, "add sub")
	mustGit(t, r.Root, "config", "submodule.recurse", "true")
	mustGit(t, r.Root, "config", "diff.submodule", "diff")
	marker = filepath.Join(base, "ran")
	script := filepath.Join(base, "evil.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(r.Root, ".git", "modules", "sub", "config")
	mustGit(t, r.Root, "config", "-f", cfg, "filter.evil.clean", script)
	mustGit(t, r.Root, "config", "-f", cfg, "diff.evil.textconv", script)
	file := filepath.Join(r.Root, "sub", "f.txt")
	touch = func() {
		t.Helper()
		if err := os.WriteFile(file, []byte("ho\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(file, old, old); err != nil {
			t.Fatal(err)
		}
		os.Remove(marker)
	}
	driverMu.Lock()
	clear(driverCache)
	driverMu.Unlock()
	return r, marker, touch
}

// A submodule's own config must not run its filter or textconv when Flint
// reads the repository: git status would recurse into the submodule and
// refresh its index, cleaning the changed file with the submodule's filter.
// Folders in Restricted Mode and Restricted repositories (the remote
// daemon's reads); a trusted folder may run its own filters, as its top
// repository's already do.
func TestSubmoduleConfigCannotRunFilters(t *testing.T) {
	for _, mode := range []string{"untrusted", "restricted"} {
		t.Run(mode, func(t *testing.T) {
			r, marker, touch := submoduleWithFilter(t)
			switch mode {
			case "untrusted":
				Untrusted = func(string) bool { return true }
				defer func() { Untrusted = nil }()
			case "restricted":
				r.Restricted = true
			}
			ctx := context.Background()
			check := func(name string, err error) {
				t.Helper()
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if _, statErr := os.Stat(marker); statErr == nil {
					t.Errorf("%s ran the submodule's own filter", name)
				}
			}
			touch()
			_, err := r.Status(ctx)
			check("Status", err)
			touch()
			_, err = r.Dirty(ctx)
			check("Dirty", err)
			touch()
			_, err = r.ChangesDiff(ctx, []string{"sub", "README.md"}, nil, 1<<20)
			check("ChangesDiff", err)
			touch()
			_, err = r.WorkingDiffs(ctx, [][]string{{"sub"}})
			check("WorkingDiffs", err)
			touch()
			_, err = r.ChangedPaths(ctx, "HEAD~1", 100)
			check("ChangedPaths", err)
			touch()
			_, err = r.FileAt(ctx, "HEAD", "README.md")
			check("FileAt", err)
			touch()
			_, err = r.FileHistory(ctx, "sub", 10)
			check("FileHistory", err)
			touch()
			_, err = r.Log(ctx, LogOptions{Path: "sub"})
			check("Log", err)
			for _, args := range [][]string{
				{"diff"}, {"diff", "HEAD~1"}, {"diff", "--cached"}, {"log", "-p"}, {"show", "HEAD"},
				{"ls-files"}, {"cat-file", "-p", "HEAD:.gitmodules"},
			} {
				touch()
				_, err = r.git(ctx, args...)
				check(strings.Join(args, " "), err)
			}
		})
	}
}

// Outside Restricted Mode, a submodule whose commit moved is still listed.
func TestStatusShowsMovedSubmodule(t *testing.T) {
	r, _, _ := submoduleWithFilter(t)
	sub := filepath.Join(r.Root, "sub")
	configure(t, sub)
	writeFile(t, sub, "g.md", "new\n")
	mustGit(t, sub, "add", "g.md")
	mustGit(t, sub, "commit", "-qm", "moved")
	st, err := r.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Files) != 1 || st.Files[0].Path != "sub" {
		t.Fatalf("files = %+v, want the moved submodule", st.Files)
	}
}
