//go:build windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Reveal selects path in a File Explorer window. Explorer reports nothing
// useful (its exit code is 1 on success too) and opens the Documents folder
// for a path it can't find, so that is checked here first.
func Reveal(path string) error {
	if _, err := os.Lstat(path); err != nil {
		return err
	}
	// From the system and never from PATH.
	dir, err := windows.GetSystemWindowsDirectory()
	if err != nil {
		return fmt.Errorf("find File Explorer: %w", err)
	}
	explorer := filepath.Join(dir, "explorer.exe")
	line, err := selectLine(explorer, path)
	if err != nil {
		return err
	}
	cmd := exec.Command(explorer)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open File Explorer: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// selectLine is the command line that makes Explorer select path. Explorer
// reads its line itself: the quotes go around the path alone, not around the
// whole argument as os/exec would put them.
func selectLine(explorer, path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\"\x00") {
		return "", fmt.Errorf("invalid path %q", path)
	}
	return `"` + explorer + `" /select,"` + filepath.Clean(path) + `"`, nil
}

// PrefersDark reads the app colour of Settings ▸ Personalization ▸ Colors.
// Unknown means Flint's default, dark.
func PrefersDark() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	return prefersDark(k)
}

func prefersDark(k registry.Key) bool {
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err != nil || light == 0
}
