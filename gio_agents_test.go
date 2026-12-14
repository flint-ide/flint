//go:build gio && !headless

package main

import (
	as "flint/internal/agentsession"
	"flint/internal/usage"
	"flint/nativeui/agents"
)

func init() {
	info := as.SessionInfo{ID: "s1", Agent: "claude", Engine: "claude", Cwd: "/p"}
	alert := usage.Alert{Scope: "day", Key: "2026-12-14", Kind: "usd", Limit: 5, Spent: 6}
	gioEventCases = append(gioEventCases,
		gioEventCase{eventAgentEvent, []any{as.Event{SessionID: "s1", Kind: as.KindMessageChunk, Text: "hi"}},
			as.Event{SessionID: "s1", Kind: as.KindMessageChunk, Text: "hi"}},
		gioEventCase{eventAgentEvent, []any{&as.Event{SessionID: "s1", Kind: as.KindTurnEnd}}, as.Event{SessionID: "s1", Kind: as.KindTurnEnd}},
		gioEventCase{eventChatOpened, []any{ChatOpened{Info: info, Parent: "s0", TaskID: "t1", Role: "reviewer", Background: true}},
			agents.ChatOpened{Info: info, Parent: "s0", TaskID: "t1", Role: "reviewer", Background: true}},
		gioEventCase{eventTasksChanged, nil, agents.TasksChanged{}},
		gioEventCase{eventUsageChanged, nil, agents.UsageChanged{}},
		gioEventCase{eventUsageAlert, []any{UsageAlert{SessionID: "s1", Alert: alert, TaskTitle: "Fix"}},
			agents.UsageAlert{SessionID: "s1", Alert: alert, TaskTitle: "Fix"}},
		gioEventCase{eventTermAgent, []any{TermAgent{ID: "t1", State: "waiting"}}, agents.TerminalAgent{ID: "t1", State: "waiting"}},
	)
	gioWantAreas = append(gioWantAreas, "agents")
}
