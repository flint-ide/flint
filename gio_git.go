//go:build gio && !headless

package main

import (
	"flint/internal/git"
	"flint/internal/textdiff"
	"flint/internal/workspace"
	nativegit "flint/nativeui/git"
)

// The git area (nativeui/git): the Commit panel, the branch button, diff,
// history and merge tabs, blame and change marks in file editors, on
// GitAPI, DiffAPI and WorkspaceAPI.ReadFile.

func init() {
	registerGioArea(gioArea{name: "git", order: 30, install: func(env *gioAreaEnv) func() {
		g, ok := gioService[*GitAPI](env)
		if !ok {
			return nil
		}
		ws, ok := gioService[*WorkspaceAPI](env)
		if !ok {
			return nil
		}
		d, _ := gioService[*DiffAPI](env)
		nativegit.Install(env.shell, gioGit{g, ws, d})
		return nil // the repository loads when the workspace's folders are known
	}})
	gioEvent(eventGitChanged, func(root string) any { return nativegit.Changed{Root: root} })
}

// gioGit is nativegit.Backend on GitAPI, DiffAPI and WorkspaceAPI.
type gioGit struct {
	*GitAPI
	ws   *WorkspaceAPI
	diff *DiffAPI
}

func (g gioGit) Info(dir string) (nativegit.RepoInfo, error) {
	i, err := g.GitAPI.Info(dir)
	return nativegit.RepoInfo{IsRepo: i.IsRepo, Root: i.Root}, err
}

func (g gioGit) FileHistory(path string, limit int) (string, []git.FileCommit, error) {
	h, err := g.GitAPI.FileHistory(path, limit)
	return h.Root, h.Commits, err
}

func (g gioGit) ReadFile(path string) (workspace.FileContent, error) { return g.ws.ReadFile(path) }

func (g gioGit) Marks(base, current string) []textdiff.LineMark {
	if g.diff == nil {
		return DiffAPI{}.Marks(base, current)
	}
	return g.diff.Marks(base, current)
}

var _ nativegit.Backend = gioGit{}
