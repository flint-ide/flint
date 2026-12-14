//go:build gio && !headless

package main

import (
	"flint/internal/remote"
	"flint/internal/remoteproto"
	nativeremote "flint/nativeui/remote"
	"flint/nativeui/terminals"
)

func init() {
	ms := remote.MachineStatus{ID: "box", State: remote.StateFailed, Error: "ssh: refused"}
	ws := remote.WorkspaceStatus{ID: "box", State: remote.StateConnected, Version: "1.2"}
	ch := remoteproto.Changed{Runs: true, ChatSeqs: map[string]uint64{"c1": 4}}
	matches := []remoteproto.Match{{Path: "a.go", Line: 3, Text: "x"}}
	sum := remoteproto.SearchSummary{Matches: 1, Files: 1}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventMachineStatus, []any{ms}, ms},
		gioEventCase{eventMachineWorkspace, []any{ws}, ws},
		gioEventCase{eventRemoteChanged, []any{RemoteChanged{Machine: "box", Changed: ch}}, nativeremote.Changed{Machine: "box", Changed: ch}},
		gioEventCase{eventRemoteSearch, []any{RemoteSearchBatch{Machine: "box", ID: "s1", Matches: matches}},
			nativeremote.SearchBatch{Machine: "box", ID: "s1", Matches: matches}},
		gioEventCase{eventRemoteSearchDone, []any{RemoteSearchDone{Machine: "box", ID: "s1", Summary: sum}},
			nativeremote.SearchDone{Machine: "box", ID: "s1", Summary: sum}},
	)
	gioWantAreas = append(gioWantAreas, "remote")
}

var _ terminals.RemoteBackend = gioTerminals{}
