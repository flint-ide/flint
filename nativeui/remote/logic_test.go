package remote

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	iremote "flint/internal/remote"
	"flint/internal/remoteproto"
	"flint/nativeui/agents"
)

func TestMachinesSummaryAndLines(t *testing.T) {
	if MachinesSummary([]iremote.MachineStatus{{ID: "a", State: iremote.StateConnected}}) != nil {
		t.Error("a connected machine needs no attention")
	}
	s := MachinesSummary([]iremote.MachineStatus{{ID: "a", Name: "Alpha", State: iremote.StateReconnecting, RetryInSeconds: 5, Error: "eof"}})
	if s.Label != "Alpha: reconnecting…" || s.Tone != ToneBusy || s.Details[0] != "Alpha: reconnecting… (next try in 5 s) — eof" {
		t.Errorf("%+v", s)
	}
	s = MachinesSummary([]iremote.MachineStatus{{ID: "a", State: iremote.StateFailed, Error: "denied", Stderr: "x\nPermission denied\n"}, {ID: "b", State: iremote.StateConnecting}})
	if s.Label != "a: connection failed" || s.Tone != ToneError || s.Details[0] != "a: denied — Permission denied" || s.Details[1] != "b: connecting…" {
		t.Errorf("%+v", s)
	}
	s = MachinesSummary([]iremote.MachineStatus{{ID: "a", State: iremote.StateConnecting}, {ID: "b", State: iremote.StateConnecting}})
	if s.Label != "2 machines connecting…" {
		t.Errorf("%+v", s)
	}
	list := WithStatus(nil, iremote.MachineStatus{ID: "a", State: iremote.StateIdle})
	list = WithStatus(list, iremote.MachineStatus{ID: "a", State: iremote.StateConnected})
	if len(list) != 1 || list[0].State != iremote.StateConnected {
		t.Errorf("%+v", list)
	}
	if MachineBadge("a very long machine name") != "a very long…" || RemoteTabTitle("Box", "~") != "Box ▸ ~" {
		t.Error("badge or title")
	}
}

func TestWorkspaceWords(t *testing.T) {
	if WorkspaceBanner(&iremote.WorkspaceStatus{State: iremote.StateConnected}) != nil {
		t.Error("banner while connected")
	}
	if b := WorkspaceBanner(nil); b.Text != "Not connected" || b.Retry {
		t.Errorf("%+v", b)
	}
	if b := WorkspaceBanner(&iremote.WorkspaceStatus{State: iremote.StateFailed}); b.Text != "connection failed: unknown error" || !b.Retry || b.Tone != ToneError {
		t.Errorf("%+v", b)
	}
	if b := WorkspaceBanner(&iremote.WorkspaceStatus{State: iremote.StateReconnecting, RetryInSeconds: 3, Error: "eof"}); b.Text != "reconnecting in 3 s… (eof)" {
		t.Errorf("%+v", b)
	}
	if l := WorkspaceLine(&iremote.WorkspaceStatus{ID: "b", State: iremote.StateFailed, Error: "x"}); l != "b: connection failed: x" {
		t.Error(l)
	}
	if WorkspaceTitle("", "") != "Open Remote Workspace" || WorkspaceTitle("Box", "") != "Box ▸ folders" || WorkspaceTitle("Box", "/srv/api/") != "Box ▸ api" {
		t.Error("titles")
	}
	if ErrorTitle("ssh") != "Cannot reach the machine" || !ShowsInstallSteps("no-daemon") || ShowsInstallSteps("ssh") {
		t.Error("kinds")
	}
	rows := FolderRows([]Folder{{Path: "/srv/api", Trusted: true}, {Path: "/x", Name: "X"}}, "Box")
	if rows[0].Name != "api" || rows[0].Detail != "trusted" || rows[1].Detail != "Restricted Mode on Box" {
		t.Errorf("%+v", rows)
	}
}

func TestReadsFor(t *testing.T) {
	r := ReadsFor(remoteproto.Changed{ChatSeqs: map[string]uint64{"c1": 5}}, "c1", 4)
	if !r.Chats || !r.Transcript || r.Runs {
		t.Errorf("%+v", r)
	}
	if r := ReadsFor(remoteproto.Changed{ChatSeqs: map[string]uint64{"c1": 4}}, "c1", 4); r.Transcript {
		t.Error("nothing new")
	}
	if r := ReadsFor(remoteproto.Changed{ChatSeqs: map[string]uint64{"c2": 9}}, "c1", 4); r.Transcript {
		t.Error("another chat")
	}
	if r := ReadsFor(remoteproto.Changed{Chats: true}, "c1", 0); !r.Transcript {
		t.Error("chats without numbers read the open one")
	}
	if !(Reads{Runs: true}).Merge(Reads{Tasks: true}).Tasks || (Reads{}).Any() {
		t.Error("merge")
	}
	if a := RunActionsOf([]string{"approve", "stop"}); !a.Approve || !a.Stop || a.Retry {
		t.Errorf("%+v", a)
	}
	if RunStateLabel("waiting") != "Waiting for you" || RunStateLabel("odd") != "odd" {
		t.Error("labels")
	}
	if !TaskStoppable("working") || TaskStoppable("idle") || ChatAcceptsMessages(true, "working") || !ChatAcceptsMessages(true, "idle") {
		t.Error("states")
	}
}

func TestTranscriptMerge(t *testing.T) {
	tr := NewTranscript()
	ev := func(seq uint64, kind, text string) as.Event { return as.Event{Seq: seq, Kind: kind, Text: text} }
	if !tr.Merge(remoteproto.ChatEvents{Events: []as.Event{ev(2, as.KindMessageChunk, "hi"), ev(1, as.KindUserMessage, "go")}}) {
		t.Fatal("no change")
	}
	if tr.Last != 2 || len(tr.Chat.Items) != 2 || tr.Chat.Items[0].Type != agents.ItemUser || tr.Chat.Items[1].Text() != "hi" {
		t.Fatalf("%+v", tr)
	}
	// An overlapping read shows nothing twice.
	if tr.Merge(remoteproto.ChatEvents{Events: []as.Event{ev(2, as.KindMessageChunk, "hi")}}) {
		t.Error("overlap applied")
	}
	// A reset replaces.
	tr.Merge(remoteproto.ChatEvents{Reset: true, Earlier: true, Events: []as.Event{ev(9, as.KindMessageChunk, "new")}})
	if tr.Last != 9 || len(tr.Chat.Items) != 1 || !tr.Earlier {
		t.Errorf("%+v", tr)
	}
	if n, ok := NextAfter(3, remoteproto.ChatEvents{Events: []as.Event{ev(2, "", ""), ev(5, "", "")}}); n != 5 || !ok {
		t.Error(n, ok)
	}
	if _, ok := NextAfter(5, remoteproto.ChatEvents{Events: []as.Event{ev(5, "", "")}}); ok {
		t.Error("no progress")
	}
	// The cap keeps the tail.
	big := NewTranscript()
	for i := range MaxTranscriptItems + 5 {
		big.Chat.AddError(strings.Repeat("x", i%3))
	}
	big.capTranscript()
	if len(big.Chat.Items) != MaxTranscriptItems || !big.Cut {
		t.Errorf("%d items", len(big.Chat.Items))
	}
}

func TestFilesLogic(t *testing.T) {
	if FormatSize(12) != "12 B" || FormatSize(1536) != "1.5 KiB" || FormatSize(3<<20) != "3.0 MiB" {
		t.Error("sizes")
	}
	for _, c := range []struct {
		r     Reported
		dirty bool
		want  Conflict
	}{
		{Reported{Missing: true}, false, ConflictGone}, {Reported{Unavailable: true}, true, ConflictUnavailable},
		{Reported{Version: "v1"}, true, ConflictSame}, {Reported{Version: "v2"}, true, ConflictAsk}, {Reported{Version: "v2"}, false, ConflictReload},
	} {
		if got := ConflictDecision("v1", c.r, c.dirty); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	if ReportedFromStat(Stat{Kind: "dir"}) != (Reported{Unavailable: true}) || ReportedFromStat(Stat{Kind: "file", Version: "v"}).Version != "v" {
		t.Error("stat")
	}
	o := SaveOutcomeOf("write: remote-changed: v9")
	if o.Kind != SaveConflict || o.Text != "v9" || SaveFailure(o, "Box") != "Changed on Box since you opened it" {
		t.Errorf("%+v", o)
	}
	if SaveFailure(SaveOutcomeOf("remote-refused: no"), "Box") != "Box refused the save: no" || SaveFailure(SaveOutcomeOf("boom"), "Box") != "Save failed: boom" {
		t.Error("failures")
	}
	if !IsNotConnected("remote-not-connected: x") || CleanError(errors.New("remote-busy: wait")) != "wait" || ErrorText(errors.New("x remote-too-old: old")) != "old" {
		t.Error("errors")
	}
	tr := NewTree()
	tr.SetListing("", []Entry{{Name: "b.go", Kind: "file", Size: 3}, {Name: "src", Kind: "dir"}, {Name: "link", Kind: "outside"}}, 2)
	tr.Expanded["src"] = true
	tr.SetListing("src", []Entry{{Name: "x.go", Kind: "file"}}, 2)
	rows := tr.VisibleRows()
	var names []string
	for _, r := range rows {
		names = append(names, r.Path)
	}
	if !reflect.DeepEqual(names, []string{"src", "src/x.go", "b.go", "link"}) || !rows[3].Disabled || rows[3].Reason != "outside the folder" {
		t.Errorf("%v %+v", names, rows)
	}
	tr.SetListing("a", nil, 2) // drops "src", never the root
	if _, ok := tr.Dirs["src"]; ok || tr.Expanded["src"] || tr.Dirs[""] == nil {
		t.Errorf("%+v", tr)
	}
	s := &SearchState{ID: "s1"}
	s.MergeBatch("s2", []remoteproto.Match{{Path: "a"}})
	s.MergeBatch("s1", []remoteproto.Match{{Path: "a"}, {Path: "a"}, {Path: "b"}})
	if len(s.Matches) != 3 || s.Note() != "3 matches…" {
		t.Error(s.Note())
	}
	s.Finish("s1", &remoteproto.SearchSummary{Matches: 3}, "")
	if s.Note() != "3 matches in 2 files" || len(GroupByFile(s.Matches)) != 2 {
		t.Error(s.Note())
	}
	files := []remoteproto.GitFile{{Path: "a", Kind: "modified"}, {Path: "n", Kind: "renamed", OrigPath: "o"}, {Path: "u", Kind: "untracked"}, {Path: "c", Kind: "conflicted"}}
	gs := GroupChanges(files)
	if len(gs) != 3 || gs[0].ID != "conflicts" || len(gs[1].Files) != 2 {
		t.Errorf("%+v", gs)
	}
	inc := ToggleGroup(nil, gs[1])
	if !GroupIncluded(inc, gs[1]) || len(ToggleGroup(inc, gs[1])) != 0 || len(ToggleIncluded(inc, "a")) != 1 {
		t.Error("toggles")
	}
	if !reflect.DeepEqual(CommitPaths([]string{"n"}, files), []string{"n", "o"}) || len(StillChanged([]string{"gone", "a"}, files)) != 1 {
		t.Error("paths")
	}
	if ok, why := CommitState(false, "Box", "m", 1); ok || !strings.Contains(why, "Restricted Mode on Box") {
		t.Error(why)
	}
	if ok, _ := CommitState(true, "Box", "m", 1); !ok {
		t.Error("commit")
	}
}

func TestAddresses(t *testing.T) {
	if u := URI(Address{"box", "/srv/my api", "src/a b.go"}); u != "flint-remote://box/%2Fsrv%2Fmy%20api/src/a%20b.go" {
		t.Error(u)
	}
	if URI(Address{"box", "relative", "a"}) != "" || URI(Address{"box", "/srv", "../a"}) != "" {
		t.Error("invalid addresses")
	}
	if AddressName(Address{"box", "/srv/api", ""}) != "api" || AddressName(Address{"box", "/srv", "a/b.go"}) != "b.go" {
		t.Error("names")
	}
	if p, why := CheckOpenPath(" ./src/a.go "); p != "src/a.go" || why != "" {
		t.Error(p, why)
	}
	if _, why := CheckOpenPath("../x"); why == "" {
		t.Error("parent allowed")
	}
	if DebugWhy(RunConfig{Debug: "dlv"}) != "" || DebugWhy(RunConfig{}) == "" || TooOldNotice("Box") == "" || !IsTooOld(errors.New("remote-too-old: x")) {
		t.Error("run configs")
	}
}
