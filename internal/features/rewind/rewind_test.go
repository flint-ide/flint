package rewind

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

const chatID = "chat-0001"

// fixture is a chat in a folder, driven by the events the app would send.
type fixture struct {
	t    *testing.T
	host *featuretest.Host
	tr   *tracker
	api  *API
	root string
	n    int
}

func newFixture(t *testing.T, repo bool) *fixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	h := featuretest.New(t.Context())
	h.Dir = t.TempDir()
	h.SetSettings(settings.Default())
	h.SetChatInfo(chatID, feature.ChatInfo{})
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, host: h, root: root, tr: newTracker(h)}
	f.api = &API{t: f.tr}
	t.Cleanup(f.tr.work.Wait)
	if repo {
		f.git("init", "-q", "-b", "main")
		f.git("config", "user.name", "T")
		f.git("config", "user.email", "t@example.com")
	}
	return f
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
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

// old writes a file as if a while before the turn.
func (f *fixture) old(rel, text string) {
	f.t.Helper()
	f.write(rel, text)
	at := time.Now().Add(-time.Hour)
	if err := os.Chtimes(f.path(rel), at, at); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) commit() {
	f.t.Helper()
	f.git("add", "-A")
	f.git("commit", "-qm", "x")
}

func (f *fixture) remove(rel string) {
	f.t.Helper()
	if err := os.Remove(f.path(rel)); err != nil {
		f.t.Fatal(err)
	}
}

// read is a file's text, "-" when it is not there.
func (f *fixture) read(rel string) string {
	data, err := os.ReadFile(f.path(rel))
	if err != nil {
		return "-"
	}
	return string(data)
}

func (f *fixture) event(chat string, e agentsession.Event) {
	f.tr.chatEvent(feature.ChatEvent{Chat: chat, Agent: "claude", Cwd: f.root, Prompt: "message " + fmt.Sprint(f.n), Event: e})
}

// start begins a turn of a chat and returns its id.
func (f *fixture) start(chat string) string {
	f.t.Helper()
	f.n++
	f.event(chat, agentsession.Event{Kind: agentsession.KindTurnStart})
	id := fmt.Sprintf("%016d", f.n)
	f.tr.turnStarting(f.t.Context(), feature.ChatTurn{Turn: agentsession.Turn{
		ID: id, Session: chat, Agent: "claude", Engine: "claude", Cwd: f.root, First: f.n == 1,
	}})
	return id
}

func (f *fixture) end(chat string) {
	f.t.Helper()
	f.event(chat, agentsession.Event{Kind: agentsession.KindTurnEnd, Position: "pos-" + fmt.Sprint(f.n)})
	f.tr.work.Wait()
}

// call runs do as a tool call of the agent.
func (f *fixture) call(kind string, paths []string, do func()) {
	f.t.Helper()
	id := fmt.Sprint("call-", time.Now().UnixNano())
	f.event(chatID, agentsession.Event{Kind: agentsession.KindToolCall, ToolCall: &agentsession.ToolCall{ID: id, Kind: kind, Paths: paths}})
	do()
	f.event(chatID, agentsession.Event{Kind: agentsession.KindToolCallUpdate, ToolCall: &agentsession.ToolCall{ID: id, Status: agentsession.StatusCompleted}})
}

// edit is the agent's edit tool on one file.
func (f *fixture) edit(rel, text string) {
	f.t.Helper()
	f.call(agentsession.ToolEdit, []string{rel}, func() { f.write(rel, text) })
}

func (f *fixture) command(do func()) { f.t.Helper(); f.call(agentsession.ToolExecute, nil, do) }

// turn is a whole turn.
func (f *fixture) turn(do func()) string {
	f.t.Helper()
	id := f.start(chatID)
	do()
	f.end(chatID)
	return id
}

func (f *fixture) preview(turn string) Preview {
	f.t.Helper()
	p, err := f.api.Preview(f.t.Context(), chatID, turn)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

// want checks a preview as "change name why" and "kept name reason" rows.
func (f *fixture) want(p Preview, rows ...string) {
	f.t.Helper()
	var got []string
	for _, x := range p.Files {
		got = append(got, strings.TrimSpace(x.Change+" "+x.Name+" "+x.Why))
	}
	for _, x := range p.Kept {
		got = append(got, "kept "+x.Name+" "+x.Reason)
	}
	if !slices.Equal(got, rows) {
		f.t.Errorf("preview:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(rows, "\n"))
	}
}

// back restores every file of the preview, also the ones left alone when all.
func (f *fixture) back(turn string, all bool) Result {
	f.t.Helper()
	res, err := f.api.Restore(f.t.Context(), chatID, turn, picked(f.preview(turn), all))
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fixture) texts(want map[string]string) {
	f.t.Helper()
	for rel, text := range want {
		if got := f.read(rel); got != text {
			f.t.Errorf("%s = %q, want %q", rel, got, text)
		}
	}
}

// Every kind of change of a turn comes back, in a repository and in a plain
// folder, and Undo takes that back.
func TestBackAndUndo(t *testing.T) {
	for _, repo := range []bool{true, false} {
		t.Run(fmt.Sprint("repo=", repo), func(t *testing.T) {
			f := newFixture(t, repo)
			f.old("clean.txt", "clean\n")
			f.old("dir/deleted.txt", "deleted\n")
			f.old("moved.txt", "moved\n")
			f.old("data.bin", "\x00\x01\x02")
			f.old("run.sh", "#!/bin/sh\n")
			if repo {
				f.commit()
			}
			f.old("dirty.txt", "mine\n")
			f.old("untracked.txt", "mine too\n")
			before := map[string]string{
				"clean.txt": "clean\n", "dir/deleted.txt": "deleted\n", "moved.txt": "moved\n", "data.bin": "\x00\x01\x02",
				"run.sh": "#!/bin/sh\n", "dirty.txt": "mine\n", "untracked.txt": "mine too\n", "new/file.txt": "-", "renamed.txt": "-",
			}

			id := f.turn(func() {
				f.edit("clean.txt", "agent\n")
				f.edit("dirty.txt", "agent\n")
				f.edit("new/file.txt", "agent\n")
				f.command(func() {
					f.write("untracked.txt", "agent\n")
					f.write("data.bin", "\x00\x03")
					f.remove("dir/deleted.txt")
					if err := os.Remove(f.path("dir")); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(f.path("moved.txt"), f.path("renamed.txt")); err != nil {
						t.Fatal(err)
					}
					// What a formatter would do to it: rename keeps the old time.
					f.write("renamed.txt", "moved\n")
				})
			})
			after := map[string]string{}
			for rel := range before {
				after[rel] = f.read(rel)
			}
			p := f.preview(id)
			f.want(p, "modify clean.txt", "modify data.bin", "create dir/deleted.txt", "modify dirty.txt", "create moved.txt",
				"delete new/file.txt", "delete renamed.txt", "modify untracked.txt")
			if p.Text != "message 1" || p.Agent != "claude" || p.Commits != 0 || p.Moved || p.Partial {
				t.Errorf("preview = %+v", p)
			}

			res := f.back(id, false)
			if len(res.Restored) != 8 || len(res.Left) != 0 {
				t.Fatalf("result = %+v", res)
			}
			f.texts(before)
			f.want(f.preview(id))
			if w := f.host.Written(); len(w) != 8 {
				t.Errorf("the other features heard of %d files", len(w))
			}

			undone, err := f.api.Undo(t.Context(), chatID, res.Step)
			if err != nil || len(undone.Restored) != 8 {
				t.Fatalf("undo = %+v, %v", undone, err)
			}
			f.texts(after)
		})
	}
}

func TestExecutableBit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no such bit")
	}
	f := newFixture(t, true)
	f.old("run.sh", "#!/bin/sh\n")
	f.old("tool.sh", "#!/bin/sh\n")
	if err := os.Chmod(f.path("tool.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.commit()
	id := f.turn(func() {
		f.command(func() {
			if err := os.Chmod(f.path("run.sh"), 0o755); err != nil {
				t.Fatal(err)
			}
			f.remove("tool.sh")
		})
	})
	f.want(f.preview(id), "mode run.sh", "create tool.sh")
	f.back(id, false)
	for rel, exec := range map[string]bool{"run.sh": false, "tool.sh": true} {
		info, err := os.Stat(f.path(rel))
		if err != nil || executable(info) != exec {
			t.Errorf("%s: %v, %v", rel, info.Mode(), err)
		}
	}
	if st := f.git("status", "--porcelain"); st != "" {
		t.Errorf("status = %q", st)
	}
}

// Going back several turns takes them back together; a change someone made
// in between or after is left alone unless picked.
func TestSomeoneElsesChangesAreLeftAlone(t *testing.T) {
	f := newFixture(t, true)
	for _, n := range []string{"a", "between", "later", "flint", "outside", "both"} {
		f.old(n+".txt", "0\n")
	}
	f.commit()
	first := f.turn(func() {
		f.edit("a.txt", "1\n")
		f.edit("between.txt", "1\n")
		f.edit("later.txt", "1\n")
		// Flint saves a file for the user while the agent works.
		f.tr.fileWrites([]feature.FileWrite{{Path: f.path("flint.txt"), What: "save"}})
		f.command(func() { f.write("flint.txt", "you\n") })
		f.edit("both.txt", "1\n")
	})
	f.write("between.txt", "you\n")
	second := f.turn(func() {
		f.edit("a.txt", "2\n")
		f.edit("between.txt", "2\n")
		// No call explains this one.
		f.write("outside.txt", "editor\n")
	})
	f.write("later.txt", "you\n")

	f.want(f.preview(second), "modify a.txt", "modify between.txt", "modify outside.txt unknown")
	f.want(f.preview(first), "modify a.txt", "modify between.txt edited", "modify both.txt", "modify flint.txt you",
		"modify later.txt edited", "modify outside.txt unknown")
	f.back(first, false)
	f.texts(map[string]string{"a.txt": "0\n", "both.txt": "0\n", "between.txt": "2\n", "later.txt": "you\n", "flint.txt": "you\n", "outside.txt": "editor\n"})
	f.back(first, true)
	f.texts(map[string]string{"between.txt": "0\n", "later.txt": "0\n", "flint.txt": "0\n", "outside.txt": "0\n"})
}

// While a question of the agent waits, its command has written nothing.
func TestAChangeWhileAQuestionWaits(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.commit()
	now := time.Now()
	f.tr.now = func() time.Time { return now }
	id := f.start(chatID)
	f.event(chatID, agentsession.Event{Kind: agentsession.KindToolCall, ToolCall: &agentsession.ToolCall{ID: "c", Kind: agentsession.ToolExecute}})
	f.event(chatID, agentsession.Event{Kind: agentsession.KindPermission, Permission: &agentsession.PermissionRequest{ID: "q", ToolCall: agentsession.ToolCall{ID: "c"}}})
	f.write("a.txt", "you\n")
	now = now.Add(time.Minute)
	f.event(chatID, agentsession.Event{Kind: agentsession.KindPermissionSettled, RequestID: "q"})
	now = now.Add(time.Minute)
	f.end(chatID)
	f.want(f.preview(id), "modify a.txt unknown")
}

func TestTwoChatsInOneFolder(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.old("b.txt", "0\n")
	f.old("c.txt", "0\n")
	f.commit()
	id := f.start(chatID)
	f.start("chat-0002")
	f.edit("a.txt", "1\n")
	f.command(func() { f.write("b.txt", "?\n") })
	f.event("chat-0002", agentsession.Event{Kind: agentsession.KindToolCall, ToolCall: &agentsession.ToolCall{ID: "x", Kind: agentsession.ToolEdit, Paths: []string{f.path("c.txt")}}})
	f.write("c.txt", "2\n")
	f.end(chatID)
	f.want(f.preview(id), "modify a.txt", "modify b.txt other", "modify c.txt other")
	f.end("chat-0002")
}

// Files Flint must not copy are named, not kept, and never deleted.
func TestFilesWithoutACopy(t *testing.T) {
	f := newFixture(t, true)
	f.old(".gitignore", "*.log\nlocal/\n")
	f.old(".env.sample", "KEY=1\n") // tracked, but by name a secret
	f.old("big.txt", strings.Repeat("x", 6<<20))
	f.commit()
	f.old(".env", "TOKEN=first\n")
	f.old("local/notes.txt", "mine\n")
	f.old("debug.log", "mine\n")
	id := f.turn(func() {
		f.edit(".env", "TOKEN=second\n")
		f.edit(".env.sample", "KEY=2\n")
		f.edit("big.txt", "small")
		f.edit("debug.log", "agent\n") // ignored: not looked at
		f.edit(".gitignore", "*.log\n")
	})
	f.want(f.preview(id), "modify .gitignore", "kept .env secret", "kept .env.sample secret", "kept big.txt large", "kept local/notes.txt ignored")
	f.back(id, true)
	f.texts(map[string]string{".env": "TOKEN=second\n", "local/notes.txt": "mine\n", ".gitignore": "*.log\nlocal/\n", "debug.log": "agent\n"})
	// The secret is nowhere in Flint's folder.
	err := filepath.WalkDir(f.host.Dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(filepath.Dir(filepath.Dir(p))) != "blobs" {
			return err
		}
		text, err := f.tr.store.blobs.Get(d.Name())
		if strings.Contains(string(text), "TOKEN") || strings.Contains(string(text), "KEY") {
			t.Errorf("%s holds %q", p, text)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// What the agent committed stays committed: the files come back as changes.
func TestTheAgentCommitted(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.old("dirty.txt", "0\n")
	f.commit()
	f.old("dirty.txt", "mine\n")
	id := f.turn(func() {
		f.edit("a.txt", "1\n")
		f.edit("dirty.txt", "1\n")
		f.edit("new.txt", "1\n")
		f.command(f.commit)
	})
	head := f.git("rev-parse", "HEAD")
	p := f.preview(id)
	f.want(p, "modify a.txt", "modify dirty.txt", "delete new.txt")
	if p.Commits != 1 || p.Moved {
		t.Errorf("commits %d, moved %v", p.Commits, p.Moved)
	}
	f.back(id, false)
	f.texts(map[string]string{"a.txt": "0\n", "dirty.txt": "mine\n", "new.txt": "-"})
	if now := f.git("rev-parse", "HEAD"); now != head {
		t.Errorf("HEAD moved from %s to %s", head, now)
	}
	f.git("checkout", "-q", "-f", "-b", "other")
	if p := f.preview(id); !p.Moved || p.Commits != 1 {
		t.Errorf("on another branch: %+v", p)
	}
}

// A link never leads a snapshot or a restore out of the folder.
func TestLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need a privilege")
	}
	f := newFixture(t, true)
	outside := t.TempDir()
	secret := filepath.Join(outside, "x.txt")
	if err := os.WriteFile(secret, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.old("dir/x.txt", "0\n")
	f.old("file.txt", "0\n")
	f.commit()
	id := f.turn(func() {
		f.edit("dir/x.txt", "1\n")
		f.edit("file.txt", "1\n")
	})
	p := f.preview(id)
	f.want(p, "modify dir/x.txt", "modify file.txt")
	// Swapped after the preview.
	f.remove("dir/x.txt")
	f.remove("dir")
	f.remove("file.txt")
	if err := os.Symlink(outside, f.path("dir")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, f.path("file.txt")); err != nil {
		t.Fatal(err)
	}
	res, err := f.api.Restore(t.Context(), chatID, id, picked(p, true))
	if err != nil || len(res.Restored) != 0 || len(res.Left) != 2 {
		t.Fatalf("result = %+v, %v", res, err)
	}
	if data, _ := os.ReadFile(secret); string(data) != "outside\n" {
		t.Errorf("the file outside is %q", data)
	}
	f.want(f.preview(id), "kept dir/x.txt link", "kept file.txt link")
	for _, pick := range []Pick{{Path: secret, Now: "gone"}, {Path: f.path("../x"), Now: "gone"}} {
		if _, err := f.api.Restore(t.Context(), chatID, id, []Pick{pick}); err == nil {
			t.Errorf("took %+v", pick)
		}
	}
}

// A file that changed between the preview and the click stays.
func TestChangedAfterThePreview(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.commit()
	id := f.turn(func() { f.edit("a.txt", "1\n") })
	p := f.preview(id)
	f.write("a.txt", "you\n")
	res, err := f.api.Restore(t.Context(), chatID, id, picked(p, true))
	if err != nil || len(res.Restored) != 0 || len(res.Left) != 1 || res.Step != "" {
		t.Fatalf("result = %+v, %v", res, err)
	}
	f.texts(map[string]string{"a.txt": "you\n"})
}

func TestUndoLeavesLaterChanges(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.old("b.txt", "0\n")
	f.commit()
	id := f.turn(func() { f.edit("a.txt", "1\n"); f.edit("b.txt", "1\n") })
	res := f.back(id, false)
	f.write("b.txt", "you\n")
	undone, err := f.api.Undo(t.Context(), chatID, res.Step)
	if err != nil || len(undone.Restored) != 1 || len(undone.Left) != 1 {
		t.Fatalf("undo = %+v, %v", undone, err)
	}
	f.texts(map[string]string{"a.txt": "1\n", "b.txt": "you\n"})
	if _, err := f.api.Undo(t.Context(), chatID, id); err == nil {
		t.Error("undid a turn")
	}
}

func TestNotWhileTheAgentWorks(t *testing.T) {
	f := newFixture(t, true)
	id := f.turn(func() { f.edit("a.txt", "1\n") })
	f.host.SetChatInfo(chatID, feature.ChatInfo{Busy: true})
	if _, err := f.api.Preview(t.Context(), chatID, id); err == nil {
		t.Error("a preview while the agent works")
	}
	if _, err := f.api.Restore(t.Context(), chatID, id, nil); err == nil {
		t.Error("a restore while the agent works")
	}
	if _, err := f.api.Fork(t.Context(), chatID, id); err == nil {
		t.Error("a fork while the agent works")
	}
}

// Flint was closed in the middle of a turn: the changes are listed, none is
// taken for the agent's.
func TestClosedDuringATurn(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.commit()
	id := f.start(chatID)
	f.edit("a.txt", "1\n")
	f.tr = newTracker(f.host)
	f.api = &API{t: f.tr}
	f.want(f.preview(id), "modify a.txt restart")
}

func TestConversation(t *testing.T) {
	f := newFixture(t, true)
	first := f.turn(func() { f.edit("a.txt", "1\n") })
	second := f.turn(func() { f.edit("a.txt", "2\n") })
	if got := f.preview(first).Conversation; got != ConversationNew {
		t.Errorf("the first message: %q", got)
	}
	if got := f.preview(second).Conversation; got != ConversationExact {
		t.Errorf("the second message: %q", got)
	}
	if _, err := f.api.Fork(t.Context(), chatID, first); err == nil {
		t.Error("a copy from before the first message")
	}
	info, err := f.api.Fork(t.Context(), chatID, second)
	if err != nil {
		t.Fatal(err)
	}
	want := feature.ChatFork{Chat: chatID, Agent: "claude", Engine: "claude", Cwd: f.root, Session: chatID, Position: "pos-1"}
	if forks := f.host.Forks(); len(forks) != 1 || forks[0] != want {
		t.Errorf("forks = %+v", forks)
	}
	// The copy knows the files, and where it starts: its next turn goes back
	// to where it was cut.
	rec, err := f.tr.store.load(info.ID)
	if err != nil || rec == nil || len(rec.Steps) != 2 || rec.At != (Point{Session: chatID, Position: "pos-1"}) {
		t.Errorf("the copy's record = %+v, %v", rec, err)
	}

	// An agent that can't go back never says where the conversation is.
	f.start(chatID)
	f.event(chatID, agentsession.Event{Kind: agentsession.KindTurnEnd})
	f.tr.work.Wait()
	if got := f.preview(f.turn(func() {})).Conversation; got != ConversationText {
		t.Errorf("an agent that can't: %q", got)
	}
	// With the feature off for a turn, Flint no longer knows where the
	// conversation is.
	off := defaults()
	off.Enabled = false
	f.host.SetSettings(Section.With(settings.Default(), off))
	f.turn(func() { f.edit("a.txt", "3\n") })
	f.host.SetSettings(settings.Default())
	fourth := f.turn(func() { f.edit("a.txt", "4\n") })
	if got := f.preview(fourth).Conversation; got != ConversationText {
		t.Errorf("after a turn Flint did not note: %q", got)
	}
}

// A chat whose agent gave it another id when it was reopened keeps its
// messages.
func TestReopenedUnderAnotherID(t *testing.T) {
	f := newFixture(t, true)
	id := f.turn(func() { f.edit("a.txt", "1\n") })
	f.host.SetChatInfo("chat-new", feature.ChatInfo{Continues: chatID})
	p, err := f.api.Preview(t.Context(), "chat-new", id)
	if err != nil || len(p.Files) != 1 {
		t.Errorf("preview = %+v, %v", p, err)
	}
}

func TestSlowFolder(t *testing.T) {
	f := newFixture(t, true)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for range maxSlow {
		if _, err := f.tr.snapshot(ctx, f.root, nil); err == nil {
			t.Fatal("a snapshot without time")
		}
	}
	id := f.turn(func() { f.edit("a.txt", "1\n") })
	if p := f.preview(id); p.Note == "" || len(p.Files) != 0 {
		t.Errorf("preview = %+v", p)
	}
	f.tr.now = func() time.Time { return time.Now().Add(2 * slowPause) }
	if _, err := f.tr.snapshot(t.Context(), f.root, nil); err != nil {
		t.Errorf("after the pause: %v", err)
	}
}

func TestPrune(t *testing.T) {
	f := newFixture(t, true)
	big := func(c string) string {
		b := make([]byte, 0, 1<<20)
		for i := range 1 << 14 { // hard to compress
			b = fmt.Appendf(b, "%s%d-%x\n", c, i, i*i*7919)
		}
		return string(b)
	}
	f.old("a.txt", big("0"))
	f.commit()
	first := f.turn(func() { f.edit("a.txt", big("1")) })
	second := f.turn(func() { f.edit("a.txt", big("2")) })
	sizes, err := f.tr.store.blobs.Sizes()
	if err != nil || len(sizes) != 2 {
		t.Fatalf("texts = %v, %v", sizes, err)
	}
	later := time.Now().Add(2 * sweepAge)
	prune := func(l limits, now time.Time) {
		t.Helper()
		if err := f.tr.store.prune(t.Context(), l, now, f.tr.tryLock); err != nil {
			t.Fatal(err)
		}
	}
	room := limits{age: 24 * time.Hour, bytes: 1 << 30}
	prune(room, later)
	f.want(f.preview(first), "modify a.txt")

	var one int64
	for _, n := range sizes {
		one = max(one, n)
	}
	prune(limits{age: 24 * time.Hour, bytes: one + one/2}, later)
	if _, err := f.api.Preview(t.Context(), chatID, first); err == nil {
		t.Error("the oldest turn is still there")
	}
	f.want(f.preview(second), "modify a.txt")
	if left, _ := f.tr.store.blobs.Sizes(); len(left) != 1 {
		t.Errorf("texts left = %v", left)
	}
	prune(room, later.Add(48*time.Hour))
	if u, err := f.api.Usage(); err != nil || u.Chats != 0 || u.Bytes != 0 {
		t.Errorf("usage = %+v, %v", u, err)
	}
}

func TestSettings(t *testing.T) {
	if got := normalize(Settings{Enabled: true, Days: 0, MaxTotalMB: 1 << 20, MaxFileKB: 10}); got != (Settings{Enabled: true, Days: 14, MaxTotalMB: 500, MaxFileKB: 10}) {
		t.Errorf("normalize = %+v", got)
	}
	if err := check(Settings{Days: 400, MaxTotalMB: 500, MaxFileKB: 0}); err == nil || !strings.Contains(err.Error(), "days") || !strings.Contains(err.Error(), "maxFileKB") {
		t.Errorf("check = %v", err)
	}
	if err := check(defaults()); err != nil {
		t.Error(err)
	}
}
