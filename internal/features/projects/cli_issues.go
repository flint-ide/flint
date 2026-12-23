package projects

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"flint/internal/cli"
	"flint/internal/settings"
)

// issueCommands are `flint project issues`, `import-issues`,
// `refresh-issues`, `use-issue-title`, `watch-issues` and `report`: what Import
// Issues…, Refresh from Issues, Use Issue Title and Report to Issue… do, through the
// same functions. An agent outside Flint may import and refresh only with
// "Add project items" on and the user's yes to that call; report and
// watch-issues are refused to every agent.
func (a *API) issueCommands(projectFlag cli.Flag, projectArg []cli.Arg, itemArg cli.Arg) []cli.Command {
	addOn := func(mcp settings.MCPServer) bool { return mcp.Actions.Projects }
	return []cli.Command{
		{
			Path: "project issues", Summary: "Preview the issues of one of the project's repositories", Kind: cli.Reads, Args: projectArg,
			Flags: []cli.Flag{
				{Name: "repo", Value: "<name>", Usage: "the project's repository (its name in flint-project.json)", Required: true, Max: 256},
				{Name: "state", Value: "<open|closed|all>", Usage: "default: open", Max: 16},
				{Name: "label", Value: "<label,…>", Usage: "issues with all of these labels", Max: 2048},
				{Name: "milestone", Value: "<title>", Usage: "issues of this milestone", Max: 256},
				{Name: "assignee", Value: "<login|none>", Usage: "issues assigned to this login, or to nobody", Max: 64},
				{Name: "search", Value: "<text>", Usage: "free text, in GitHub's search syntax", Max: 1024},
			},
			Help: "One search on GitHub with the signed-in account; at most projectIssues.maxResults issues.\n" +
				"GitHub's search index lags a little: an issue opened a moment ago may be missing.",
			Run: a.cliIssues,
		},
		{
			Path: "project import-issues", Summary: "Make items from issues of one of the project's repositories", Kind: cli.Acts,
			Args:  []cli.Arg{{Name: "number,…", Max: 2048}},
			Flags: []cli.Flag{{Name: "repo", Value: "<name>", Usage: "the project's repository", Required: true, Max: 256}, projectFlag},
			Help: "Each issue becomes an item linked to it (issue: owner/repo#123); an issue already linked is skipped.\n" +
				"Flint reads each issue again and writes its title, text and labels made plain.",
			Agents:     cli.AgentAsks,
			AgentCheck: a.agentProjectWith(flagRef, addOn, errAgentAddOff),
			Run:        a.cliImportIssues,
		},
		{
			Path: "project refresh-issues", Summary: "Update linked items from their issues (title, closed state)", Kind: cli.Acts, Args: projectArg,
			Help: "Writes only what you did not change, and moves a status only from todo to done; every other\n" +
				"difference is printed, never applied.",
			Agents:     cli.AgentAsks,
			AgentCheck: a.agentProjectWith(argRef, addOn, errAgentAddOff),
			Run:        a.cliRefreshIssues,
		},
		{
			Path: "project use-issue-title", Summary: "Give an item its issue's title (after a conflict)", Kind: cli.Acts,
			Args: []cli.Arg{itemArg}, Flags: []cli.Flag{projectFlag},
			Agents: cli.AgentAsks, AgentCheck: a.agentProjectWith(flagRef, addOn, errAgentAddOff),
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				real, err := a.cliProject(c, c.String("project"))
				if err != nil {
					return cli.Result{}, err
				}
				v, err := a.TakeIssueTitle(real, c.Arg(0))
				if err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: fmt.Sprintf("%s: %s", v.ID, v.Title), JSON: v}, nil
			},
		},
		{
			Path: "project watch-issues", Summary: "Propose items from the open issues with a label", Kind: cli.Acts, Args: projectArg,
			Flags: []cli.Flag{
				{Name: "repo", Value: "<name>", Usage: "the project's repository (its name in flint-project.json)", Max: 256},
				{Name: "label", Value: "<label>", Usage: "the one label of that repository to look for", Max: 100},
				{Name: "off", Usage: "stop looking for that repository's label"},
			},
			Help: "Every open issue with the label becomes one item in todo, now and every projectIssues.watchMinutes while\n" +
				"Flint runs and the project is open. No agent starts by itself. Without --label and --off it prints what\n" +
				"Flint looks for. Agents cannot run it.",
			Run: a.cliWatchIssues,
		},
		{
			Path: "project report", Summary: "Comment on an item's issue with its finished work, and optionally close it", Kind: cli.Acts,
			Args: []cli.Arg{itemArg}, Flags: []cli.Flag{projectFlag},
			Help: "Only with Settings ▸ Projects ▸ \"Offer to report finished work on linked issues\" on. Flint shows the issue\n" +
				"and the exact comment in its own dialog first; the command waits for your answer. Agents cannot run it.",
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				real, err := a.cliProject(c, c.String("project"))
				if err != nil {
					return cli.Result{}, err
				}
				r, err := a.ReportToIssue(real, c.Arg(0))
				if err != nil {
					return cli.Result{}, err
				}
				res := cli.Result{JSON: r}
				switch {
				case r.Cancelled:
					res.Text, res.Exit = "Cancelled: nothing was sent", cli.ExitFailed
				case r.Closed:
					res.Text = "Commented on the issue and closed it"
				default:
					res.Text = "Commented on the issue"
				}
				if r.Warning != "" {
					res.Note = "Warning: " + r.Warning
				}
				return res, nil
			},
		},
	}
}

func (a *API) cliWatchIssues(_ context.Context, c *cli.Call) (cli.Result, error) {
	real, err := a.cliProject(c, c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	repo, label, off := c.String("repo"), c.String("label"), c.Bool("off")
	views := a.watchViews(real)
	switch {
	case label != "" && off:
		return cli.Result{}, cli.Usagef("use --label or --off, not both")
	case (label != "" || off) && repo == "":
		return cli.Result{}, cli.Usagef("--repo is missing: a label belongs to one repository of the project")
	case label != "" || off:
		if views, err = a.WatchIssues(real, repo, label); err != nil {
			return cli.Result{}, err
		}
	}
	rows := make([][]string, len(views))
	for i, v := range views {
		rows[i] = []string{v.Repo, v.Label, v.Checked, cli.Cut(v.Problem, 100)}
	}
	text := cli.Table([]string{"REPO", "LABEL", "CHECKED", "PROBLEM"}, rows)
	if len(views) == 0 {
		text = "Flint proposes no issues of this project.\n"
	}
	return cli.Result{Text: text, JSON: views}, nil
}

func linkedCount(items []ItemView) int {
	n := 0
	for _, it := range items {
		if it.Issue != nil {
			n++
		}
	}
	return n
}

func (a *API) cliIssues(_ context.Context, c *cli.Call) (cli.Result, error) {
	real, err := a.cliProject(c, c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	p, err := a.PreviewIssues(real, IssueQuery{
		Repo: c.String("repo"), State: c.String("state"), Labels: c.List("label"),
		Milestone: c.String("milestone"), Assignee: c.String("assignee"), Search: c.String("search"),
	})
	if err != nil {
		return cli.Result{}, err
	}
	rows := make([][]string, len(p.Issues))
	for i, is := range p.Issues {
		note := ""
		if is.ImportedAs != "" {
			note = "imported as " + is.ImportedAs
		}
		rows[i] = []string{"#" + strconv.Itoa(is.Number), is.State, cli.Cut(is.Title, 60), cli.Cut(strings.Join(is.Labels, ", "), 40), note}
	}
	text := cli.Table([]string{"ISSUE", "STATE", "TITLE", "LABELS", "NOTES"}, rows)
	if len(p.Issues) == 0 {
		text = "No issues match.\n"
	}
	res := cli.Result{Text: text, JSON: p}
	if p.More != "" {
		res.Note = p.More
	}
	return res, nil
}

func (a *API) cliImportIssues(_ context.Context, c *cli.Call) (cli.Result, error) {
	real, err := a.cliProject(c, c.String("project"))
	if err != nil {
		return cli.Result{}, err
	}
	var numbers []int
	for f := range strings.SplitSeq(c.Arg(0), ",") {
		f = strings.TrimPrefix(strings.TrimSpace(f), "#")
		if f == "" {
			continue
		}
		n, err := strconv.Atoi(f)
		if err != nil {
			return cli.Result{}, cli.Usagef("%q is not an issue number", f)
		}
		numbers = append(numbers, n)
	}
	r, err := a.ImportIssues(real, c.String("repo"), numbers)
	if err != nil {
		return cli.Result{}, err
	}
	var b strings.Builder
	for _, cr := range r.Created {
		fmt.Fprintf(&b, "created %s from %s: %s\n", cr.ID, cr.Ref, cr.Title)
	}
	for _, s := range r.Skipped {
		fmt.Fprintf(&b, "skipped %s: %s\n", s.Ref, s.Reason)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	res := cli.Result{Text: b.String(), JSON: r}
	if len(r.Created) == 0 {
		res.Exit = cli.ExitFailed
	}
	return res, nil
}

func (a *API) cliRefreshIssues(_ context.Context, c *cli.Call) (cli.Result, error) {
	real, err := a.cliProject(c, c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	r, err := a.RefreshIssues(real)
	if err != nil {
		return cli.Result{}, err
	}
	return cli.Result{Text: refreshText(r), JSON: r}, nil
}

// refreshText is a refresh's answer for people.
func refreshText(r RefreshResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Checked %d linked item(s): %d updated, %d conflict(s)\n", r.Checked, len(r.Updated), len(r.Conflicts))
	for _, u := range r.Updated {
		fmt.Fprintf(&b, "updated %s (%s): %s\n", u.ID, u.Ref, strings.Join(u.Changes, ", "))
	}
	for _, cf := range r.Conflicts {
		fmt.Fprintf(&b, "conflict %s (%s): the issue's title is now %q (flint project use-issue-title %s takes it)\n", cf.ID, cf.Ref, cf.IssueTitle, cf.ID)
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&b, "note: %s\n", n)
	}
	for _, e := range r.Errors {
		fmt.Fprintf(&b, "skipped %s: %s\n", e.ID, e.Reason)
	}
	return b.String()
}
