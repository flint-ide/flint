//go:build !darwin && !linux && !windows

package desktop

import "errors"

// Reveal is not implemented here.
func Reveal(string) error {
	return errors.New("showing files in the file manager is not supported on this system")
}

// PrefersDark keeps Flint's default, the dark theme.
func PrefersDark() bool { return true }
