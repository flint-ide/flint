//go:build !windows

package platform

import (
	"os/exec"
	"runtime"
)

// openCommand is the opener; tests replace it.
var openCommand = func(link string) *exec.Cmd {
	if runtime.GOOS == "darwin" {
		return exec.Command("open", link)
	}
	return exec.Command("xdg-open", link)
}

func openURL(link string) error {
	cmd := openCommand(link)
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
