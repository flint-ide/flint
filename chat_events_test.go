package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/features/localhistory"
	"flint/internal/settings"
)

// The features hear turns and tool calls with the chat's agent and folder,
// the start of a turn with its prompt, redacted; streamed text they don't hear.
func TestFeatureChatEvents(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	var got []feature.ChatEvent
	f.a.features = feature.New([]feature.Module{{ID: "probe", New: func(feature.Host) feature.Instance {
		return feature.Instance{ChatEvent: func(e feature.ChatEvent) { got = append(got, e) }}
	}}}, featureHost{f.a})
	f.a.notePrompt("s", "use ghp_abcdefghijklmnopqrstuvwxyz0123456789 "+strings.Repeat("x", maxEventPrompt))
	for _, kind := range []string{as.KindTurnStart, as.KindMessageChunk, as.KindToolCall, as.KindToolCallUpdate, as.KindTurnEnd, as.KindTurnStart} {
		f.a.featureChatEvent(as.Event{SessionID: "s", Kind: kind})
	}
	f.a.featureChatEvent(as.Event{SessionID: "unknown", Kind: as.KindTurnStart})
	var kinds []string
	for _, e := range got {
		kinds = append(kinds, e.Event.Kind)
		if e.Chat != "s" || e.Agent != "claude" || e.Cwd != "/work/repo" || len(e.Tasks) != 0 {
			t.Errorf("event = %+v", e)
		}
	}
	want := []string{as.KindTurnStart, as.KindToolCall, as.KindToolCallUpdate, as.KindTurnEnd, as.KindTurnStart}
	if strings.Join(kinds, " ") != strings.Join(want, " ") {
		t.Fatalf("heard %q, want %q", kinds, want)
	}
	first := got[0].Prompt
	if !strings.HasPrefix(first, "use [github token] ") || len(first) > maxEventPrompt+len("…") {
		t.Errorf("prompt of %d bytes: %.60q", len(first), first)
	}
	if got[4].Prompt != "" {
		t.Errorf("the next turn has the earlier prompt: %.60q", got[4].Prompt)
	}
}

// What the window saves, renames and deletes is in the local history, with
// the text from before the first save.
func TestLocalHistoryOfTheWindowsWrites(t *testing.T) {
	f := newTaskFixture(t)
	f.app.features = feature.New([]feature.Module{localhistory.Module}, featureHost{f.app})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f.app.features.Start(ctx)
	w := &WorkspaceAPI{app: f.app}
	history := func(name string, rows ...string) string {
		t.Helper()
		var out string
		for start := time.Now(); time.Since(start) < 20*time.Second; time.Sleep(50 * time.Millisecond) {
			for _, c := range f.app.features.CLI() {
				if c.Path != "file history" {
					continue
				}
				res, err := c.Run(ctx, cli.NewCall(f.repo, []string{name}, nil))
				if err != nil {
					t.Fatal(err)
				}
				out = res.Text
			}
			at := 0
			for _, row := range rows { // in this order, newest first
				i := strings.Index(out[at:], row)
				if i < 0 {
					at = -1
					break
				}
				at += i + len(row)
			}
			if at >= 0 {
				return out
			}
		}
		t.Fatalf("history of %s = %q, want the rows %q", name, out, rows)
		return ""
	}
	path := filepath.Join(f.repo, "notes.txt")
	if err := os.WriteFile(path, []byte("from before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteFile(path, "saved\n"); err != nil {
		t.Fatal(err)
	}
	history("notes.txt", "You: saved", "Before the first change")
	moved, err := w.RenamePath(path, "renamed.txt")
	if err != nil {
		t.Fatal(err)
	}
	history(filepath.Base(moved), "You: renamed", "You: saved")
}

// A commit from the Commit panel is told to the features as the user's.
func TestFeaturesHearFlintsOwnCommits(t *testing.T) {
	f := newTaskFixture(t)
	var got []string
	f.app.features = feature.New([]feature.Module{{ID: "probe", New: func(feature.Host) feature.Instance {
		return feature.Instance{Committed: func(dir, hash string) { got = append(got, dir, hash) }}
	}}}, featureHost{f.app})
	if err := os.WriteFile(filepath.Join(f.repo, "mine.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := &GitAPI{app: f.app}
	if _, err := g.Commit(f.repo, "mine", []string{"mine.txt"}, false); err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(gitT(t, f.repo, "rev-parse", "HEAD"))
	if len(got) != 2 || got[1] != head {
		t.Fatalf("heard %q, want the commit %s", got, head)
	}
	if _, err := g.Commit(f.repo, "nothing", nil, false); err == nil || len(got) != 2 {
		t.Errorf("a failed commit: %v, heard %q", err, got)
	}
}
