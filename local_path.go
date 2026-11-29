package main

import (
	"errors"
	"path/filepath"
	"strings"

	"flint/internal/mcptools"
)

// remoteScheme starts the address of a remote workspace's file
// (flint-remote://<machine>/<folder>/<path>, docs/design/remote-workspaces-files.md).
// Such a file is not on this machine: every binding that takes a path of this
// machine refuses it, as a second line of defence beside the frontend's own
// kind of tab for it, so no language server, terminal, run configuration,
// git command or agent snapshot can act on it by accident.
const remoteScheme = "flint-remote:"

var errNotLocal = errors.New("not a path on this machine")

// isRemoteAddress reports a remote workspace file's address.
func isRemoteAddress(p string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(p)), remoteScheme)
}

// localPath reports whether p is an absolute path on this machine.
func localPath(p string) error {
	if p == "" || isRemoteAddress(p) || !filepath.IsAbs(p) {
		return errNotLocal
	}
	return nil
}

// localEditor drops the entries of a snapshot that are remote files'
// addresses (the editor's own validation still refuses any other path that is
// not absolute).
func localEditor(s mcptools.EditorSnapshot) mcptools.EditorSnapshot {
	out := mcptools.EditorSnapshot{Files: []mcptools.OpenFile{}, Active: s.Active, Selection: s.Selection}
	for _, f := range s.Files {
		if !isRemoteAddress(f.Path) {
			out.Files = append(out.Files, f)
		}
	}
	if isRemoteAddress(s.Active) {
		out.Active, out.Selection = "", nil
	}
	return out
}
