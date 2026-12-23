//go:build !darwin && !linux && !windows

package workspace

import "errors"

// MoveToTrash is implemented on macOS, Linux and Windows; elsewhere nothing is deleted.
func MoveToTrash(string) error {
	return errors.New("moving to Trash is not supported on this system")
}
