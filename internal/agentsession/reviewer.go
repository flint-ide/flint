package agentsession

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"flint/internal/redact"
)

// A reviewer chat reviews code another agent wrote in its folder (a
// workflow's review step). That folder's project settings, hooks and
// instruction files were written by the agent under review, so a reviewer
// chat is started without them where the engine has a switch for it (the
// drivers read Reviewer), runs under ReviewerProfile, and Flint answers its
// permission requests itself with a fixed read-only policy (reviewerDecide):
// reads inside the folder and Flint's review tools (which run a hardened git
// for it) are allowed once, everything else, every command included, is
// refused with a reason, so a review needs nobody at the screen (docs/design/unattended-runs.md). WithReviewerAsks brings back the
// old behaviour, where the user answers every request.
// Like WithFolders, the marks travel in the context of Start, decided by
// Flint, never by the UI or an agent.

type reviewerKey struct{}

type reviewerAsksKey struct{}

// WithReviewer returns ctx marking the chat started with it as a reviewer.
func WithReviewer(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewerKey{}, true)
}

// Reviewer reports whether ctx marks a reviewer chat (WithReviewer).
func Reviewer(ctx context.Context) bool {
	v, _ := ctx.Value(reviewerKey{}).(bool)
	return v
}

// WithReviewerAsks returns ctx marking a reviewer chat whose every request
// the user answers instead of the reviewer policy (the setting
// workflows.reviewerAsks).
func WithReviewerAsks(ctx context.Context) context.Context {
	return context.WithValue(ctx, reviewerAsksKey{}, true)
}

// ReviewerAsks reports whether ctx carries WithReviewerAsks.
func ReviewerAsks(ctx context.Context) bool {
	v, _ := ctx.Value(reviewerAsksKey{}).(bool)
	return v
}

// UnaskedCommander is implemented by a driver whose engine runs some
// commands without asking anyone, so Flint never sees them: Codex runs the
// commands it considers read-only (git status, diff, log, show, cat, rg …)
// even under the "untrusted" approval policy, and has no verified switch
// that takes its shell away. A repository's git configuration can make such
// a git diff run a program of the agent under review, and the command can
// read files outside the worktree and print them into the review. A
// reviewer chat therefore does not start on such a driver unless the user
// accepted that risk (WithUnaskedReviewer, the setting
// workflows.codexReview).
type UnaskedCommander interface {
	RunsCommandsUnasked() bool
}

type unaskedReviewerKey struct{}

// WithUnaskedReviewer returns ctx allowing a reviewer chat on a driver that
// runs commands unasked (UnaskedCommander): the user opted in.
func WithUnaskedReviewer(ctx context.Context) context.Context {
	return context.WithValue(ctx, unaskedReviewerKey{}, true)
}

// UnaskedReviewer reports whether ctx carries WithUnaskedReviewer.
func UnaskedReviewer(ctx context.Context) bool {
	v, _ := ctx.Value(unaskedReviewerKey{}).(bool)
	return v
}

// ReviewerEngineError refuses a reviewer chat on an engine that runs
// commands Flint never sees (UnaskedCommander).
type ReviewerEngineError struct {
	// Agent is the agent the chat was to start as ("codex", a defined
	// agent's name).
	Agent string
}

// Error implements error.
func (e *ReviewerEngineError) Error() string {
	return fmt.Sprintf("a review step does not run on %s: Codex runs the commands it considers read-only "+
		"(git diff, git log, cat …) without asking, so Flint cannot stop the repository's git configuration from running a program "+
		"for the reviewer or the reviewer from reading files outside the worktree. "+
		"Choose Claude Code or an ACP agent for review steps, or set workflows.codexReview to \"allow\" "+
		"(Settings ▸ Workflows) to accept that risk", e.Agent)
}

// checkReviewerDriver refuses a reviewer chat (reviewer) on d when d runs
// commands unasked and ctx does not allow it.
func checkReviewerDriver(ctx context.Context, reviewer bool, agent string, d Driver) error {
	if !reviewer || UnaskedReviewer(ctx) {
		return nil
	}
	if u, ok := d.(UnaskedCommander); ok && u.RunsCommandsUnasked() {
		return &ReviewerEngineError{Agent: agent}
	}
	return nil
}

// ReviewerProfile is the profile a reviewer chat runs under: p (the chat's
// own, zero for none) narrowed to reading, with no approval Flint makes by
// policy, the Flint tools that read that p allows, and always the review
// tools (MCPReviewTools), through which Flint runs git for it. A reviewer
// runs no command: a repository's git configuration can make even git diff
// run a program of the agent under review. The engine is started with it
// too (no edit, command or web tools, its own approvals kept), so what the
// engine runs by itself and what Flint decides agree.
func ReviewerProfile(p Profile) Profile {
	out := p
	if out.Agent == "" {
		out.Agent = "reviewer"
	}
	out.Tools = []string{ToolSetRead}
	out.AutoApprove, out.ApproveNone = nil, true
	out.Scope, out.OutsideScope = nil, ""
	out.FlintTools = slices.Clone(MCPReviewTools)
	for _, t := range MCPReadTools {
		if p.AllowsFlintTool(t) {
			out.FlintTools = append(out.FlintTools, t)
		}
	}
	out.NoFlintTools = false
	return out
}

// ReviewerDenyRules are Claude Code permission rules a reviewer chat gets
// besides the secret-file rules of headless runs: its own reads inside its
// folder never ask Flint, so they keep it out of .git.
var ReviewerDenyRules = []string{"Read(**/.git/**)", "Read(**/.git)"}

// reviewerRefusal prefixes the reasons a reviewer chat sees.
const reviewerRefusal = "refused (review step): "

// reviewerNoCommands is why a reviewer's command is refused.
var reviewerNoCommands = "a reviewer runs no commands (not even git: a repository's configuration can make git run a program). " +
	"Read git through Flint's tools instead: mcp__flint__" + strings.Join(MCPReviewTools, ", mcp__flint__") +
	"; read files with your read and search tools"

// reviewerDecide is the reviewer policy for one request of a chat in cwd:
// allow is true when Flint allows it once, otherwise reason says why it is
// refused. It runs nothing.
func reviewerDecide(req PermissionRequest, cwd string) (allow bool, reason string) {
	tc := req.ToolCall
	if len(tc.Grants) > 0 {
		return false, "a reviewer may not widen its sandbox"
	}
	if req.FlintTool != "" && !slices.Contains(MCPReadTools, req.FlintTool) && !slices.Contains(MCPReviewTools, req.FlintTool) {
		return false, "a reviewer may only use Flint's tools that read (" + strings.Join(append(slices.Clone(MCPReviewTools), MCPReadTools...), ", ") + ")"
	}
	switch tc.Kind {
	case ToolRead, ToolSearch:
		if len(tc.Paths) == 0 {
			return false, "say which file or folder to read"
		}
		for _, p := range tc.Paths {
			if why := reviewerReadRefusal(p, cwd); why != "" {
				return false, why
			}
		}
		return true, ""
	case ToolExecute:
		return false, reviewerNoCommands
	case ToolEdit, ToolMove, ToolDelete:
		return false, "a reviewer does not change files"
	case ToolFetch:
		return false, "a reviewer does not fetch anything"
	}
	return false, "a reviewer may only read files in its folder and read git through Flint's review tools (" + strings.Join(MCPReviewTools, ", ") + ")"
}

// reviewerReadRefusal says why a reviewer may not read path (absolute, or
// relative to cwd), or "" when it may: it must stay inside cwd (links
// resolved), outside every .git, and not be a secret file.
func reviewerReadRefusal(path, cwd string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(cwd, path)
	}
	if !Inside(path, cwd) {
		return "a reviewer reads only inside its own folder"
	}
	if inGitDir(path, cwd) {
		return "a reviewer does not read git's own files (use git log, show or diff)"
	}
	if redact.SecretFile(path) || redact.SecretFile(Resolve(path)) {
		return "a reviewer does not read secret files"
	}
	return ""
}

// inGitDir reports whether path lies in or names a .git folder or file
// below cwd, at any depth and in any letter case, as given or with its
// links resolved.
func inGitDir(path, cwd string) bool {
	for _, pair := range [][2]string{{filepath.Clean(cwd), filepath.Clean(path)}, {Resolve(cwd), Resolve(path)}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err != nil {
			return true
		}
		for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
			if strings.EqualFold(part, ".git") {
				return true
			}
		}
	}
	return false
}

// Refuser is a driver that can refuse a permission request with a reason
// the agent reads (Claude Code's deny message), so a reviewer learns what
// it may do. The manager prefers it to a plain reject option.
type Refuser interface {
	Refuse(sessionID, requestID, reason string) error
}
