// Package daemon reads the command line of `flint daemon`, which runs
// Flint's core without a window in the headless build
// (docs/design/headless.md).
package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// MaxFolders bounds the folders of one daemon, as a workspace's.
const MaxFolders = 16

// Options are a daemon's flags and folders.
type Options struct {
	// Folders are absolute, existing directories, the primary one first.
	Folders []string
	// Trust trusts every folder, recorded like the window's Trust button.
	Trust bool
	// AllowDetached lets commands that act come from processes without a
	// terminal (CI steps, cron jobs).
	AllowDetached bool
	// AllowDesktop lets Flint's desktop app on another computer drive this
	// daemon over ssh (flint --remote-stdio, docs/design/remote-workspaces.md).
	AllowDesktop bool
	// NoConsole asks nothing on the daemon's terminal: every question is
	// refused.
	NoConsole bool
	// Help: print Usage and exit.
	Help bool
}

// Usage is the help of flint daemon.
const Usage = `Usage: flint daemon [--trust] [--allow-detached] [--allow-desktop] [--no-console] [--] <folder>…

Runs Flint without a window for 1 to 16 folders (the first is the primary
folder, the others are added to the workspace), until Ctrl-C or SIGTERM.
The flint command line (flint workflow, run, project, task) talks to it.

Questions Flint would show in a dialog are asked on this terminal: type
yes to approve. Without a terminal every question is refused.

  --trust           trust the folders (recorded like the Trust button), so
                    workflows and agent tasks can run there
  --allow-detached  let commands that act come from processes that have no
                    terminal (CI steps, cron jobs). An agent's background
                    job looks the same: use it only where no agent of yours
                    runs outside Flint. Decisions such as flint run approve
                    still need yes typed on this terminal.
  --allow-desktop   let Flint's desktop app on another computer drive this
                    daemon over ssh (Open Remote Workspace…): its runs,
                    agent tasks and chats, with gates approved in that
                    window. Only the user's own ssh login can connect.
                    Use it only where agents on this machine run
                    sandboxed (no access to your ssh keys or the network)
                    or where you trust them with that: one that can ssh
                    into this machine as you could do what the desktop can.
                    A daemon that runs as root refuses the desktop app:
                    run it as an unprivileged user.
  --no-console      ask nothing on this terminal: refuse every question
  -h, --help        show this help
`

// Parse reads daemon's arguments (after the word daemon); relative folders
// are resolved against cwd. An error is a usage error.
func Parse(args []string, cwd string) (Options, error) {
	var o Options
	flags := true
	for _, a := range args {
		if flags && strings.HasPrefix(a, "-") {
			switch a {
			case "--":
				flags = false
			case "--trust":
				o.Trust = true
			case "--allow-detached":
				o.AllowDetached = true
			case "--allow-desktop":
				o.AllowDesktop = true
			case "--no-console":
				o.NoConsole = true
			case "-h", "--help":
				o.Help = true
			default:
				return Options{}, fmt.Errorf("unknown flag %q", short(a))
			}
			continue
		}
		dir, err := folder(a, cwd)
		if err != nil {
			return Options{}, err
		}
		if slices.Contains(o.Folders, dir) {
			return Options{}, fmt.Errorf("%s is named twice", dir)
		}
		if len(o.Folders) == MaxFolders {
			return Options{}, fmt.Errorf("at most %d folders", MaxFolders)
		}
		o.Folders = append(o.Folders, dir)
	}
	if o.Help {
		return Options{Help: true}, nil
	}
	if len(o.Folders) == 0 {
		return Options{}, errors.New("which folder? name at least one")
	}
	return o, nil
}

// folder is arg as an absolute, clean path to an existing directory.
func folder(arg, cwd string) (string, error) {
	if arg == "" {
		return "", errors.New("an empty folder name")
	}
	p := arg
	if !filepath.IsAbs(p) {
		if !filepath.IsAbs(cwd) {
			return "", fmt.Errorf("%s: the current directory is unknown", short(arg))
		}
		p = filepath.Join(cwd, p)
	}
	p = filepath.Clean(p)
	fi, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("%s: no such folder", short(p))
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", short(p))
	}
	return p, nil
}

// short bounds an argument quoted in an error.
func short(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}
