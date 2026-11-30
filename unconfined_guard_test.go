package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"flint/internal/unconfined"
)

// The web view's file operations cannot write, replace, move or delete the
// confirmation file, even with the config folder (or a folder above it)
// open as a project; settings.json stays editable.
func TestWorkspaceBindingsRefuseTheConfirmationFile(t *testing.T) {
	parent := t.TempDir()
	cfg := filepath.Join(parent, "flint")
	if err := os.Mkdir(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	a := &App{configDir: cfg, roots: []string{parent}}
	w := &WorkspaceAPI{app: a}
	g := &GitAPI{app: a}
	record := filepath.Join(cfg, unconfined.FileName)
	forged := `{"confirmed":["agents","scriptSteps","extensions"]}`
	refused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, unconfined.ErrProtected) {
			t.Errorf("%s: err = %v, want the refusal", name, err)
		}
	}

	refused("WriteFile", w.WriteFile(record, forged))
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatal("WriteFile created the confirmation file")
	}
	_, err := w.CreateFile(cfg, unconfined.FileName)
	refused("CreateFile", err)
	_, err = w.CreateFolder(cfg, unconfined.FileName)
	refused("CreateFolder", err)
	refused("SaveMergeResult", g.SaveMergeResult(record, forged, "", true))

	// A file written elsewhere cannot be renamed onto it.
	other := filepath.Join(cfg, "other.json")
	if err := w.WriteFile(other, forged); err != nil {
		t.Fatal(err)
	}
	_, err = w.RenamePath(other, unconfined.FileName)
	refused("RenamePath onto it", err)

	// Once it exists, it cannot be renamed, trashed or overwritten, and
	// neither can the folder that holds it.
	if err := unconfined.Confirm(cfg, "agents"); err != nil {
		t.Fatal(err)
	}
	_, err = w.RenamePath(record, "x.json")
	refused("RenamePath of it", err)
	_, err = w.RenamePath(cfg, "flint-old")
	refused("RenamePath of its folder", err)
	_, err = w.TrashPaths([]string{other, record})
	refused("TrashPaths", err)
	_, err = w.TrashPaths([]string{cfg})
	refused("TrashPaths of its folder", err)
	refused("WriteFile over it", w.WriteFile(record, forged))
	if got := unconfined.Confirmed(cfg); len(got) != 1 {
		t.Errorf("confirmation changed: %v", got)
	}

	// settings.json and ordinary files are written as before.
	if err := w.WriteFile(filepath.Join(cfg, "settings.json"), `{}`); err != nil {
		t.Errorf("settings.json: %v", err)
	}
	if _, err := w.CreateFile(parent, "notes.txt"); err != nil {
		t.Errorf("CreateFile: %v", err)
	}
}
