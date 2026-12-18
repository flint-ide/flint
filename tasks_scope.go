package main

import (
	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/git"
)

// Where TaskChanges.Scope came from.
const (
	scopeFromTask  = "task"  // the task's expected paths
	scopeFromAgent = "agent" // the defined agent's profile scope
)

// TaskChanges is what a task changed (git.DiffStat, its fields at the top
// level of the JSON as before) and which changed files lie outside the
// task's expected paths or, without them, outside the scope of the task's
// defined agent. Neither is enforced by this: expected paths are never
// checked against the agent's edits, and a profile's scope only gates the
// agent's edit-tool requests (a shell command can write anywhere). It marks
// for the reviewer what landed outside: a review aid.
type TaskChanges struct {
	git.DiffStat
	// Scope are the globs (relative to the worktree) the files were checked
	// against; empty when the task has no expected paths and its agent
	// declares no scope, and then nothing is marked.
	Scope []string `json:"scope"`
	// ScopeFrom says where Scope came from, for the wording: "task" (the
	// task's expected paths), "agent" (its defined agent's profile) or ""
	// (none).
	ScopeFrom string `json:"scopeFrom"`
	// Outside lists the listed files (their Path) outside Scope, in the order
	// of Files.
	Outside []string `json:"outside"`
	// Reviewed lists the listed files (their Path) the user marked reviewed
	// whose content is still the one they marked, in the order of Files
	// (tasks_reviewed.go).
	Reviewed []string `json:"reviewed"`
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

// scopeChanges marks st, task's changes, against the task's expected paths
// when it has some (the user said where this task should work, which says
// more than the agent's general scope), else against the scope of its
// agent's profile, if it has one.
func (a *App) scopeChanges(task agenttask.Task, st git.DiffStat) TaskChanges {
	if st.Files == nil {
		st.Files = []git.FileStat{}
	}
	c := TaskChanges{DiffStat: st, Scope: []string{}, Reviewed: []string{}}
	if len(task.ExpectedPaths) > 0 {
		c.Scope, c.ScopeFrom = task.ExpectedPaths, scopeFromTask
	} else if p := a.definedProfile(task.Agent); p != nil && len(p.Scope) > 0 {
		c.Scope, c.ScopeFrom = p.Scope, scopeFromAgent
	}
	c.Outside = outsideScope(c.Scope, st.Files)
	return c
}
