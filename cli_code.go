package main

import (
	"context"
	"errors"
	"fmt"

	"flint/internal/cli"
	"flint/internal/codenav"
	"flint/internal/mcptools"
)

// codeCLI is `flint code …`: the questions of the agents' code tools, through
// the same functions and with the same refusals.
type codeCLI struct{ app *App }

const codeSymbolHelp = "SYMBOL is Name, Type.Name, file.go:Name, or file.go:120 for the function around that line. A name\n" +
	"several symbols have is answered with the list of them. "

const codeFolderHelp = "The folder must be open in Flint, or an agent task's\n" +
	"worktree, and trusted. The language server of Go and TypeScript is started when it isn't running; those\n" +
	"that run the folder's code (Python, Rust, your own) answer only while a file is open in the editor."

func (c codeCLI) commands() []cli.Command {
	ask := func(query, summary, help string) cli.Command {
		return cli.Command{
			Path: "code " + query, Summary: summary, Kind: cli.Reads, Folder: true,
			Args: []cli.Arg{{Name: "symbol", Max: 4096}},
			Flags: []cli.Flag{
				{Name: "file", Value: "<path>", Usage: "only the symbol in this file", Max: 4096},
				{Name: "limit", Value: "<n>", Usage: fmt.Sprintf("the most lines to print (default %d, at most %d)", codenav.DefaultPlaces, codenav.MaxPlaces), Max: 4},
			},
			Help: help + codeFolderHelp,
			Run:  func(ctx context.Context, call *cli.Call) (cli.Result, error) { return c.ask(ctx, call, query) },
		}
	}
	return []cli.Command{
		ask(codenav.Definition, "Show where a symbol is declared", codeSymbolHelp),
		ask(codenav.Usages, "List the usages of a symbol", codeSymbolHelp),
		ask(codenav.Implementations, "List what implements an interface or a method", codeSymbolHelp),
		ask(codenav.Callers, "List the functions that call a function", codeSymbolHelp),
		ask(codenav.Calls, "List the functions a function calls", codeSymbolHelp),
		ask(codenav.Symbols, "List a file's declarations, or the folder's by name", "SYMBOL is a file or a part of a name. "),
		{
			Path: "code path", Summary: "Find how one function reaches another through calls", Kind: cli.Reads, Folder: true,
			Args: []cli.Arg{{Name: "from", Max: 4096}, {Name: "to", Max: 4096}},
			Help: "FROM and TO are written like SYMBOL of the other code commands. The shortest chains come first; \"may\n" +
				"call\" is a call through an interface or an overridden method. The command fails (exit 1) when it finds\n" +
				"no chain and says where the trail ends: that is no proof that there is none. " + codeFolderHelp,
			Run: c.path,
		},
	}
}

func (c codeCLI) nav(call *cli.Call) (*codenav.Nav, error) {
	folder := call.Folder // absolute and clean
	root, err := c.app.rootOf(folder)
	if t, ok := taskContaining(c.app.taskStore(), cleanFolder(folder)); ok && (err != nil || inFolder(cleanFolder(root), t.Worktree)) {
		root, err = t.Worktree, nil // also when it is inside the open folder
	}
	if err != nil {
		return nil, fmt.Errorf("%s is not in a folder open in Flint", folder)
	}
	return c.app.codeNav(root, folder)
}

func (c codeCLI) ask(ctx context.Context, call *cli.Call, query string) (cli.Result, error) {
	limit, err := call.Int("limit", 0, 1, codenav.MaxPlaces)
	if err != nil {
		return cli.Result{}, err
	}
	nav, err := c.nav(call)
	if err != nil {
		return cli.Result{}, err
	}
	defer nav.Close()
	ctx, cancel := context.WithTimeout(ctx, mcptools.CodeQueryTimeout)
	defer cancel()
	a, err := nav.Ask(ctx, query, call.Arg(0), call.String("file"), limit)
	if err != nil {
		return codeError(err)
	}
	return cli.Result{Text: a.String(), JSON: a}, nil
}

func (c codeCLI) path(ctx context.Context, call *cli.Call) (cli.Result, error) {
	nav, err := c.nav(call)
	if err != nil {
		return cli.Result{}, err
	}
	defer nav.Close()
	ctx, cancel := context.WithTimeout(ctx, mcptools.CallPathTimeout)
	defer cancel()
	p, err := nav.FindPath(ctx, codenav.End{Symbol: call.Arg(0)}, codenav.End{Symbol: call.Arg(1)}, codenav.DefaultLimits, nil)
	if err != nil {
		return codeError(err)
	}
	res := cli.Result{Text: p.String(), JSON: p}
	if len(p.Chains) == 0 {
		res.Exit = cli.ExitFailed
	}
	return res, nil
}

// codeError is a question without an answer; the candidates of an ambiguous
// name are one with --json too.
func codeError(err error) (cli.Result, error) {
	var many *codenav.Ambiguous
	if errors.As(err, &many) {
		return cli.Result{Text: many.Error(), JSON: many, Exit: cli.ExitFailed}, nil
	}
	return cli.Result{}, errors.New(codenav.Explain(err))
}
