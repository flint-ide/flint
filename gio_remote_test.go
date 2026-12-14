//go:build gio && !headless

package main

import (
	"flint/internal/lsp"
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
	diags := []lsp.Diagnostic{{Severity: 1, Message: "undefined: x"}}
	lst := RemoteLSPStatus{Machine: "box", Folder: "/srv", Language: "go", State: "ready", Message: "On box: ok", Served: true}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventRemoteDiagnostics, []any{RemoteDiagnostics{URI: "flint-remote://box/%2Fsrv/a.go", Diagnostics: diags}},
			nativeremote.Diagnostics{URI: "flint-remote://box/%2Fsrv/a.go", Diagnostics: diags}},
		gioEventCase{eventRemoteLSPStatus, []any{lst},
			nativeremote.LSPStatus{Machine: "box", Folder: "/srv", Language: "go", State: "ready", Message: "On box: ok", Served: true}},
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
