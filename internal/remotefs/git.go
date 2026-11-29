package remotefs

import (
	"context"
	"encoding/base64"
	"errors"
	"path/filepath"

	"flint/internal/git"
	"flint/internal/remoteproto"
)

// repo opens the repository whose top folder is folder. A folder inside a
// larger repository is refused: its status and commit would reach paths
// outside the folder.
func (f *FS) repo(ctx context.Context, folder string) (*git.Repo, error) {
	root, real, err := f.open(folder)
	if err != nil {
		return nil, err
	}
	root.Close()
	r, err := git.Open(ctx, real)
	if errors.Is(err, git.ErrNotRepository) {
		return nil, refuse("%s is not a git repository", filepath.Base(real))
	}
	if err != nil {
		return nil, refuse("git failed in the folder")
	}
	top, err := filepath.EvalSymlinks(r.Root)
	if err != nil || top != real {
		return nil, refuse("%s is not the top folder of a git repository", filepath.Base(real))
	}
	return r, nil
}

// GitStatus is `git status` of the folder. It runs as in Restricted Mode,
// whatever the folder's trust: no hooks, none of the repository's filters,
// textconv or fsmonitor, and it never recurses into a submodule, whose own
// config could define a filter.
func (f *FS) GitStatus(ctx context.Context, folder string) (remoteproto.GitStatus, error) {
	r, err := f.repo(ctx, folder)
	if err != nil {
		return remoteproto.GitStatus{}, err
	}
	r.Restricted = true
	st, err := r.Status(ctx)
	if errors.Is(err, git.ErrStatusTooLarge) {
		return remoteproto.GitStatus{}, refuse("%s", err.Error())
	}
	if err != nil {
		return remoteproto.GitStatus{}, refuse("git status failed")
	}
	out := remoteproto.GitStatus{
		Branch: st.Branch, Head: st.Head, Upstream: st.Upstream, Ahead: st.Ahead, Behind: st.Behind,
		Operation: st.Operation, Files: []remoteproto.GitFile{},
	}
	for _, c := range st.Files {
		if remoteproto.CheckPath(c.Path) != nil || (c.OrigPath != "" && remoteproto.CheckPath(c.OrigPath) != nil) {
			continue // not a path of the folder's files (a name the desktop would refuse)
		}
		if len(out.Files) >= remoteproto.MaxStatusFiles {
			out.Truncated = true
			break
		}
		out.Files = append(out.Files, remoteproto.GitFile{Path: c.Path, OrigPath: c.OrigPath, Kind: c.Kind, Index: c.Index, Worktree: c.Worktree})
	}
	return out, nil
}

// GitShow is a file's content at HEAD or in the index, bounded like Read.
// It runs as in Restricted Mode, like GitStatus.
func (f *FS) GitShow(ctx context.Context, folder, rev, path string) (remoteproto.ReadResult, error) {
	r, err := f.repo(ctx, folder)
	if err != nil {
		return remoteproto.ReadResult{}, err
	}
	r.Restricted = true
	rv, err := r.FileAt(ctx, rev, path)
	if err != nil {
		return remoteproto.ReadResult{}, refuse("git show failed")
	}
	if !rv.Exists {
		return remoteproto.ReadResult{Data: ""}, nil
	}
	if rv.Binary {
		return remoteproto.ReadResult{Exists: true, Binary: true}, nil
	}
	b := []byte(rv.Content)
	size := int64(len(b))
	res := remoteproto.ReadResult{Exists: true, Size: size}
	if len(b) > remoteproto.MaxEdit {
		res.Truncated = true
		b = cutRune(b[:remoteproto.MaxEdit])
	}
	res.Data = base64.StdEncoding.EncodeToString(b)
	return res, nil
}

// GitCommit commits the paths in a trusted folder. A commit runs the
// repository's hooks, so a folder in Restricted Mode refuses it.
func (f *FS) GitCommit(ctx context.Context, folder, message string, paths []string) (remoteproto.GitCommitResult, error) {
	if f.cfg.Trusted == nil || !f.cfg.Trusted(folder) {
		return remoteproto.GitCommitResult{}, refuse("this folder is in Restricted Mode on the machine: a commit runs the repository's hooks, so it is off until the folder is trusted there")
	}
	r, err := f.repo(ctx, folder)
	if err != nil {
		return remoteproto.GitCommitResult{}, err
	}
	hash, err := r.Commit(ctx, message, paths, false)
	if err != nil {
		var ge *git.Error
		if errors.As(err, &ge) {
			return remoteproto.GitCommitResult{}, refuse("git commit failed: %s", remoteproto.Cut(remoteproto.CleanText(ge.Msg), 500))
		}
		return remoteproto.GitCommitResult{}, refuse("%s", remoteproto.Cut(remoteproto.CleanText(err.Error()), 500))
	}
	return remoteproto.GitCommitResult{Hash: hash}, nil
}
