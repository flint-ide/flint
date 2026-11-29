package agentsession

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// A Profile is what a defined agent may do (docs/design/agent-profiles.md):
// the tools it has, which of its requests Flint answers by itself, where it
// may edit, the Flint MCP tools it gets and its limits. A profile only
// narrows: every decision intersects it with the user's global Policy and
// settings, so no profile can approve what the global policy asks about. The
// zero value narrows nothing.
type Profile struct {
	// Agent is the defined agent's name, for the reasons Flint gives.
	Agent string `json:"agent"`
	// Tools are the tools the agent has (ProfileTools); nil: all of them.
	// When set it always holds ToolSetRead.
	Tools []string `json:"tools,omitempty"`
	// AutoApprove lists the kinds of request Flint may answer by itself
	// (ProfileApprovals); nil: all three. ApproveNone: none, the user
	// answers every request.
	AutoApprove []string `json:"autoApprove,omitempty"`
	ApproveNone bool     `json:"approveNone,omitempty"`
	// Scope are globs (relative to the chat's folder) the agent may edit;
	// nil: anywhere the global policy allows.
	Scope []string `json:"scope,omitempty"`
	// OutsideScope is what happens to an edit outside Scope: OutsideAsk
	// ("" too) or OutsideRefuse.
	OutsideScope string `json:"outsideScope,omitempty"`
	// FlintTools are the tools of Flint's MCP server the agent's chats are
	// offered (of those switched on in Settings); nil: all. NoFlintTools: none.
	FlintTools   []string `json:"flintTools,omitempty"`
	NoFlintTools bool     `json:"noFlintTools,omitempty"`
	// MaxTurns bounds the turns of one chat; 0: no limit.
	MaxTurns int `json:"maxTurns,omitempty"`
	// DailyUSD and DailyTokens are the agent's own daily budget; 0: none.
	DailyUSD    float64 `json:"dailyUsd,omitempty"`
	DailyTokens int64   `json:"dailyTokens,omitempty"`
}

// Tool sets of a profile.
const (
	ToolSetRead     = "read"
	ToolSetEdit     = "edit"
	ToolSetCommands = "commands"
	ToolSetWeb      = "web"
)

// ProfileTools are the tool sets a profile names, in display order.
var ProfileTools = []string{ToolSetRead, ToolSetEdit, ToolSetCommands, ToolSetWeb}

// Approval kinds of a profile: "commands" stands for every request that is
// neither a read nor an edit.
const (
	ApproveReads    = "reads"
	ApproveEdits    = "edits"
	ApproveCommands = "commands"
)

// ProfileApprovals are the approval kinds a profile names, in display order.
var ProfileApprovals = []string{ApproveReads, ApproveEdits, ApproveCommands}

// What happens to an edit outside the scope.
const (
	OutsideAsk    = "ask"
	OutsideRefuse = "refuse"
)

// Scope limits: they protect Flint from a hostile repository's definition.
const (
	MaxScopeGlobs = 20
	MaxScopeGlob  = 200 // bytes
)

// IsZero reports a profile that narrows nothing and limits nothing (Agent
// does not count).
func (p Profile) IsZero() bool {
	return p.Tools == nil && p.AutoApprove == nil && !p.ApproveNone && p.Scope == nil && p.OutsideScope == "" &&
		p.FlintTools == nil && !p.NoFlintTools && p.MaxTurns == 0 && p.DailyUSD == 0 && p.DailyTokens == 0
}

// Has reports whether the agent has tool set t.
func (p Profile) Has(t string) bool {
	return t == ToolSetRead || p.Tools == nil || slices.Contains(p.Tools, t)
}

// approves reports whether the profile lets Flint answer requests of kind k
// by itself (when the global policy does too).
func (p Profile) approves(k string) bool {
	return !p.ApproveNone && (p.AutoApprove == nil || slices.Contains(p.AutoApprove, k))
}

// NarrowsApproval reports whether the profile lets Flint answer fewer
// requests than the global policy could, or keeps edits to a scope: the
// engine must then ask Flint before edits and commands it would otherwise
// run by itself.
func (p Profile) NarrowsApproval() bool {
	return p.ApproveNone || p.AutoApprove != nil || p.Scope != nil
}

// KeepsAsking reports whether the chat may not get standing grants ("always
// allow" answers): the profile narrows approvals, keeps edits to a scope or
// leaves tools out, and only answers given call by call keep it so.
func (p Profile) KeepsAsking() bool {
	return p.NarrowsApproval() || p.Tools != nil
}

// AllowsFlintTool reports whether a chat with this profile is offered the
// Flint MCP tool name (when the user switched it on).
func (p Profile) AllowsFlintTool(name string) bool {
	return !p.NoFlintTools && (p.FlintTools == nil || slices.Contains(p.FlintTools, name))
}

// Effective is the policy a profile leaves of the global one, per kind of
// request: Reads, Edits, and Others (commands, fetches, other tools).
type Effective struct {
	Reads, Edits, Others bool
}

// Narrow intersects the global policy with the profile. It is the one place
// the two are combined: each kind is automatic only when the global policy
// answers it and the profile lets it, and when the agent has the tools for
// it. It never grants what global does not.
func (p Profile) Narrow(global Policy) Effective {
	return Effective{
		Reads:  (global.AutoApproveAll || global.AutoApproveReads) && p.approves(ApproveReads),
		Edits:  (global.AutoApproveAll || global.AutoApproveEdits) && p.approves(ApproveEdits) && p.Has(ToolSetEdit),
		Others: global.AutoApproveAll && p.approves(ApproveCommands),
	}
}

// Decision is what Flint does with a permission request.
type Decision int

const (
	// DecideAsk: the user answers.
	DecideAsk Decision = iota
	// DecideAuto: Flint allows it.
	DecideAuto
	// DecideRefuse: Flint rejects it; nobody can allow it from the chat.
	DecideRefuse
)

// Decide answers one request of a chat in cwd (with its additional folders)
// under the profile and the global policy. reason says why a request is
// refused; it names only the agent, the kind of tool and the scope.
func (p Profile) Decide(tc ToolCall, cwd string, folders []string, global Policy) (Decision, string) {
	name := p.Agent
	if name == "" {
		name = "this agent"
	}
	for _, g := range tc.Grants {
		if !p.Has(g) {
			return DecideRefuse, name + " may not widen its sandbox with " + g
		}
	}
	edit := false
	switch tc.Kind {
	case ToolEdit, ToolMove, ToolDelete:
		edit = true
		if !p.Has(ToolSetEdit) {
			return DecideRefuse, name + " may not edit files"
		}
	case ToolExecute:
		if !p.Has(ToolSetCommands) {
			return DecideRefuse, name + " may not run commands"
		}
	case ToolFetch:
		if !p.Has(ToolSetWeb) {
			return DecideRefuse, name + " may not use the web"
		}
	}
	if edit && p.Scope != nil && !p.InScope(tc.Paths, cwd, folders) {
		if p.OutsideScope == OutsideRefuse {
			return DecideRefuse, fmt.Sprintf("edit outside %s's scope: %s", name, strings.Join(p.Scope, ", "))
		}
		return DecideAsk, ""
	}
	auto := p.decideKind(tc, p.Narrow(global), cwd, folders, global)
	if len(tc.Grants) > 0 {
		// Widening the sandbox for the session: only under "approve
		// everything" and a profile that narrows no approval.
		auto = global.AutoApproveAll && !p.NarrowsApproval()
	}
	if auto {
		return DecideAuto, ""
	}
	return DecideAsk, ""
}

// decideKind reports whether Flint answers a request of tc's kind by itself.
func (p Profile) decideKind(tc ToolCall, eff Effective, cwd string, folders []string, global Policy) bool {
	switch tc.Kind {
	case ToolRead, ToolSearch:
		return eff.Reads && (global.AutoApproveAll || allInside(tc.Paths, cwd, folders...))
	case ToolEdit, ToolMove, ToolDelete:
		// With a scope the protected folders ask even under "approve
		// everything": allInside leaves them out.
		return eff.Edits && (global.AutoApproveAll && p.Scope == nil || allInside(tc.Paths, cwd, folders...))
	}
	return eff.Others
}

// InScope reports whether paths is non-empty and every path (absolute, or
// relative to cwd), with its symbolic links resolved, lies in cwd or one of
// folders and matches a glob of the scope relative to that root. A path that
// can't be placed is outside: unknown means ask.
func (p Profile) InScope(paths []string, cwd string, folders []string) bool {
	if len(paths) == 0 || cwd == "" {
		return false
	}
	roots := append([]string{cwd}, folders...)
	for _, f := range paths {
		if !filepath.IsAbs(f) {
			f = filepath.Join(cwd, f)
		}
		real := Resolve(f)
		if !slices.ContainsFunc(roots, func(root string) bool {
			rel, err := filepath.Rel(Resolve(root), real)
			if err != nil || rel == "." || escapes(rel, filepath.Separator) || filepath.IsAbs(rel) {
				return false
			}
			return MatchScope(p.Scope, filepath.ToSlash(rel))
		}) {
			return false
		}
	}
	return true
}

// MatchScope reports whether rel (slash-separated, relative to a root)
// matches one of globs. A glob without "/" matches a name at any depth, as
// in .gitignore; a glob that matches a folder covers everything inside it.
func MatchScope(globs []string, rel string) bool {
	segs := strings.Split(rel, "/")
	if slices.Contains(segs, "..") {
		// Never a path inside the root, whatever "**" would match.
		return false
	}
	for _, g := range globs {
		pat := strings.Split(strings.TrimSuffix(g, "/"), "/")
		if len(pat) == 1 {
			pat = []string{"**", pat[0]}
		}
		for i := 1; i <= len(segs); i++ {
			if matchSegs(pat, segs[:i]) {
				return true
			}
		}
	}
	return false
}

// matchSegs matches path segments against glob segments; "**" stands for
// any number of segments, others match one segment (path.Match: * and ?;
// CheckScopeGlob refuses the classes and escapes it would also read).
func matchSegs(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if matchSegs(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], segs[0]); err != nil || !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// CheckScopeGlob validates one glob of a scope: relative, at most
// MaxScopeGlob bytes, no "." or ".." segment, no empty segment, and none of
// \ { } [ ] or control characters.
func CheckScopeGlob(g string) error {
	switch {
	case g == "":
		return fmt.Errorf("empty glob")
	case len(g) > MaxScopeGlob:
		return fmt.Errorf("glob longer than %d bytes", MaxScopeGlob)
	case strings.HasPrefix(g, "/"):
		return fmt.Errorf("glob %q: use a path relative to the folder", g)
	case strings.ContainsAny(g, `\{}[]`) || strings.ContainsFunc(g, unicode.IsControl):
		return fmt.Errorf("glob %q: \\ { } [ ] and control characters are not allowed", g)
	}
	for _, s := range strings.Split(strings.TrimSuffix(g, "/"), "/") {
		switch s {
		case "":
			return fmt.Errorf("glob %q has an empty folder name", g)
		case ".", "..":
			return fmt.Errorf("glob %q: %q is not allowed", g, s)
		}
	}
	return nil
}

// Profiled is a driver whose every session runs with a profile (a defined
// agent's engine driver). Manager keeps it with the session, decides the
// session's requests with it and passes it to the MCP provider (ProfileFrom).
type Profiled interface {
	Profile() Profile
}

type profileKey struct{}

// WithProfile returns ctx carrying p, for the MCPProvider of a session that
// starts with ctx. A zero profile: ctx as is.
func WithProfile(ctx context.Context, p Profile) context.Context {
	if p.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, profileKey{}, p)
}

// ProfileFrom returns the profile WithProfile stored in ctx; ok is false
// when there is none.
func ProfileFrom(ctx context.Context) (Profile, bool) {
	p, ok := ctx.Value(profileKey{}).(Profile)
	return p, ok
}
