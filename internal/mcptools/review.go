package mcptools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"flint/internal/git"
	"flint/internal/mcpserver"
)

// The review tools are how a reviewer chat (a workflow's review step) reads
// git: Flint runs git itself, hardened (git.ReviewRepo), with typed
// arguments, instead of approving the reviewer's shell commands, which the
// repository's configuration could turn into running a program of the agent
// under review (docs/design/unattended-runs.md, "Review tools"). They are
// offered only to reviewer chats (the app's token filter), and only in a
// worktree whose links to its repository Flint verified (ReviewLocator).

// Review tool names (agents see them as mcp__flint__<name>).
const (
	ToolReviewStatus = "review_status"
	ToolReviewDiff   = "review_diff"
	ToolReviewLog    = "review_log"
	ToolReviewShow   = "review_show"
	ToolReviewBlame  = "review_blame"
)

// ReviewNames lists the review tools.
var ReviewNames = []string{ToolReviewStatus, ToolReviewDiff, ToolReviewLog, ToolReviewShow, ToolReviewBlame}

// ReviewLocator returns where git runs for the reviewer chat working in
// root, with the worktree's links to its repository verified, or why it
// may not run there.
type ReviewLocator func(ctx context.Context, root string) (git.ReviewRepo, error)

const (
	revDesc   = `A branch, tag, commit id or relative revision (HEAD~2, main^). No ranges, no rev:path.`
	pathsDesc = `Paths relative to the worktree (literal, no globs). Secret files (.env, keys, credentials) are refused.`
)

// ReviewTools returns the review tools, which run git where locate says.
func ReviewTools(locate ReviewLocator) []mcpserver.Tool {
	tool := func(name, title, desc, schema string, call func(context.Context, git.ReviewRepo, json.RawMessage) (string, error)) mcpserver.Tool {
		return mcpserver.Tool{
			Name: name, Title: title, Description: desc + " Flint runs git for you, read-only; patches of secret files are left out.",
			InputSchema: json.RawMessage(`{"type":"object","properties":{` + schema + `},"additionalProperties":false}`),
			Call: func(ctx context.Context, root string, args json.RawMessage) (string, error) {
				repo, err := locate(ctx, root)
				if err != nil {
					return "", err
				}
				return call(ctx, repo, args)
			},
		}
	}
	paths := `"paths":{"type":"array","maxItems":32,"items":{"type":"string"},"description":"` + pathsDesc + `"}`
	return []mcpserver.Tool{
		tool(ToolReviewStatus, "Review: git status",
			"The worktree's branch and its changed and untracked files (git status --porcelain --branch).", ``,
			func(ctx context.Context, r git.ReviewRepo, args json.RawMessage) (string, error) {
				var a struct{}
				if err := strictDecode(args, &a); err != nil {
					return "", err
				}
				return r.ReviewStatus(ctx)
			}),
		tool(ToolReviewDiff, "Review: git diff",
			"Changes as a patch (or a summary with stat). Without base: the uncommitted changes (staged: the staged ones). "+
				"With base: the worktree (or the index) against it; with base and head: between two commits; merge_base compares with the merge base of base, like base...head.",
			`"base":{"type":"string","description":"`+revDesc+`"},`+
				`"head":{"type":"string","description":"`+revDesc+` Needs base."},`+
				`"merge_base":{"type":"boolean"},"staged":{"type":"boolean"},"stat":{"type":"boolean"},`+
				fmt.Sprintf(`"context":{"type":"integer","minimum":0,"maximum":%d,"description":"Context lines (default 3)."},`, git.MaxReviewContext)+paths,
			func(ctx context.Context, r git.ReviewRepo, args json.RawMessage) (string, error) {
				var a struct {
					Base      string   `json:"base"`
					Head      string   `json:"head"`
					MergeBase bool     `json:"merge_base"`
					Staged    bool     `json:"staged"`
					Stat      bool     `json:"stat"`
					Context   *int     `json:"context"`
					Paths     []string `json:"paths"`
				}
				if err := strictDecode(args, &a); err != nil {
					return "", err
				}
				return r.ReviewDiff(ctx, git.ReviewDiffArgs{Base: a.Base, Head: a.Head, MergeBase: a.MergeBase, Staged: a.Staged, Stat: a.Stat, Context: a.Context, Paths: a.Paths})
			}),
		tool(ToolReviewLog, "Review: git log",
			"Commits with their messages, newest first: the history of head (default HEAD), or base..head (the commits of head that base lacks). "+
				"patch adds each commit's patch, stat its changed files.",
			`"base":{"type":"string","description":"`+revDesc+`"},"head":{"type":"string","description":"`+revDesc+`"},`+
				fmt.Sprintf(`"max":{"type":"integer","minimum":1,"maximum":%d,"description":"Most commits (default 30)."},`, git.MaxReviewLog)+
				`"patch":{"type":"boolean"},"stat":{"type":"boolean"},`+paths,
			func(ctx context.Context, r git.ReviewRepo, args json.RawMessage) (string, error) {
				var a struct {
					Base  string   `json:"base"`
					Head  string   `json:"head"`
					Max   int      `json:"max"`
					Patch bool     `json:"patch"`
					Stat  bool     `json:"stat"`
					Paths []string `json:"paths"`
				}
				if err := strictDecode(args, &a); err != nil {
					return "", err
				}
				return r.ReviewLog(ctx, git.ReviewLogArgs{Base: a.Base, Head: a.Head, Max: a.Max, Patch: a.Patch, Stat: a.Stat, Paths: a.Paths})
			}),
		tool(ToolReviewShow, "Review: git show",
			"A commit's message and patch (stat: its changed files), a tree's files, or with path the file as it is at rev.",
			`"rev":{"type":"string","description":"`+revDesc+` Default HEAD."},`+
				`"path":{"type":"string","description":"A file (or folder) relative to the worktree, shown at rev. Secret files are refused."},`+
				`"stat":{"type":"boolean"}`,
			func(ctx context.Context, r git.ReviewRepo, args json.RawMessage) (string, error) {
				var a struct {
					Rev  string `json:"rev"`
					Path string `json:"path"`
					Stat bool   `json:"stat"`
				}
				if err := strictDecode(args, &a); err != nil {
					return "", err
				}
				return r.ReviewShow(ctx, git.ReviewShowArgs{Rev: a.Rev, Path: a.Path, Stat: a.Stat})
			}),
		tool(ToolReviewBlame, "Review: git blame",
			"Who last changed each line of a file, optionally at a revision and for a range of lines.",
			`"path":{"type":"string","description":"A file relative to the worktree. Secret files are refused."},`+
				`"rev":{"type":"string","description":"`+revDesc+` Default: the worktree's file."},`+
				`"start":{"type":"integer","minimum":1},"end":{"type":"integer","minimum":1}`,
			func(ctx context.Context, r git.ReviewRepo, args json.RawMessage) (string, error) {
				var a struct {
					Path  string `json:"path"`
					Rev   string `json:"rev"`
					Start int    `json:"start"`
					End   int    `json:"end"`
				}
				if err := strictDecode(args, &a); err != nil {
					return "", err
				}
				return r.ReviewBlame(ctx, git.ReviewBlameArgs{Path: a.Path, Rev: a.Rev, Start: a.Start, End: a.End})
			}),
	}
}

// strictDecode reads a tool's arguments, refusing fields it does not know
// (a misspelt option is an error, not silently ignored).
func strictDecode(args json.RawMessage, v any) error {
	args = bytes.TrimSpace(args)
	if len(args) == 0 || string(args) == "null" {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("invalid arguments: %v", err)
	}
	if dec.More() {
		return fmt.Errorf("invalid arguments: more than one object")
	}
	return nil
}
