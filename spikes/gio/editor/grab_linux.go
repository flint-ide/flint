//go:build linux

package main

import (
	"bytes"
	"image"
	"image/png"
	"os/exec"
)

// grab takes a screenshot of the X root window with ImageMagick's import
// (X11 or XWayland only; it fails on a Wayland session).
func grab() (image.Image, error) {
	out, err := exec.Command("import", "-window", "root", "png:-").Output()
	if err != nil {
		return nil, err
	}
	return png.Decode(bytes.NewReader(out))
}
