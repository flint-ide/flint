//go:build gio && !headless

package main

import (
	fw "flint/internal/features/workflows"
	nativeworkflows "flint/nativeui/workflows"
)

func init() {
	gioEventCases = append(gioEventCases,
		gioEventCase{fw.EventChanged, []any{"r1"}, nativeworkflows.Changed{RunID: "r1"}},
		gioEventCase{fw.EventChanged, []any{""}, nativeworkflows.Changed{}},
		gioEventCase{eventChatQuestions, nil, nativeworkflows.QuestionsChanged{}},
	)
	gioWantAreas = append(gioWantAreas, "workflows")
}
