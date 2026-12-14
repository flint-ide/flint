//go:build gio && !headless

package main

import (
	"encoding/json"

	"flint/internal/extensions/host"
)

func init() {
	gioEventCases = append(gioEventCases,
		gioEventCase{host.EventStatus, []any{host.StatusEvent{Extension: "x.y", Item: host.StatusText{ID: "x.y.n", Text: "3"}}},
			host.StatusEvent{Extension: "x.y", Item: host.StatusText{ID: "x.y.n", Text: "3"}}},
		gioEventCase{host.EventOpenTab, []any{host.OpenTabEvent{Extension: "x.y", View: "x.y.t", Key: "7", Title: "#7", Data: json.RawMessage(`1`)}},
			host.OpenTabEvent{Extension: "x.y", View: "x.y.t", Key: "7", Title: "#7", Data: json.RawMessage(`1`)}},
		gioEventCase{host.EventAsk, []any{host.AskEvent{Extension: "x.y", Prompt: "fix"}}, host.AskEvent{Extension: "x.y", Prompt: "fix"}},
		gioEventCase{host.EventOpenTerminal, []any{host.OpenTerminalEvent{Extension: "x.y", Command: []string{"ls"}}},
			host.OpenTerminalEvent{Extension: "x.y", Command: []string{"ls"}}},
		gioEventCase{host.EventDecorations, []any{host.DecorationsEvent{Extension: "x.y", Set: "x.y.s", Path: "/p/a.go", Version: 2}},
			host.DecorationsEvent{Extension: "x.y", Set: "x.y.s", Path: "/p/a.go", Version: 2}},
		gioEventCase{host.EventDecorationsCleared, []any{host.ClearDecorationsEvent{Extension: "x.y"}}, host.ClearDecorationsEvent{Extension: "x.y"}},
	)
}
