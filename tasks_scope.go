package main

import (
	as "flint/internal/agentsession"
	"flint/internal/git"
)

// TaskChanges is what a task changed (git.DiffStat, its fields at the top
// level of the JSON as before) and, when the task's agent is a defined agent
// whose profile declares a scope, which changed files lie outside it. The
// scope is enforced only on the agent's edit-tool requests; a shell command
// can write anywhere, so this marks for the reviewer what landed outside. A
// review aid, not enforcement.
type TaskChanges struct {
	git.DiffStat
	// Scope is the profile's scope the files were checked against (globs
	// relative to the worktree); empty when the agent declares none, and then
	// nothing is marked.
	Scope []string `json:"scope"`
	// Outside lists the listed files (their Path) outside Scope, in the order
	// of Files.
	Outside []string `json:"outside"`
}

// outsideScope returns the paths of files outside scope, matched with the
// same matcher that gates the agent's edits (paths are relative to the
// worktree, the task chat's folder). A rename is outside when either its old
// or its new path is: the agent wrote both. No scope marks nothing.
func outsideScope(scope []string, files []git.FileStat) []string {
	out := []string{}
	if len(scope) == 0 {
		return out
	}
	for _, f := range files {
		if !as.MatchScope(scope, f.Path) || f.OrigPath != "" && !as.MatchScope(scope, f.OrigPath) {
			out = append(out, f.Path)
		}
	}
	return out
}

// scopeChanges marks st against the scope of agent's profile, if it has one.
func (a *App) scopeChanges(agent string, st git.DiffStat) TaskChanges {
	if st.Files == nil {
		st.Files = []git.FileStat{}
	}
	c := TaskChanges{DiffStat: st, Scope: []string{}}
	if p := a.definedProfile(agent); p != nil && p.Scope != nil {
		c.Scope = p.Scope
	}
	c.Outside = outsideScope(c.Scope, st.Files)
	return c
}
