//go:build gio && !headless

package main

import (
	"flint/internal/scratch"
	nativescratch "flint/nativeui/scratch"
	"flint/nativeui/shell"
)

// The scratches area (nativeui/scratch): the Scratchpads panel,
// scratchpad tabs and scratch files, on ScratchAPI. Quitting saves the
// scratchpads first (store/quit.ts): its handler of app:before-close runs
// before the shell's quit handshake, which subscribes after every area.

func init() {
	registerGioArea(gioArea{name: "scratch", order: 60, install: func(env *gioAreaEnv) func() {
		api, ok := gioService[*ScratchAPI](env)
		if !ok {
			return nil
		}
		a := nativescratch.Install(env.shell, gioScratch{api})
		shell.Subscribe(env.shell.Bus, func(gioBeforeClose) { a.Flush() })
		return a.Start
	}})
}

// gioScratch is scratch.Backend on ScratchAPI.
type gioScratch struct{ api *ScratchAPI }

func (g gioScratch) List() []scratch.Scratch { return g.api.List() }
func (g gioScratch) Create(name, kind, connID, database string) (scratch.Scratch, error) {
	return g.api.Create(name, kind, connID, database)
}
func (g gioScratch) Content(id string) (string, error) { return g.api.Content(id) }
func (g gioScratch) Save(id, content string) error     { return g.api.Save(id, content) }
func (g gioScratch) Rename(id, name string) error      { return g.api.Rename(id, name) }
func (g gioScratch) Delete(id string) error            { return g.api.Delete(id) }
func (g gioScratch) Files() ([]scratch.File, error)    { return g.api.Files() }
func (g gioScratch) DeleteFile(path string) error      { return g.api.DeleteFile(path) }
func (g gioScratch) CreateFile(name, content string) (scratch.File, error) {
	return g.api.CreateFile(name, content)
}
func (g gioScratch) RenameFile(path, name string) (scratch.File, error) {
	return g.api.RenameFile(path, name)
}

var _ nativescratch.Backend = gioScratch{}
