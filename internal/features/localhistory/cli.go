package localhistory

import (
	"context"
	"fmt"
	"time"

	"flint/internal/cli"
	"flint/internal/filehistory"
	"flint/internal/pathcmp"
)

// maxCause bounds a cause in the tables.
const maxCause = 60

// commands are `flint file …`: what the Local History tab does, through the
// same functions.
func (a *API) commands() []cli.Command {
	path := cli.Arg{Name: "path", Max: 4096}
	version := cli.Arg{Name: "version", Max: 64}
	return []cli.Command{
		{
			Path: "file history", Summary: "List the versions of a file in Flint's local history", Kind: cli.Reads,
			Args: []cli.Arg{path},
			Help: "The newest version is first. VERSION is what file show and file restore take. The file must be in a folder open in Flint.",
			Run:  a.cliHistory,
		},
		{
			Path: "file show", Summary: "Print a version of a file", Kind: cli.Reads,
			Args: []cli.Arg{path, version},
			Help: "The text goes to standard output without control characters; --json has it exactly as it was.",
			Run: func(_ context.Context, c *cli.Call) (cli.Result, error) {
				text, err := a.Text(c.Path(c.Arg(0)), c.Arg(1))
				if err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: text, JSON: map[string]string{"path": c.Path(c.Arg(0)), "version": c.Arg(1), "text": text}}, nil
			},
		},
		{
			Path: "file restore", Summary: "Write a version of a file back to disk, also of a deleted file", Kind: cli.Acts,
			Args: []cli.Arg{path, version},
			Help: "The text it replaces becomes a version first. An open tab without unsaved edits shows the restored text;\n" +
				"one with unsaved edits keeps them and says that the file changed on disk.",
			Agents: cli.AgentAsks, AgentCheck: a.agentRestore,
			Run: a.cliRestore,
		},
		{
			Path: "file deleted", Summary: "List the deleted files file restore can bring back", Kind: cli.Reads,
			Folder: true, Run: a.cliDeleted,
		},
		{
			Path: "file clear", Summary: "Delete the local history of every file", Kind: cli.Acts, Human: true,
			Help: "Flint asks you first in its own dialog. Your files are not touched.",
			Ask: func(context.Context, *cli.Call) (cli.Question, error) {
				return cli.Question{
					Title: "Clear local history?", Message: "Every earlier version Flint kept is deleted, in all folders. The files themselves are not touched.",
					OK: "Clear", Key: "clear",
				}, nil
			},
			Run: func(context.Context, *cli.Call) (cli.Result, error) {
				if err := a.Clear(); err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: "Cleared the local history", JSON: map[string]bool{"cleared": true}}, nil
			},
		},
	}
}

func (a *API) cliHistory(_ context.Context, c *cli.Call) (cli.Result, error) {
	h, err := a.Versions(c.Path(c.Arg(0)))
	if err != nil {
		return cli.Result{}, err
	}
	res := cli.Result{JSON: h}
	if len(h.Versions) == 0 {
		res.Text = "No versions of " + h.Path
		if !a.r.on() {
			res.Note = "Local history is switched off (Settings ▸ Local History)."
		}
		return res, nil
	}
	rows := make([][]string, len(h.Versions))
	for i, v := range h.Versions {
		size := "deleted"
		if !v.Deleted {
			size = fmt.Sprintf("%d B", v.Size)
		}
		rows[i] = []string{v.ID, when(v.Time), size, cli.Cut(causeText(v), maxCause)}
	}
	res.Text = cli.Table([]string{"VERSION", "TIME", "SIZE", "CHANGED BY"}, rows)
	return res, nil
}

func (a *API) cliDeleted(_ context.Context, c *cli.Call) (cli.Result, error) {
	files, err := a.Deleted(c.Folder)
	if err != nil {
		return cli.Result{}, err
	}
	if len(files) == 0 {
		return cli.Result{Text: "No deleted files in " + c.Folder, JSON: files}, nil
	}
	folder, err := a.inWorkspace(c.Folder)
	if err != nil {
		return cli.Result{}, err
	}
	rows := make([][]string, len(files))
	for i, f := range files {
		name, _ := pathcmp.Rel(folder, f.Path)
		rows[i] = []string{f.Version, when(f.Time), name, cli.Cut(causeText(filehistory.Version{Deleted: true, Cause: f.Cause}), maxCause)}
	}
	return cli.Result{Text: cli.Table([]string{"VERSION", "DELETED", "FILE", "BY"}, rows), JSON: files}, nil
}

func (a *API) cliRestore(_ context.Context, c *cli.Call) (cli.Result, error) {
	path, err := a.inWorkspace(c.Path(c.Arg(0)))
	if err != nil {
		return cli.Result{}, err
	}
	if err := a.restore(path, c.Arg(1)); err != nil {
		return cli.Result{}, err
	}
	return cli.Result{Text: "Restored " + path, JSON: map[string]string{"restored": path, "version": c.Arg(1)}}, nil
}

// agentRestore refuses an agent in a folder in Restricted Mode before Flint
// asks the user (cli.Command.AgentCheck).
func (a *API) agentRestore(_ context.Context, c *cli.Call) error {
	path, err := a.inWorkspace(c.Path(c.Arg(0)))
	if err != nil {
		return err
	}
	if !a.r.host.Trusted(path) {
		return fmt.Errorf("%s is in a folder in Restricted Mode in Flint: agents cannot restore files there", path)
	}
	return nil
}

func when(ms int64) string { return time.UnixMilli(ms).Format("2006-01-02 15:04:05") }

var youDid = map[string]string{
	filehistory.WhatSave: "saved", filehistory.WhatCreate: "created", filehistory.WhatRename: "renamed", filehistory.WhatReplace: "Replace in Files",
	filehistory.WhatRefactor: "refactoring", filehistory.WhatRollback: "rolled back", filehistory.WhatRestore: "restored",
	filehistory.WhatDelete: "deleted",
}

// causeText says what made a version, as causeLabel does in the window
// (frontend/src/features/localhistory/versions.ts).
func causeText(v filehistory.Version) string {
	c := v.Cause
	switch c.Kind {
	case filehistory.You:
		if did, ok := youDid[c.What]; ok {
			return "You: " + did
		}
		return "You"
	case filehistory.Agent:
		if c.Title != "" {
			return c.Agent + ": " + c.Title
		}
		return c.Agent
	case filehistory.Before:
		switch c.What {
		case filehistory.WhatCommit:
			return "Last commit"
		case filehistory.WhatOpened:
			return "When Flint opened the folder"
		}
		return "Before the first change Flint saw"
	}
	switch {
	case c.What == filehistory.WhatCommit:
		return "Outside Flint, back to the last commit"
	case c.What == filehistory.WhatAway:
		return "While Flint was not watching"
	case c.Agent != "":
		return "Outside Flint, while " + c.Agent + " was working"
	}
	return "Outside Flint"
}
