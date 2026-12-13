//go:build !linux

package main

import (
	"errors"
	"image"
)

// grab has no in-process screen capture outside X11. Phase 0b takes
// screenshots by hand (README); blank-row checks and -shot are skipped.
func grab() (image.Image, error) {
	return nil, errors.New("screenshots from the program are only implemented for X11; use the OS screenshot tool")
}
