package localhistory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/agentsession"
	"flint/internal/feature"
	"flint/internal/feature/featuretest"
	"flint/internal/settings"
)

func TestMain(m *testing.M) {
	settings.Register(Section)
	os.Exit(m.Run())
}

type fixture struct {
	t    *testing.T
	host *featuretest.Host
	r    *recorder
	api  *API
	root string
}

func newFixture(t *testing.T, repo bool) *fixture {
	t.Helper()
	for _, k := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM"} {
		t.Setenv(k, os.DevNull)
	}
	h := featuretest.New(t.Context())
	h.Dir = t.TempDir()
	h.SetSettings(settings.Default())
	f := &fixture{t: t, host: h, root: t.TempDir()}
	h.SetRoots(f.root)
	f.r = newRecorder(h)
	f.api = &API{r: f.r}
	if repo {
		f.git("init", "-q", "-b", "main")
		f.git("config", "user.name", "T")
		f.git("config", "user.email", "t@example.com")
	}
	return f
}

func (f *fixture) git(args ...string) {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.root
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (f *fixture) path(rel string) string { return filepath.Join(f.root, filepath.FromSlash(rel)) }

func (f *fixture) write(rel, text string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(f.path(rel)), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.path(rel), []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit(files ...string) {
	f.t.Helper()
	for _, rel := range files {
		f.write(rel, rel+" committed\n")
	}
	f.git("add", "-A")
	f.git("commit", "-qm", "x")
}

// outside is what the watcher reports, recorded at once.
func (f *fixture) outside(rels ...string) {
	f.t.Helper()
	paths := make([]string, len(rels))
	for i, rel := range rels {
		paths[i] = f.path(rel)
	}
	f.r.filesChanged(f.root, paths)
	f.r.batch(context.Background())
}

// want checks a file's versions, newest first, as "cause=text".
func (f *fixture) want(rel string, exp ...string) {
	f.t.Helper()
	list, err := f.r.store.Versions(f.path(rel))
	if err != nil {
		f.t.Fatal(err)
	}
	var got []string
	for _, v := range list {
		text := "-"
		if !v.Deleted {
			data, err := f.r.store.Text(v)
			if err != nil {
				f.t.Fatal(err)
			}
			text = strings.TrimSpace(string(data))
		}
		got = append(got, causeText(v)+"="+text)
	}
	if !slices.Equal(got, exp) {
		f.t.Errorf("%s:\n got %q\nwant %q", rel, got, exp)
	}
}

func TestOutsideChanges(t *testing.T) {
	f := newFixture(t, true)
	f.commit("a.txt", "dir/b.txt", "dir/c.txt", "same.txt", "gone.txt")
	f.write("a.txt", "one\n")
	f.write("new.txt", "new\n")
	f.outside("a.txt", "new.txt", "same.txt")
	f.want("a.txt", "Outside Flint=one", "Last commit=a.txt committed")
	f.want("new.txt", "Outside Flint=new")
	f.want("same.txt") // touched, as committed

	f.git("checkout", "--", "a.txt")
	f.outside("a.txt")
	f.want("a.txt", "Outside Flint, back to the last commit=a.txt committed", "Outside Flint=one", "Last commit=a.txt committed")

	// A file and a whole folder go; the watcher names only the folder.
	if err := os.Remove(f.path("gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.path("dir")); err != nil {
		t.Fatal(err)
	}
	f.outside("gone.txt", "dir")
	f.want("gone.txt", "Outside Flint=-", "Last commit=gone.txt committed")
	f.want("dir/c.txt", "Outside Flint=-", "Last commit=dir/c.txt committed")

	deleted, err := f.api.Deleted(f.root)
	if err != nil || len(deleted) != 3 {
		t.Fatalf("Deleted = %+v, %v", deleted, err)
	}
	i := slices.IndexFunc(deleted, func(d DeletedFile) bool { return d.Path == f.path("dir/b.txt") })
	if err := f.api.RestoreDeleted(deleted[i].Path, deleted[i].Version); err != nil {
		t.Fatal(err)
	}
	f.r.batch(context.Background())
	f.want("dir/b.txt", "You: restored=dir/b.txt committed", "Outside Flint=-", "Last commit=dir/b.txt committed")
	if err := f.api.RestoreDeleted(deleted[i].Path, deleted[i].Version); err == nil {
		t.Error("a file that is there was overwritten")
	}
	if left, _ := f.api.Deleted(f.path("dir")); len(left) != 1 {
		t.Errorf("deleted files left = %+v", left)
	}
	if len(f.host.Events()) == 0 {
		t.Error("the window heard nothing")
	}
}

func TestLeftOut(t *testing.T) {
	f := newFixture(t, true)
	f.write(".gitignore", "*.log\n")
	f.commit("x")
	link := f.path("link")
	if err := os.Symlink(f.path("x"), link); err != nil {
		t.Skip(err)
	}
	f.write("big.txt", strings.Repeat("a", 1<<20+1))
	out := []string{"debug.log", ".env", "id_rsa", "bin", "node_modules/m/index.js", ".git/config2", "big.txt", "link", "latin1"}
	for _, rel := range out[:6] {
		f.write(rel, "text\n")
	}
	f.write("bin", "a\x00b")
	f.write("latin1", "caf\xe9")
	f.outside(append(out, "../elsewhere")...)
	for _, rel := range out {
		f.want(rel)
	}

	// Flint's own folder, opened as a project.
	f.host.SetRoots(f.host.Dir)
	settingsFile := filepath.Join(f.host.Dir, "settings.json")
	if err := os.WriteFile(settingsFile, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.r.filesChanged(f.host.Dir, []string{settingsFile})
	f.r.batch(context.Background())
	if _, ok := f.r.store.Last(settingsFile); ok {
		t.Error("settings.json was recorded")
	}
}

// A repository git refuses may ignore anything: nothing of it is recorded.
func TestBrokenRepositoryIsLeftOut(t *testing.T) {
	f := newFixture(t, false)
	f.write(".git", "gitdir: /nowhere\n")
	f.write("a.txt", "a")
	f.outside("a.txt")
	f.want("a.txt")
}

func TestOwnWrites(t *testing.T) {
	f := newFixture(t, true)
	f.commit("a.txt", "b.txt")
	f.write("notes.txt", "never seen\n")
	write := func(what, rel, text string) {
		t.Helper()
		done := f.r.fileWrites([]feature.FileWrite{{Path: f.path(rel), What: what}})
		f.write(rel, text)
		done()
	}
	write("save", "a.txt", "mine\n")
	write("save", "notes.txt", "saved\n")
	// Before the recorder ran, something else changes the file again.
	f.write("a.txt", "theirs\n")
	f.outside("a.txt", "notes.txt")
	f.want("a.txt", "Outside Flint=theirs", "You: saved=mine", "Last commit=a.txt committed")
	f.want("notes.txt", "You: saved=saved", "Before the first change Flint saw=never seen")

	write("replace", "b.txt", "b.txt committed\n") // nothing changed
	f.r.batch(context.Background())
	f.want("b.txt")

	// A rename keeps the history, and is no deletion.
	rename := func(from, to string) {
		t.Helper()
		done := f.r.fileWrites([]feature.FileWrite{{Path: f.path(to), From: f.path(from), What: "rename"}})
		if err := os.Rename(f.path(from), f.path(to)); err != nil {
			t.Fatal(err)
		}
		done()
		f.outside(from, to)
	}
	rename("a.txt", "c.txt")
	f.want("c.txt", "You: renamed=theirs", "Outside Flint=theirs", "You: saved=mine", "Last commit=a.txt committed")
	rename("b.txt", "d.txt")
	f.want("b.txt")
	f.write("dir/x.txt", "x")
	f.outside("dir/x.txt")
	rename("dir", "dir2")
	f.want("dir2/x.txt", "You: renamed=x", "Outside Flint=x")

	done := f.r.fileWrites([]feature.FileWrite{{Path: f.path("dir2"), What: "delete"}})
	if err := os.RemoveAll(f.path("dir2")); err != nil {
		t.Fatal(err)
	}
	done()
	f.outside("dir2")
	f.want("dir2/x.txt", "You: deleted=-", "You: renamed=x", "Outside Flint=x")
	if d, err := f.api.Deleted(f.root); err != nil || len(d) != 1 || d[0].Path != f.path("dir2/x.txt") {
		t.Errorf("Deleted = %+v, %v", d, err)
	}
}

func TestScan(t *testing.T) {
	f := newFixture(t, true)
	f.commit("clean.txt", "dirty.txt")
	f.write("dirty.txt", "changed\n")
	f.write("new.txt", "new\n")
	open := func() {
		f.r.roots = nil
		f.r.rootsChanged()
		f.r.batch(context.Background())
	}
	open()
	f.want("clean.txt")
	f.want("dirty.txt", "When Flint opened the folder=changed")
	f.want("new.txt", "When Flint opened the folder=new")

	// Flint is closed; things change.
	f.write("dirty.txt", "changed again\n")
	if err := os.Remove(f.path("new.txt")); err != nil {
		t.Fatal(err)
	}
	open()
	f.want("dirty.txt", "While Flint was not watching=changed again", "When Flint opened the folder=changed")
	f.want("new.txt", "While Flint was not watching=-", "When Flint opened the folder=new")

	// The watcher lost changes.
	f.write("dirty.txt", "a third time\n")
	f.r.filesChanged(f.root, nil)
	f.r.batch(context.Background())
	f.want("dirty.txt", "While Flint was not watching=a third time", "While Flint was not watching=changed again", "When Flint opened the folder=changed")

	plain := newFixture(t, false)
	plain.write("notes.txt", "n\n")
	plain.r.rootsChanged()
	plain.r.batch(context.Background())
	plain.want("notes.txt", "When Flint opened the folder=n")
}

func TestSwitchedOff(t *testing.T) {
	f := newFixture(t, false)
	on := f.host.Settings()
	cfg := Section.Get(on)
	cfg.Enabled = false
	off := Section.With(on, cfg)
	f.host.SetSettings(off)
	f.write("a.txt", "a")
	f.outside("a.txt")
	if f.r.fileWrites([]feature.FileWrite{{Path: f.path("a.txt")}}) != nil {
		t.Error("a save was recorded")
	}
	f.want("a.txt")
	f.host.SetSettings(on)
	f.r.settingsChanged(off, on)
	f.r.batch(context.Background())
	f.want("a.txt", "When Flint opened the folder=a")
}

func TestAgentsAreNamedOnlyForTheirOwnEdits(t *testing.T) {
	now := time.Now()
	tool := func(id, status, path, text string) agentsession.Event {
		c := &agentsession.ToolCall{ID: id, Status: status}
		if path != "" {
			c.Kind = "edit"
			c.Diffs = []agentsession.Diff{{Path: path, NewText: text}}
		}
		return agentsession.Event{Kind: agentsession.KindToolCall, ToolCall: c}
	}
	turn := func(kind string) agentsession.Event { return agentsession.Event{Kind: kind} }
	for _, c := range []struct {
		name string
		do   func(f *fixture, say func(agentsession.Event))
		want string
	}{
		{"its edit", func(f *fixture, say func(agentsession.Event)) {
			say(turn("turn_start"))
			say(tool("1", "pending", f.path("a.txt"), "new"))
			say(tool("1", "completed", "", ""))
			say(turn("turn_end"))
		}, "Claude: Fix the parser=new text"},
		{"a relative path", func(_ *fixture, say func(agentsession.Event)) {
			say(turn("turn_start"))
			say(tool("1", "completed", "a.txt", "new text"))
		}, "Claude: Fix the parser=new text"},
		{"an edit with another text", func(f *fixture, say func(agentsession.Event)) {
			say(turn("turn_start"))
			say(tool("1", "completed", f.path("a.txt"), "something else"))
		}, "Outside Flint, while Claude was working=new text"},
		{"an edit that failed", func(f *fixture, say func(agentsession.Event)) {
			say(turn("turn_start"))
			say(tool("1", "failed", f.path("a.txt"), "new text"))
		}, "Outside Flint, while Claude was working=new text"},
		{"an edit of another file", func(f *fixture, say func(agentsession.Event)) {
			say(turn("turn_start"))
			say(tool("1", "completed", f.path("b.txt"), "new text"))
		}, "Outside Flint, while Claude was working=new text"},
		{"replayed history", func(f *fixture, say func(agentsession.Event)) {
			say(tool("1", "completed", f.path("a.txt"), "new text"))
		}, "Outside Flint=new text"},
		{"an old edit", func(f *fixture, say func(agentsession.Event)) {
			say(turn("turn_start"))
			say(tool("1", "completed", f.path("a.txt"), "new text"))
			say(turn("turn_end"))
			now = now.Add(20 * time.Second)
		}, "Outside Flint=new text"},
		{"a text that names an agent", func(*fixture, func(agentsession.Event)) {}, "Outside Flint=new text"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, false)
			f.r.now = func() time.Time { return now }
			c.do(f, func(e agentsession.Event) {
				f.r.chatEvent(feature.ChatEvent{Chat: "c1", Agent: "Claude", Cwd: f.root, Event: e,
					Tasks: []feature.ChatTask{{ID: "t1", Title: "Fix the parser"}}})
			})
			f.write("a.txt", "new text")
			f.outside("a.txt")
			f.want("a.txt", c.want)
		})
	}
	t.Run("two at work", func(t *testing.T) {
		f := newFixture(t, false)
		for _, id := range []string{"c1", "c2"} {
			f.r.chatEvent(feature.ChatEvent{Chat: id, Agent: id, Cwd: f.root, Event: turn("turn_start")})
		}
		f.write("a.txt", "x")
		f.outside("a.txt")
		f.want("a.txt", "Outside Flint=x")
	})
}

// The goroutine picks changes up by itself and stops with its context.
func TestRun(t *testing.T) {
	f := newFixture(t, false)
	f.r.settle = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.r.run(ctx); close(done) }()
	f.write("a.txt", "a")
	f.r.filesChanged(f.root, []string{f.path("a.txt")})
	for range 500 {
		if _, ok := f.r.store.Last(f.path("a.txt")); ok {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.want("a.txt", "Outside Flint=a")
	cancel()
	<-done
}
