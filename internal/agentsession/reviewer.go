package agentsession

import (
	"context"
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
// reads inside the folder and a few read-only git commands are allowed once,
// everything else is refused with a reason, so a review needs nobody at the
// screen (docs/design/unattended-runs.md). WithReviewerAsks brings back the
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

// ReviewerProfile is the profile a reviewer chat runs under: p (the chat's
// own, zero for none) narrowed to reading and commands, with no approval
// Flint makes by policy and only the Flint tools that read. The engine is
// started with it too (no edit or web tools, its own approvals kept), so
// what the engine runs by itself and what Flint decides agree.
func ReviewerProfile(p Profile) Profile {
	out := p
	if out.Agent == "" {
		out.Agent = "reviewer"
	}
	out.Tools = []string{ToolSetRead}
	if p.Has(ToolSetCommands) {
		out.Tools = append(out.Tools, ToolSetCommands)
	}
	out.AutoApprove, out.ApproveNone = nil, true
	out.Scope, out.OutsideScope = nil, ""
	if !p.NoFlintTools {
		out.FlintTools = nil
		for _, t := range MCPReadTools {
			if p.AllowsFlintTool(t) {
				out.FlintTools = append(out.FlintTools, t)
			}
		}
		out.NoFlintTools = len(out.FlintTools) == 0
		if out.NoFlintTools {
			out.FlintTools = nil
		}
	}
	return out
}

// ReviewerDenyRules are Claude Code permission rules a reviewer chat gets
// besides the secret-file rules of headless runs: its own reads inside its
// folder never ask Flint, so they keep it out of .git.
var ReviewerDenyRules = []string{"Read(**/.git/**)", "Read(**/.git)"}

// GitRisks is what the git configuration a reviewer's git command would
// run with can make git run (git.ReviewRisks).
type GitRisks struct {
	// Program names a configuration key (or GIT_EXTERNAL_DIFF) that runs a
	// program for diffs (an external diff or a text conversion); "" none.
	Program string
	// ShowSignature: log.showSignature is on (git log and show run GPG).
	ShowSignature bool
	// FSMonitor: core.fsmonitor names a program (git status runs it).
	FSMonitor bool
}

// ReviewGitRisks reads the git configuration of folder dir for a
// reviewer's git command; installed with Manager.SetReviewGit.
type ReviewGitRisks func(ctx context.Context, dir string) (GitRisks, error)

// reviewerRefusal prefixes the reasons a reviewer chat sees.
const reviewerRefusal = "refused (review step): "

// reviewerDecide is the reviewer policy for one request of a chat in cwd:
// allow is true when Flint allows it once, otherwise reason says why it is
// refused. risks reads git's configuration for a git command (nil: refuse
// every git command). It runs no program itself.
func reviewerDecide(ctx context.Context, req PermissionRequest, cwd string, risks ReviewGitRisks) (allow bool, reason string) {
	tc := req.ToolCall
	if len(tc.Grants) > 0 {
		return false, "a reviewer may not widen its sandbox"
	}
	if req.FlintTool != "" && !slices.Contains(MCPReadTools, req.FlintTool) {
		return false, "a reviewer may only use Flint's tools that read (" + strings.Join(MCPReadTools, ", ") + ")"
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
		if tc.Dir != "" && !Inside(tc.Dir, cwd) {
			return false, "a reviewer runs commands only in its own folder"
		}
		argv, err := ReviewGit(tc.Shell)
		if err != nil {
			return false, err.Error()
		}
		if risks == nil {
			return false, "could not read git's configuration"
		}
		r, err := risks(ctx, cwd)
		if err != nil {
			return false, "could not read git's configuration: " + err.Error()
		}
		if why := gitRiskRefusal(argv, r); why != "" {
			return false, why
		}
		return true, ""
	case ToolEdit, ToolMove, ToolDelete:
		return false, "a reviewer does not change files"
	case ToolFetch:
		return false, "a reviewer does not fetch anything"
	}
	return false, "a reviewer may only read files in its folder and run git diff, log, show, status and blame"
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

// gitRiskRefusal says why the git command argv may not run with the
// configuration risks r, or "" when it may.
func gitRiskRefusal(argv []string, r GitRisks) string {
	sub := ""
	for _, w := range argv[1:] {
		if !strings.HasPrefix(w, "-") {
			sub = w
			break
		}
	}
	has := func(flag string) bool { return slices.Contains(argv, flag) }
	switch sub {
	case "diff", "log", "show":
		if r.Program != "" && (!has("--no-ext-diff") || !has("--no-textconv")) {
			return "your git configuration runs a program for diffs (" + r.Program + "): add --no-ext-diff --no-textconv"
		}
	case "blame":
		if r.Program != "" && !has("--no-textconv") {
			return "your git configuration runs a program for diffs (" + r.Program + "): add --no-textconv"
		}
	case "status":
		if r.FSMonitor {
			return "your git configuration runs a file-system monitor (core.fsmonitor): git status is not allowed"
		}
	}
	if (sub == "log" || sub == "show") && r.ShowSignature && !has("--no-show-signature") {
		return "your git configuration shows signatures (log.showSignature): add --no-show-signature"
	}
	return ""
}

// Refuser is a driver that can refuse a permission request with a reason
// the agent reads (Claude Code's deny message), so a reviewer learns what
// it may do. The manager prefers it to a plain reject option.
type Refuser interface {
	Refuse(sessionID, requestID, reason string) error
}
