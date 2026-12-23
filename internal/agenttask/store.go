package agenttask

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"slices"

	"flint/internal/pathcmp"
)

// Bounds of what state.json keeps: a few dozen tasks is a busy repository,
// and the list is read on every refresh of the panel.
const (
	MaxPerRepo = 50
	maxRepos   = 100
	MaxPrompt  = 8000 // bytes of a description (UTF-8): longer ones are refused
	// MaxGroup bounds the tasks one description starts at once (agents ×
	// attempts): each is a worktree on disk and an agent that spends tokens.
	MaxGroup     = 6
	idBytes      = 8
	idHexLength  = 2 * idBytes
	errDuplicate = "a task with this id already exists"
)

// Task is one remembered agent task.
type Task struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Prompt is the description the user wrote (redacted, at most MaxPrompt bytes):
	// the first message of the chat and the body of the pull request.
	Prompt string `json:"prompt"`
	Agent  string `json:"agent"`
	Branch string `json:"branch"`
	// Base is the branch the task started from and merges back into.
	Base string `json:"base"`
	// BaseCommit is where Branch started, to tell "merged" from "no commits yet".
	BaseCommit string `json:"baseCommit"`
	Worktree   string `json:"worktree"`
	// Checkout is the repository's main checkout, where git runs once the
	// worktree is gone.
	Checkout  string `json:"checkout"`
	CreatedAt int64  `json:"createdAt"` // unix seconds
	// State is the state shown when no chat of the task is open (after a
	// restart): finished or failed, or interrupted while a turn runs.
	State string `json:"state,omitempty"`
	Error string `json:"error,omitempty"`
	// Session is the agent's id of the task's latest chat, and Engine the
	// program it ran on: Open resumes that conversation when no chat of the
	// task is open. Empty before the first chat, and in older state files.
	Session string `json:"session,omitempty"`
	Engine  string `json:"engine,omitempty"`
	// PullRequest is the URL of the pull request created for the branch.
	PullRequest string `json:"pullRequest,omitempty"`
	// Group links the tasks started together from one description (the same
	// base commit, one per agent or attempt) so they can be compared. Empty
	// for a task on its own, and in state files written before groups.
	Group string `json:"group,omitempty"`
	// Queued: the branch and worktree exist, but the chat has not started and
	// the description was not sent, because too many tasks were working.
	Queued bool `json:"queued,omitempty"`
	// Joint links the tasks, one per repository, that one agent works on in
	// one chat (an id from NewID; joint.go). Empty for a task with a chat of
	// its own, and in state files written before joint groups.
	Joint string `json:"joint,omitempty"`
	// Lead marks the task of a joint group whose worktree the chat runs in;
	// the other tasks' worktrees are its additional folders.
	Lead bool `json:"lead,omitempty"`
	// Origin says which feature made the task and for what (an opaque string
	// of that feature, at most MaxOrigin bytes; the Projects feature names the
	// project and its item). When the task's chat starts, Flint asks the
	// features for context to put before Prompt (feature.Instance.TaskContext).
	// Empty for a task the user made, and in state files written before it.
	// Set only by Go, never taken from the UI.
	Origin string `json:"origin,omitempty"`
	// Sandboxed marks a task whose worktree a confined agent has worked in
	// (docs/design/agent-sandbox.md), and GitCommon is the repository's
	// common git folder then: Flint checks the worktree's links to it before
	// it runs git there (git.Guard). Set only by Go.
	Sandboxed bool   `json:"sandboxed,omitempty"`
	GitCommon string `json:"gitCommon,omitempty"`
	// Port is the first of the PortCount ports that are the task's own for as
	// long as it exists (ports.go). 0 in state files written before them, and
	// when none were free.
	Port int `json:"port,omitempty"`
	// Preparation is where the task stands with the repository's command that
	// prepares a worktree (tasks_prepare.go); nil when there is none.
	Preparation *Preparation `json:"preparation,omitempty"`
	// ExpectedPaths are globs (relative to the worktree, a profile scope's
	// syntax: CheckExpected) of where the user expects the agent to work.
	// A review aid only: the task's changes outside them are marked in its
	// change list, but the agent's edits are not checked against them (a
	// defined agent's profile scope is what gates edits). Empty for none,
	// and in state files written before them.
	ExpectedPaths []string `json:"expectedPaths,omitempty"`
	// Reviewed are the user's "reviewed" marks on the task's changed files:
	// per path (relative to the worktree), the identity of the content that
	// was marked (a blob hash, or a marker for a deleted file: the caller's
	// to compute and compare). A mark is the user's own statement that they
	// read the change: set only by the user's direct action in the window or
	// a human decision on the command line, never by an agent. A mark whose
	// file changed since no longer counts and is dropped. Empty for none, and
	// in state files written before marks; removed with the task.
	Reviewed map[string]string `json:"reviewed,omitempty"`
	// CIRepair is the loop that repairs the pull request's CI, or how it
	// ended; nil when the user never switched it on, or cleared it.
	CIRepair *CIRepair `json:"ciRepair,omitempty"`
}

// Preparation is the repository's command that prepares the task's worktree
// before its agent starts: a run configuration with preparesWorktree.
type Preparation struct {
	State string `json:"state"`
	// Error is why it failed, and Output the end of what it printed then
	// (redacted, bounded by the caller).
	Error  string `json:"error,omitempty"`
	Output string `json:"output,omitempty"`
}

// The states of a Preparation.
const (
	// PrepareAsks: the user has not allowed the command, so it does not run.
	PrepareAsks = "asks"
	// PreparePending: it runs before the task's first chat starts.
	PreparePending = "pending"
	PrepareDone    = "done"
	PrepareFailed  = "failed"
)

// MaxOrigin bounds Task.Origin (bytes).
const MaxOrigin = 8 << 10

// Store holds the tasks per repository, keyed by the repository's common git
// dir (shared by all its worktrees). Methods never change the receiver:
// they return a new Store, so a failed save leaves the old one in place.
type Store map[string][]Task

// NewID returns a random task id.
func NewID() string {
	b := make([]byte, idBytes)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	return hex.EncodeToString(b)
}

// ValidID reports an id NewID could have made (ids come back from the UI).
func ValidID(id string) bool {
	if len(id) != idHexLength {
		return false
	}
	for _, r := range id {
		if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f') {
			return false
		}
	}
	return true
}

// List returns repo's tasks, oldest first.
func (s Store) List(repo string) []Task {
	return slices.Clone(s[repo])
}

// Find returns the task with id and its repository.
func (s Store) Find(id string) (repo string, task Task, ok bool) {
	for r, tasks := range s {
		if i := slices.IndexFunc(tasks, func(t Task) bool { return t.ID == id }); i >= 0 {
			return r, tasks[i], true
		}
	}
	return "", Task{}, false
}

// Group returns the tasks linked by group (an id from NewID), oldest first.
func (s Store) Group(group string) []Task {
	if group == "" {
		return nil
	}
	for _, tasks := range s {
		var out []Task
		for _, t := range tasks {
			if t.Group == group {
				out = append(out, t)
			}
		}
		if len(out) > 0 {
			return out // a group never spans repositories
		}
	}
	return nil
}

// ByWorktree returns the id of the task whose worktree is path, "" for none.
func (s Store) ByWorktree(path string) string {
	for _, tasks := range s {
		for _, t := range tasks {
			if t.Worktree == path || pathcmp.Same(t.Worktree, path) {
				return t.ID
			}
		}
	}
	return ""
}

// Add appends a task to repo.
func (s Store) Add(repo string, t Task) (Store, error) {
	if _, _, dup := s.Find(t.ID); dup {
		return nil, errors.New(errDuplicate)
	}
	if len(s[repo]) >= MaxPerRepo {
		return nil, fmt.Errorf("this repository already has %d tasks: remove finished ones first", MaxPerRepo)
	}
	if _, known := s[repo]; !known && len(s) >= maxRepos {
		return nil, fmt.Errorf("tasks are kept for at most %d repositories: remove tasks of another one first", maxRepos)
	}
	out := maps.Clone(s)
	if out == nil {
		out = Store{}
	}
	out[repo] = append(slices.Clone(s[repo]), t)
	return out, nil
}

// Update replaces the task with id by fn's result (no-op when it is unknown).
func (s Store) Update(id string, fn func(Task) Task) Store {
	repo, _, ok := s.Find(id)
	if !ok {
		return s
	}
	out := maps.Clone(s)
	tasks := slices.Clone(s[repo])
	for i := range tasks {
		if tasks[i].ID == id {
			tasks[i] = fn(tasks[i])
		}
	}
	out[repo] = tasks
	return out
}

// Remove drops the task with id; a repository left without tasks goes too.
func (s Store) Remove(id string) Store {
	repo, _, ok := s.Find(id)
	if !ok {
		return s
	}
	out := maps.Clone(s)
	tasks := slices.DeleteFunc(slices.Clone(s[repo]), func(t Task) bool { return t.ID == id })
	if len(tasks) == 0 {
		delete(out, repo)
	} else {
		out[repo] = tasks
	}
	return out
}

// SetReviewed replaces the reviewed marks of the task with id by a copy of
// marks (none: nil, so state.json leaves the field out).
func (s Store) SetReviewed(id string, marks map[string]string) Store {
	var m map[string]string
	if len(marks) > 0 {
		m = maps.Clone(marks)
	}
	return s.Update(id, func(t Task) Task { t.Reviewed = m; return t })
}

// SetCIRepair replaces the repair loop of the task with id by next (nil:
// none), when it still is was; ok is false when the task is gone or its loop
// changed meanwhile (the user stopped it).
func (s Store) SetCIRepair(id string, was, next *CIRepair) (out Store, ok bool) {
	_, t, found := s.Find(id)
	if !found || (t.CIRepair == nil) != (was == nil) || was != nil && *t.CIRepair != *was {
		return s, false
	}
	if next != nil {
		c := *next
		next = &c
	}
	return s.Update(id, func(t Task) Task { t.CIRepair = next; return t }), true
}
