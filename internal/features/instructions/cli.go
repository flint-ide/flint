package instructions

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"flint/internal/cli"
	"flint/internal/instructions"
)

func (a *API) commands() []cli.Command {
	return []cli.Command{{
		Path: "file instructions", Summary: "Check that CLAUDE.md, AGENTS.md and other agent instructions still fit the code", Kind: cli.Reads,
		Args: []cli.Arg{{Name: "path", Optional: true, Max: 4096}},
		Help: "Lists the paths, links and make, task, npm and go commands they name that the repository doesn't have.\n" +
			"Without a path, every instruction file of the open folders is checked. Nothing is run or changed.\n" +
			"The exit status is 0 also when something is listed; use --json in a script.",
		Run: a.cliCheck,
	}}
}

func (a *API) cliCheck(ctx context.Context, c *cli.Call) (cli.Result, error) {
	var report Report
	if arg := c.Arg(0); arg != "" {
		f, err := a.checkPath(ctx, c.Path(arg))
		if err != nil {
			return cli.Result{}, err
		}
		report = Report{Files: []File{f}, Errors: []string{}}
	} else {
		report = a.checkAll(ctx)
		if len(report.Files) == 0 && len(report.Errors) > 0 {
			return cli.Result{}, errors.New(strings.Join(report.Errors, "\n"))
		}
	}
	return cli.Result{Text: reportText(report), JSON: report}, nil
}

// checkPath checks one file as it is on disk.
func (a *API) checkPath(ctx context.Context, path string) (File, error) {
	if !instructions.Is(filepath.ToSlash(path)) {
		return File{}, fmt.Errorf("%s is not a file with agent instructions Flint knows (CLAUDE.md, AGENTS.md, .claude/rules, .flint/agents)", path)
	}
	if !a.open(path) {
		return File{}, fmt.Errorf("%s is not inside an open folder", path)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	r, err := instructions.Open(ctx, filepath.Dir(path))
	if err != nil {
		return File{}, err
	}
	defer r.Close()
	rel, err := relative(r, path)
	if err != nil {
		return File{}, err
	}
	found, err := checkFile(ctx, r, rel)
	return File{Path: path, Findings: found}, err
}

func reportText(r Report) string {
	var rows [][]string
	for _, f := range r.Files {
		for _, x := range f.Findings {
			rows = append(rows, []string{f.Path + ":" + strconv.Itoa(x.Line), cli.Cut(x.Text, 60), x.Message})
		}
	}
	var out string
	switch {
	case len(r.Files) == 0:
		out = "No agent instructions in the open folders."
	case len(rows) == 0:
		out = fmt.Sprintf("Nothing missing in %s.", count(len(r.Files), "instruction file"))
	default:
		out = cli.Table([]string{"WHERE", "TEXT", "FINDING"}, rows)
	}
	for _, e := range r.Errors {
		out = strings.TrimSuffix(out, "\n") + "\nNot checked: " + e
	}
	return out
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}
