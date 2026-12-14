//go:build gio && !headless

package main

import nativegit "flint/nativeui/git"

func init() {
	gioEventCases = append(gioEventCases,
		gioEventCase{eventGitChanged, []any{"/p"}, nativegit.Changed{Root: "/p"}},
	)
	gioWantAreas = append(gioWantAreas, "git")
}
