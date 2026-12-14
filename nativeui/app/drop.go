package app

import (
	"slices"

	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// maxDroppedFiles is MAX_DROPPED_FILES: a folder of files must not open
// hundreds of tabs.
const maxDroppedFiles = 20

// dropPlan is lib/drop.ts's DropPlan.
type dropPlan struct {
	open  string   // folder to open as the project (only when none is open)
	add   []string // folders to attach to the workspace
	files []string // files to open in tabs
}

// planDrop is lib/drop.ts's planDrop.
func planDrop(dropped []DroppedPath, roots []string) dropPlan {
	var p dropPlan
	var dirs []string
	for _, d := range dropped {
		switch {
		case d.Dir && !slices.Contains(roots, d.Path):
			dirs = append(dirs, d.Path)
		case !d.Dir && len(p.files) < maxDroppedFiles:
			p.files = append(p.files, d.Path)
		}
	}
	if len(roots) == 0 && len(dirs) > 0 {
		p.open, p.add = dirs[0], dirs[1:]
		return p
	}
	p.add = dirs
	return p
}

// installDrop: what reaches Flint from outside as files:dropped (a second
// `flint <file>`, Finder's Open With while Flint runs) opens as store/drop.ts
// openDropped does: folders as projects, files in tabs. Attaching a folder
// by path has no request in the files area yet: those folders are named in
// a toast instead.
func (a *Area) installDrop() {
	shell.Subscribe(a.s.Bus, func(e Dropped) {
		p := planDrop(e.Paths, a.s.Workspace().Roots)
		if p.open != "" {
			a.s.Bus.Publish(files.OpenFolderRequest{Path: p.open})
		}
		for _, dir := range p.add {
			a.s.Toast("Adding a folder to the workspace from outside is not in the native window yet: "+dir, shell.ToastWarning)
		}
		for _, f := range p.files {
			a.s.Bus.Publish(files.OpenFileRequest{Path: f})
		}
	})
}
