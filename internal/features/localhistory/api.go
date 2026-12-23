package localhistory

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"flint/internal/feature"
	"flint/internal/filehistory"
	"flint/internal/pathcmp"
	"flint/internal/workspace"
)

// API is the local history for the window.
type API struct {
	r *recorder
}

// FileVersions is the history of one file.
type FileVersions struct {
	Path string `json:"path"`
	// Exists: there is a file at Path now.
	Exists bool `json:"exists"`
	// Versions are the recorded versions, newest first.
	Versions []filehistory.Version `json:"versions"`
}

// Versions lists the recorded versions of a file in an open folder.
func (a *API) Versions(path string) (FileVersions, error) {
	path, err := a.inWorkspace(path)
	if err != nil {
		return FileVersions{}, err
	}
	list, err := a.r.store.Versions(path)
	if err != nil {
		return FileVersions{}, err
	}
	if list == nil {
		list = []filehistory.Version{}
	}
	return FileVersions{Path: path, Exists: !missing(path), Versions: list}, nil
}

// Text is a version's text.
func (a *API) Text(path, id string) (string, error) {
	path, err := a.inWorkspace(path)
	if err != nil {
		return "", err
	}
	v, err := a.r.store.Version(path, id)
	if err != nil {
		return "", err
	}
	if v.Deleted {
		return "", errors.New("the file was deleted then: choose an earlier version")
	}
	data, err := a.r.store.Text(v)
	return string(data), err
}

// DeletedFile is a deleted file local history can bring back.
type DeletedFile struct {
	Path string `json:"path"`
	// Time is when it was deleted (unix milliseconds) and Cause what did it.
	Time  int64             `json:"time"`
	Cause filehistory.Cause `json:"cause"`
	// Version is the id of its last text, Size its length.
	Version string `json:"version"`
	Size    int64  `json:"size"`
}

// Deleted lists the deleted files of a folder in the workspace, the last
// deleted first.
func (a *API) Deleted(folder string) ([]DeletedFile, error) {
	folder, err := a.inWorkspace(folder)
	if err != nil {
		return nil, err
	}
	lasts, err := a.r.store.Within(folder)
	if err != nil {
		return nil, err
	}
	out := []DeletedFile{}
	for _, d := range lasts {
		if !d.Deleted || d.Moved != "" || !missing(d.Path) {
			continue
		}
		list, err := a.r.store.Versions(d.Path)
		if err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(list, func(v filehistory.Version) bool { return !v.Deleted }); i >= 0 {
			out = append(out, DeletedFile{Path: d.Path, Time: d.Time, Cause: d.Cause, Version: list[i].ID, Size: list[i].Size})
		}
	}
	slices.SortStableFunc(out, func(a, b DeletedFile) int { return int(max(-1, min(1, b.Time-a.Time))) })
	return out, nil
}

// RestoreDeleted writes a version of a file that is not there any more back
// to its place. A file that is there is changed in the editor instead, where
// it can be undone.
func (a *API) RestoreDeleted(path, id string) error {
	path, err := a.inWorkspace(path)
	if err != nil {
		return err
	}
	if !missing(path) {
		return fmt.Errorf("there is a file at %s again: open it to restore an earlier version", path)
	}
	return a.restore(path, id)
}

// restore writes a version of path to disk, recording what it replaces.
func (a *API) restore(path, id string) error {
	if err := a.r.restorable(path); err != nil {
		return err
	}
	data, err := a.Text(path, id)
	if err != nil {
		return err
	}
	done := a.r.fileWrites([]feature.FileWrite{{Path: path, What: filehistory.WhatRestore}})
	if done != nil {
		defer done()
	}
	if !missing(path) {
		return workspace.WriteFile(path, data)
	}
	return a.create(path, data)
}

// create writes a new file through os.Root, so a folder that was swapped
// for a link never leads out of the workspace folder, and never replaces a
// file that appeared meanwhile.
func (a *API) create(path, data string) error {
	i := slices.IndexFunc(a.r.host.Roots(), func(r string) bool { return pathcmp.Within(r, path) })
	if i < 0 {
		return fmt.Errorf("%s is not inside an open folder", path)
	}
	top := a.r.host.Roots()[i]
	rel, ok := pathcmp.Rel(top, path)
	if !ok || rel == "." {
		return fmt.Errorf("%s is not a file in %s", path, top)
	}
	root, err := os.OpenRoot(top)
	if err != nil {
		return err
	}
	defer root.Close()
	name := filepath.FromSlash(rel)
	if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(data)
	return errors.Join(err, f.Close())
}

// Usage is what local history takes on disk.
func (a *API) Usage() (filehistory.Usage, error) { return a.r.store.Usage() }

// Clear deletes the whole local history, of every folder.
func (a *API) Clear() error {
	if err := a.r.store.Clear(); err != nil {
		return err
	}
	a.r.host.Emit(eventChanged, []string{})
	return nil
}

// inWorkspace is path as the store knows it, refused outside the open
// folders. A path that reaches a folder through a link (/tmp on macOS) is
// named under the folder as it was opened.
func (a *API) inWorkspace(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path must be absolute: %q", path)
	}
	if under, ok := underRoot(a.r.host.Roots(), path); ok {
		return under, nil
	}
	return "", fmt.Errorf("%s is not inside an open folder", path)
}

// underRoot names path under one of the roots as they were opened.
func underRoot(roots []string, path string) (string, bool) {
	path = filepath.Clean(path)
	for _, root := range roots {
		if pathcmp.Within(root, path) {
			return path, true
		}
	}
	real := realPath(path)
	for _, root := range roots {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			if rel, ok := pathcmp.Rel(resolved, real); ok {
				return filepath.Join(root, filepath.FromSlash(rel)), true
			}
		}
	}
	return "", false
}
