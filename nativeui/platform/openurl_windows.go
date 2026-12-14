//go:build windows

package platform

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// openURL hands the link to the shell's handler for its scheme (the
// default browser), without a console window.
func openURL(link string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	file, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	if err := windows.ShellExecute(0, verb, file, nil, nil, windows.SW_SHOWNORMAL); err != nil {
		return fmt.Errorf("open %s: %w", link, err)
	}
	return nil
}
