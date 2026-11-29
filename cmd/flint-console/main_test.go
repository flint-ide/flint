package main

import (
	"os"
	"path/filepath"
	"testing"
)

// launchApp names the app next to the program and refuses when it is missing,
// instead of searching PATH.
func TestLaunchAppNeedsTheAppNextToIt(t *testing.T) {
	self, _ := os.Executable()
	if _, err := os.Stat(filepath.Join(filepath.Dir(self), appName)); err == nil {
		t.Skip("an app named " + appName + " sits next to the test binary")
	}
	if err := launchApp(nil); err == nil {
		t.Error("launchApp succeeded without an app next to the program")
	}
}
