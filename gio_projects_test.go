//go:build gio && !headless

package main

import (
	fp "flint/internal/features/projects"
	nativeprojects "flint/nativeui/projects"
)

func init() {
	clone := fp.CloneEvent{Project: "/p", Repo: "api", Destination: "/src/api", Progress: "10%"}
	gioEventCases = append(gioEventCases,
		gioEventCase{fp.EventChanged, []any{"/p"}, nativeprojects.Changed{Folder: "/p"}},
		gioEventCase{fp.EventChanged, []any{""}, nativeprojects.Changed{}},
		gioEventCase{fp.EventCloneProgress, []any{clone}, nativeprojects.CloneProgress(clone)},
		gioEventCase{fp.EventCloneDone, []any{fp.CloneEvent{Project: "/p", Repo: "api", Done: true}}, nativeprojects.CloneDone{Project: "/p", Repo: "api", Done: true}},
		gioEventCase{fp.EventAutoStart, []any{fp.AutoStart{Project: "/p", ID: "one", Tasks: 2}}, nativeprojects.AutoStarted{Project: "/p", ID: "one", Tasks: 2}},
		gioEventCase{fp.EventReview, []any{fp.ItemEvent{Project: "/p", ID: "one", Title: "One"}}, nativeprojects.Review{Project: "/p", ID: "one", Title: "One"}},
	)
	gioWantAreas = append(gioWantAreas, "projects")
}
