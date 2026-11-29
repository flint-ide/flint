package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	as "flint/internal/agentsession"
	"flint/internal/extensions/sandbox"
	"flint/internal/git"
	"flint/internal/mcptools"
)

// A reviewer chat (a workflow's review step) runs no commands: it reads git
// through the review tools of Flint's MCP server (mcptools.ReviewTools),
// which Flint runs itself with a hardened git (git.ReviewRepo). They are
// offered to reviewer chats only (reviewToolFilter), and run only in the
// worktree of an agent task whose links to its repository are still the ones
// git made (reviewRepo): the agent under review may have rewritten the
// worktree's .git file to lead git to a repository of its own.

// errNoReviewTask answers a review tool's call outside an agent task's
// worktree.
var errNoReviewTask = errors.New("the review tools work only in the worktree of an agent task")

// reviewRepo is the mcptools.ReviewLocator: where git runs for the reviewer
// chat working in root.
func (a *App) reviewRepo(ctx context.Context, root string) (git.ReviewRepo, error) {
	root = cleanFolder(root)
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			if t.Worktree == "" || cleanFolder(t.Worktree) != root {
				continue
			}
			common, err := taskGitCommon(ctx, t.GitCommon, t.Checkout)
			if err != nil {
				return git.ReviewRepo{}, err
			}
			return verifiedReviewRepo(root, common)
		}
	}
	return git.ReviewRepo{}, errNoReviewTask
}

// taskGitCommon is the git common folder of a task's repository: the one
// Flint recorded when the task started (sandboxed tasks), else the one of
// its main checkout, which the agent did not choose.
func taskGitCommon(ctx context.Context, recorded, checkout string) (string, error) {
	if recorded != "" {
		return realPath(recorded), nil
	}
	if checkout == "" {
		return "", errors.New("the task's repository is not known")
	}
	if info, err := os.Lstat(filepath.Join(checkout, ".git")); err == nil && info.IsDir() {
		return realPath(filepath.Join(checkout, ".git")), nil
	}
	repo, err := git.Open(ctx, checkout)
	if err != nil {
		return "", fmt.Errorf("the task's repository: %w", err)
	}
	return realPath(repo.CommonDir), nil
}

// verifiedReviewRepo checks how the worktree finds its repository and
// returns the locations git is then pointed at. A linked worktree's .git
// file must lead into <common>/worktrees and back (sandbox.GitLinks); a
// main checkout's .git must be the common folder itself.
func verifiedReviewRepo(worktree, common string) (git.ReviewRepo, error) {
	dotGit := filepath.Join(worktree, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return git.ReviewRepo{}, fmt.Errorf("the worktree has no .git: %w", err)
	}
	if info.IsDir() {
		if realPath(dotGit) != common {
			return git.ReviewRepo{}, fmt.Errorf("%s is not the task's repository: Flint runs no git for a review there", dotGit)
		}
		return git.ReviewRepo{WorkTree: worktree, GitDir: common, CommonDir: common}, nil
	}
	if err := sandbox.GitLinks(worktree, common); err != nil {
		return git.ReviewRepo{}, fmt.Errorf("the worktree's link to its repository was changed (%v): Flint runs no git for a review there", err)
	}
	data, err := os.ReadFile(dotGit)
	if err != nil {
		return git.ReviewRepo{}, err
	}
	target, _ := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	name := filepath.Base(filepath.Clean(target))
	if name == "." || name == ".." || name == string(filepath.Separator) {
		return git.ReviewRepo{}, fmt.Errorf("%s names no worktree folder", dotGit)
	}
	return git.ReviewRepo{WorkTree: worktree, GitDir: filepath.Join(common, "worktrees", name), CommonDir: common}, nil
}

// mcpToolFilter is the token filter of a chat's MCP server: a reviewer chat
// is offered the tools of its ReviewerProfile (the review tools and the
// Flint tools that read which its own profile allows), every other chat
// those its profile allows (nil: all) except the review tools. ok is false
// when the chat gets no server.
func mcpToolFilter(ctx context.Context) (allow func(string) bool, ok bool) {
	p, hasProfile := as.ProfileFrom(ctx)
	if as.Reviewer(ctx) {
		return as.ReviewerProfile(p).AllowsFlintTool, true
	}
	if hasProfile && p.NoFlintTools {
		return nil, false
	}
	var base func(string) bool
	if hasProfile && p.FlintTools != nil {
		base = p.AllowsFlintTool
	}
	return func(name string) bool {
		if slices.Contains(mcptools.ReviewNames, name) {
			return false
		}
		return base == nil || base(name)
	}, true
}
