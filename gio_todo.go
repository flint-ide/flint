//go:build gio && !headless

package main

import (
	ftodo "flint/internal/features/todo"
	nativetodo "flint/nativeui/todo"
)

// The TODO area (nativeui/todo): the TODO panel on the todo feature's API.
// The feature can't be switched off, but its API is looked up as for any
// module: no API, no panel.

func init() {
	registerGioArea(gioArea{name: "todo", order: 70, install: func(env *gioAreaEnv) func() {
		api, ok := gioService[*ftodo.API](env)
		if !ok {
			return nil
		}
		nativetodo.Install(env.shell, api) // it scans when its panel is shown
		return nil
	}})
}

var _ nativetodo.Backend = (*ftodo.API)(nil)
