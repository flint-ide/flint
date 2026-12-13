//go:build tools

// Package tools pins the module's dependencies while the packages that use
// them are being written. Remove an import once a real package uses it.
package tools

import (
	_ "charm.land/cvt"
	_ "flint/internal/settings"
	_ "gioui.org/app"
	_ "gioui.org/x/component"
	_ "github.com/creack/pty"
	_ "github.com/go-text/typesetting/segmenter"
	_ "golang.org/x/image/vector"
)
