package agentblame

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"flint/internal/cli"
	"flint/internal/git"
	"flint/internal/pathcmp"
)

// commands are `flint file blame` and `flint file prompt`: the blame column
// with its agent details. The prompt has a command of its own because agents
// may run the ones that only read, and a prompt can hold what only the person
// who wrote it should see.
func (a *API) commands() []cli.Command {
	return []cli.Command{
		{
			Path: "file blame", Summary: "Show who last changed a file's lines, and which agent chat made the commit", Kind: cli.Reads,
			Args: []cli.Arg{{Name: "path", Max: 4096}, {Name: "line", Optional: true, Max: 12}},
			Help: "AGENT is filled in for commits Flint saw an agent make on this computer; an empty one can be anyone's.\n" +
				"\"same change\" marks a commit a rebase or a cherry-pick wrote again. Unsaved text in Flint is not read.",
			Run: a.cliBlame,
		},
		{
			Path: "file prompt", Summary: "Show the prompt an agent was answering when it committed a line", Kind: cli.Acts,
			Args: []cli.Arg{{Name: "path", Max: 4096}, {Name: "line", Max: 12}},
			Help: "Only a person in a terminal can see it: agents, and processes that did not come from a terminal, are refused.\n" +
				"Recognized secrets are left out, and a long prompt is cut.",
			Run: a.cliPrompt,
		},
	}
}

// BlamedLines are lines in a row with the same commit, for --json.
type BlamedLines struct {
	Line   int    `json:"line"`
	Count  int    `json:"count"`
	Commit string `json:"commit,omitempty"` // "" when not committed
	Author string `json:"author,omitempty"`
	Time   int64  `json:"time,omitempty"`
	// Origin is what Flint recorded, without the prompt.
	Origin *Origin `json:"origin,omitempty"`
}

// blame annotates the file on disk, only the given line when it isn't 0.
func (a *API) blame(ctx context.Context, path string, line int) ([]BlamedLines, error) {
	if !a.open(path) {
		return nil, fmt.Errorf("%s is not inside an open folder", path)
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	repo, err := git.Open(ctx, filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	rel, err := repo.Rel(path)
	if err != nil {
		return nil, err
	}
	b, err := repo.Blame(ctx, rel, nil)
	if err != nil {
		return nil, err
	}
	if b.Untracked {
		return nil, fmt.Errorf("%s is not in git yet", path)
	}
	lines := []BlamedLines{}
	var hashes []string
	for _, r := range b.Ranges {
		if line != 0 {
			if line < r.Line || line >= r.Line+r.Count {
				continue
			}
			r.Line, r.Count = line, 1
		}
		l := BlamedLines{Line: r.Line, Count: r.Count}
		if c := b.Commits[r.Commit]; !c.Uncommitted {
			l.Commit, l.Author, l.Time = c.Hash, c.Author, c.Time
			hashes = append(hashes, c.Hash)
		}
		lines = append(lines, l)
	}
	if line != 0 && len(lines) == 0 {
		return nil, fmt.Errorf("%s has no line %d", path, line)
	}
	origins, err := a.origins(ctx, repo, hashes)
	if err != nil {
		return nil, err
	}
	for i := range lines {
		if o, ok := origins.Commits[lines[i].Commit]; ok {
			lines[i].Origin = &o
		}
	}
	return lines, nil
}

func (a *API) open(path string) bool {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, root := range a.host.Roots() {
		if resolved, err := filepath.EvalSymlinks(root); err == nil && pathcmp.Within(resolved, real) {
			return true
		}
	}
	return false
}

func lineArg(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%q is not a line number", s)
	}
	return n, nil
}

func (a *API) cliBlame(ctx context.Context, c *cli.Call) (cli.Result, error) {
	n, err := lineArg(c.Arg(1))
	if err != nil {
		return cli.Result{}, err
	}
	lines, err := a.blame(ctx, c.Path(c.Arg(0)), n)
	if err != nil {
		return cli.Result{}, err
	}
	rows := make([][]string, len(lines))
	for i, l := range lines {
		if l.Origin != nil {
			l.Origin.Prompt = ""
		}
		span := strconv.Itoa(l.Line)
		if l.Count > 1 {
			span += "-" + strconv.Itoa(l.Line+l.Count-1)
		}
		if l.Commit == "" {
			rows[i] = []string{span, "", "", "Not committed", ""}
			continue
		}
		rows[i] = []string{span, l.Commit[:10], time.Unix(l.Time, 0).Format("2006-01-02"), cli.Cut(l.Author, 24), originText(l.Origin)}
	}
	return cli.Result{Text: cli.Table([]string{"LINES", "COMMIT", "DATE", "AUTHOR", "AGENT"}, rows), JSON: lines}, nil
}

// originText says in one line what originNote says in the window
// (frontend/src/features/agentblame/origin.ts).
func originText(o *Origin) string {
	if o == nil {
		return ""
	}
	parts := []string{o.Agent}
	if o.Title != "" {
		parts = append(parts, cli.Cut(o.Title, 60))
	}
	if o.Workflow != "" {
		parts = append(parts, o.Workflow+" / "+o.Step)
	}
	if o.Gate != "" {
		parts = append(parts, "approved "+time.Unix(o.ApprovedAt, 0).Format("2006-01-02 15:04"))
	}
	if o.Original != "" {
		parts = append(parts, "same change as "+o.Original[:10])
	}
	return strings.Join(parts, ", ")
}

func (a *API) cliPrompt(ctx context.Context, c *cli.Call) (cli.Result, error) {
	n, err := lineArg(c.Arg(1))
	if err != nil {
		return cli.Result{}, err
	}
	lines, err := a.blame(ctx, c.Path(c.Arg(0)), n)
	if err != nil {
		return cli.Result{}, err
	}
	o := lines[0].Origin
	if o == nil {
		return cli.Result{}, errors.New("Flint has no record of an agent committing this line")
	}
	if o.Prompt == "" {
		return cli.Result{}, fmt.Errorf("%s committed this line, but Flint has no prompt of that turn", o.Agent)
	}
	return cli.Result{Text: o.Prompt, JSON: o}, nil
}
