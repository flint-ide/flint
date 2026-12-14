package git

// The file tree menu's git entries (fileTreeMenu.ts): Show History, Show
// Diff and Rollback for the right-clicked rows.

import (
	"path/filepath"
	"strconv"

	igit "flint/internal/git"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// changesUnder are the changed files at or under any of paths, per
// repository (store/git.ts changesUnder).
func (a *Area) changesUnder(paths []string) []repoChanges {
	var out []repoChanges
	for _, v := range a.repoStatuses() {
		var fs []igit.FileChange
		for _, f := range v.status.Files {
			abs := v.root + "/" + f.Path
			for _, p := range paths {
				if within(abs, p) {
					fs = append(fs, f)
					break
				}
			}
		}
		if len(fs) > 0 {
			out = append(out, repoChanges{v.root, fs})
		}
	}
	return out
}

// inRepo: a workspace folder is in a git repository (the Commit panel's
// switcher counts every one).
func (a *Area) inRepo(root string) bool {
	if a.folder == root {
		return a.isRepo
	}
	_, ok := a.counts[root]
	return ok
}

// ConfirmRollbackIn asks once, then rolls back the files of every
// repository (store/git.ts confirmRollbackIn).
func (a *Area) ConfirmRollbackIn(groups []repoChanges) {
	var all []igit.FileChange
	for _, g := range groups {
		all = append(all, g.files...)
	}
	if len(all) == 0 {
		return
	}
	msg, label := rollbackPrompt(all)
	a.s.Confirm(msg, label, func(ok bool) {
		if !ok {
			return
		}
		for _, g := range groups {
			a.rollback(g.root, g.files)
		}
	})
}

// treeMenu is fileTreeMenu.ts's git entries for the targets.
func (a *Area) treeMenu(targets []files.TreeTarget) []shell.MenuItem {
	if len(targets) == 0 {
		return nil
	}
	paths := make([]string, len(targets))
	for i, t := range targets {
		paths[i] = t.Path
	}
	var single *files.TreeTarget
	if len(targets) == 1 {
		single = &targets[0]
	}
	folder := ""
	if len(a.roots) > 0 {
		folder = a.roots[0]
	}
	if single != nil {
		folder = single.Path
		if !single.IsDir {
			folder = filepath.Dir(single.Path)
		}
	}
	root := shell.RootOf(a.roots, folder)
	if root == "" && len(a.roots) > 0 {
		root = a.roots[0]
	}
	groups := a.changesUnder(paths)
	n := 0
	var changedRoot string
	var changed *igit.FileChange
	for _, g := range groups {
		n += len(g.files)
		if single != nil && !single.IsDir && changed == nil {
			for i, f := range g.files {
				if g.root+"/"+f.Path == single.Path {
					changedRoot, changed = g.root, &g.files[i]
					break
				}
			}
		}
	}
	var items []shell.MenuItem
	if single != nil && !single.IsDir && a.inRepo(root) {
		p := single.Path
		items = append(items, shell.MenuItem{Label: "Show History", Run: func() { a.ShowHistory(p) }})
	}
	if n > 0 {
		if changed != nil && changed.Kind != "conflicted" {
			p, base, gitRoot := single.Path, single.Path, changedRoot
			if changed.OrigPath != "" {
				base = gitRoot + "/" + changed.OrigPath
			}
			items = append(items, shell.MenuItem{Label: "Show Diff", Run: func() { a.OpenDiff(gitRoot, p, base) }})
		}
		label := "Rollback…"
		if n > 1 {
			label = "Rollback " + strconv.Itoa(n) + " Changed Files…"
		}
		items = append(items, shell.MenuItem{Label: label, Run: func() { a.ConfirmRollbackIn(groups) }})
	}
	return items
}
