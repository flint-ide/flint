package git

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// noHooks is a core.hooksPath in which Git finds no hook. Git for Windows
// looks for "/dev/null/pre-commit" in \dev\null of the current drive, where
// any user of the computer may create it; a folder that does not exist in the
// system's own can only be created by an administrator.
var noHooks = noHooksPath()

func noHooksPath() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		dir = `C:\Windows\System32`
	}
	return filepath.Join(dir, "flint-no-hooks")
}
