package devcontainer

import (
	"context"
	"fmt"
	"strings"

	"flint/internal/cli"
	"flint/internal/workspace"
)

// cliCommands are `flint devcontainer …`: what the status bar's menu does.
// Agents are refused the ones that act.
func (m *manager) cliCommands() []cli.Command {
	config := []cli.Flag{{Name: "config", Value: "<path>", Usage: "the configuration, as status lists it (default: the one in use, else the first)"}}
	const asks = "Flint shows what the configuration runs on this computer in its own dialog first, when it is new or\n" +
		"changed; the command waits for your answer and for the container. The output is in the run panel."
	return []cli.Command{
		{
			Path: "devcontainer status", Summary: "Show the folder's dev container and how to open a shell in it", Kind: cli.Reads, Folder: true,
			Run: func(ctx context.Context, c *cli.Call) (cli.Result, error) {
				root, err := m.cliRoot(c.Folder)
				if err != nil {
					return cli.Result{}, err
				}
				_, _ = m.use(ctx, root) // a container that is gone is dropped
				st, err := m.status(root)
				if err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: statusText(st), JSON: st}, nil
			},
		},
		{
			Path: "devcontainer start", Summary: "Start the folder's dev container", Kind: cli.Acts, Folder: true, Waits: true,
			Flags: config, Help: asks, Run: m.cliStart(false),
		},
		{
			Path: "devcontainer rebuild", Summary: "Replace the folder's dev container with a new one", Kind: cli.Acts, Folder: true, Waits: true,
			Flags: config, Help: asks + "\nWhat only the old container holds is lost; the project's files are not in it.", Run: m.cliStart(true),
		},
		{
			Path: "devcontainer stop", Summary: "Stop the folder's dev container", Kind: cli.Acts, Folder: true,
			Run: func(ctx context.Context, c *cli.Call) (cli.Result, error) {
				root, err := m.cliRoot(c.Folder)
				if err == nil {
					err = m.down(ctx, root)
				}
				if err != nil {
					return cli.Result{}, err
				}
				return cli.Result{Text: "Stopped."}, nil
			},
		},
	}
}

// cliRoot is the open workspace folder a folder of the command line is in.
func (m *manager) cliRoot(folder string) (string, error) {
	root, ok := workspace.RootOf(m.host.Roots(), folder)
	if !ok {
		return "", fmt.Errorf("%s is not in a folder open in Flint", folder)
	}
	return root, nil
}

func (m *manager) cliStart(rebuild bool) func(context.Context, *cli.Call) (cli.Result, error) {
	return func(ctx context.Context, c *cli.Call) (cli.Result, error) {
		root, err := m.cliRoot(c.Folder)
		if err != nil {
			return cli.Result{}, err
		}
		st, err := m.status(root)
		if err != nil {
			return cli.Result{}, err
		}
		if len(st.Configs) == 0 {
			return cli.Result{}, fmt.Errorf("%s has no devcontainer.json", root)
		}
		config := c.String("config")
		if config == "" {
			config = st.Config
		}
		if config == "" {
			config = st.Configs[0].Path
		}
		if err := m.up(ctx, root, config, rebuild); err != nil {
			return cli.Result{}, err
		}
		if st, err = m.status(root); err != nil {
			return cli.Result{}, err
		}
		return cli.Result{Text: statusText(st), JSON: st}, nil
	}
}

func statusText(st Status) string {
	if len(st.Configs) == 0 {
		return "No devcontainer.json in this folder."
	}
	var b strings.Builder
	state := st.State
	if !st.Trusted {
		state += " (Restricted Mode)"
	}
	fmt.Fprintf(&b, "State:   %s\n", state)
	if st.State == stateRunning {
		fmt.Fprintf(&b, "Project: %s\n", st.Folder)
		if st.Unmapped != "" {
			fmt.Fprintf(&b, "Used for terminals only: %s\n", st.Unmapped)
		}
		if len(st.Elevated) > 0 {
			fmt.Fprintf(&b, "Has:     %s\n", strings.Join(st.Elevated, ", "))
		}
		if st.Changed {
			b.WriteString("The configuration changed since it was made: flint devcontainer rebuild\n")
		}
		fmt.Fprintf(&b, "Shell:   %s\n", st.Shell)
	} else if st.Error != "" {
		fmt.Fprintf(&b, "Error:   %s\n", st.Error)
	}
	b.WriteString("\n")
	rows := make([][]string, len(st.Configs))
	for i, c := range st.Configs {
		mark := " "
		if c.Path == st.Config && st.State != stateStopped {
			mark = "*"
		}
		rows[i] = []string{mark, c.Path, c.Name}
	}
	b.WriteString(cli.Table([]string{"", "CONFIGURATION", "NAME"}, rows))
	return b.String()
}
