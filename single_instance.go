//go:build !server && !gio

package main

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/wailsapp/wails/v3/pkg/application"
)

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

// singleInstanceID names the instance of the config directory dir. On Linux
// it becomes a D-Bus bus name, whose elements may not start with a digit, so
// the hash goes after a letter: a hex hash starts with a digit 10 times in
// 16, and Flint then failed to start ("failed to initialize single instance
// manager").
func singleInstanceID(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	return "com.wails.flint.i" + hex.EncodeToString(sum[:6])
}
