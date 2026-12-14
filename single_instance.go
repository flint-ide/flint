//go:build !server && !gio

package main

import "github.com/wailsapp/wails/v3/pkg/application"

// singleInstance makes a second `flint <folder>` hand the folder to the running
// Flint (which switches to it and comes to the front) instead of starting
// another app. Instances with their own config directory (FLINT_CONFIG_DIR, as
// in development) stay separate.
func singleInstance(a *App) *application.SingleInstanceOptions {
	return &application.SingleInstanceOptions{
		UniqueID: singleInstanceID(a.configDir),
		OnSecondInstanceLaunch: func(data application.SecondInstanceData) {
			a.secondLaunch(data.Args, data.WorkingDir)
		},
	}
}
