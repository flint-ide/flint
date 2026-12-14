//go:build gio && !headless

package main

import "flint/nativeui/preview"

// The preview area (nativeui/preview): image tabs and the Markdown
// preview of file tabs. Rendering and image reading are nativeui/markdown's
// own; the area only opens the links of a preview.

func init() {
	registerGioArea(gioArea{name: "preview", order: 15, install: func(env *gioAreaEnv) func() {
		if _, ok := gioService[*PreviewAPI](env); !ok {
			return nil
		}
		preview.Install(env.shell, gioPreview{env.host.app})
		return nil
	}})
}

// gioPreview is preview.Backend.
type gioPreview struct{ app *App }

func (g gioPreview) OpenURL(url string) error { return g.app.openURL(url) }

var _ preview.Backend = gioPreview{}
