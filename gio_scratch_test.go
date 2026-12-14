//go:build gio && !headless

package main

import (
	"testing"

	"flint/internal/scratch"
)

func init() { gioWantAreas = append(gioWantAreas, "scratch") }

// The adapter passes ScratchAPI's calls through.
func TestGioScratchBackend(t *testing.T) {
	st, err := scratch.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := gioScratch{&ScratchAPI{app: &App{scratch: st}}}
	sc, err := g.Create("", "markdown", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.Save(sc.ID, "# hi"); err != nil {
		t.Fatal(err)
	}
	if text, err := g.Content(sc.ID); err != nil || text != "# hi" {
		t.Fatalf("content %q %v", text, err)
	}
	if err := g.Rename(sc.ID, "Ideas"); err != nil || g.List()[0].Name != "Ideas" {
		t.Fatalf("rename: %v %+v", err, g.List())
	}
	f, err := g.CreateFile("a.json", "{}")
	if err != nil {
		t.Fatal(err)
	}
	if f, err = g.RenameFile(f.Path, "b.json"); err != nil || f.Name != "b.json" {
		t.Fatalf("rename file %+v %v", f, err)
	}
	if fs, err := g.Files(); err != nil || len(fs) != 1 {
		t.Fatalf("files %+v %v", fs, err)
	}
	if err := g.DeleteFile(f.Path); err != nil {
		t.Fatal(err)
	}
	if err := g.Delete(sc.ID); err != nil || len(g.List()) != 0 {
		t.Fatalf("delete: %v", err)
	}
}
