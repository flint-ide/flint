//go:build gio && !headless

package main

import (
	"flint/internal/extensions/host"
	"flint/internal/workspace"
	"flint/nativeui/files"
	nativesearch "flint/nativeui/search"
	"flint/nativeui/shell"
)

// The files area (nativeui/files): the Files panel, file tabs, opening and
// adding folders, on WorkspaceAPI.

func init() {
	registerGioArea(gioArea{name: "files", order: 10, install: func(env *gioAreaEnv) func() {
		ws, ok := gioService[*WorkspaceAPI](env)
		if !ok {
			return nil
		}
		a := files.Install(env.shell, gioFiles{ws})
		// The tree menu's Find in Folder… is the search area's request; the
		// search area imports files, so files publishes its own type.
		shell.Subscribe(env.shell.Bus, func(e files.FindInFolder) {
			env.shell.Bus.Publish(nativesearch.FindInFolderRequest{Folder: e.Folder})
		})
		return a.Start
	}})
	gioEvent(eventFSChanged, func(paths []string) any { return files.Changed{Paths: paths} })
	gioEvent(eventFSRescan, func(root string) any { return files.Rescan{Root: root} })
	gioEvent(eventFSWarning, func(msg string) any { return files.Warning{Message: msg} })
	gioEvent(host.EventOpenFile, func(e host.OpenFileEvent) any { return files.OpenFileRequest{Path: e.Path, Line: e.Line} })
	gioEvent(eventMenuOpenFolder, func(path string) any { return files.OpenFolderRequest{Path: path} })
	gioEventNoData(eventMenuOpenRecent, files.RecentRequest{})
	gioEventNoData(eventMenuAddProject, files.AddFolderRequest{})
}

// gioFiles is files.Backend on WorkspaceAPI.
type gioFiles struct{ ws *WorkspaceAPI }

func (g gioFiles) InitialFolder() string { return g.ws.InitialFolder() }

// InitialFiles are the files Flint was started with; folders are left out
// (the web UI's openInitialFiles opens only files).
func (g gioFiles) InitialFiles() []string {
	var out []string
	for _, p := range g.ws.InitialFiles() {
		if !p.Dir {
			out = append(out, p.Path)
		}
	}
	return out
}

func (g gioFiles) RecentFolders() []string                             { return g.ws.RecentFolders() }
func (g gioFiles) PickFolder() (string, error)                         { return g.ws.PickFolder() }
func (g gioFiles) OpenFolder(path string) (string, error)              { return g.ws.OpenFolder(path) }
func (g gioFiles) AddRoot(path string) (string, error)                 { return g.ws.AddRoot(path) }
func (g gioFiles) IsTrusted(root string) bool                          { return g.ws.IsTrusted(root) }
func (g gioFiles) ListDir(path string) ([]workspace.Entry, error)      { return g.ws.ListDir(path) }
func (g gioFiles) ReadFile(path string) (workspace.FileContent, error) { return g.ws.ReadFile(path) }
func (g gioFiles) WriteFile(path, content string) error                { return g.ws.WriteFile(path, content) }
func (g gioFiles) IndexFiles(root string) (int, error)                 { return g.ws.IndexFiles(root) }
func (g gioFiles) RemoveRoot(path string) error                        { return g.ws.RemoveRoot(path) }
func (g gioFiles) CreateFile(dir, name string) (string, error)         { return g.ws.CreateFile(dir, name) }
func (g gioFiles) CreateFolder(dir, name string) (string, error)       { return g.ws.CreateFolder(dir, name) }
func (g gioFiles) RenamePath(path, newName string) (string, error) {
	return g.ws.RenamePath(path, newName)
}
func (g gioFiles) TrashPaths(paths []string) ([]string, error) { return g.ws.TrashPaths(paths) }
func (g gioFiles) RevealInFinder(path string) error            { return g.ws.RevealInFinder(path) }
func (g gioFiles) TrustFolder(path string) error               { return g.ws.TrustFolder(path) }

var _ files.Backend = gioFiles{}
