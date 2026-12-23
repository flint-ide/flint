package main

import (
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"flint/internal/devcontainer"
	"flint/internal/feature"
	"flint/internal/lsp"
	"flint/internal/mcptools"
	"flint/internal/redact"
	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
)

// The rest of the app and a project's dev container (docs/design/
// dev-containers.md): while the feature uses one for a folder, its run
// configurations, tests and language servers run there.

const (
	// containerSignalTimeout bounds one signal to a container's processes.
	containerSignalTimeout = 3 * time.Second
	// containerCopyTimeout bounds copying a small file in or out.
	containerCopyTimeout = 20 * time.Second
	// containerTemp is the folder of Flint's files in a container.
	containerTemp = "/tmp/flint"
	// maxCoverProfile bounds a coverage profile read from a container.
	maxCoverProfile = 64 << 20
)

func (h featureHost) RunTrusted(path string) bool { return h.a.runTrusted(path) }

// RunTool runs t in a tab of the run panel the UI adopts.
func (h featureHost) RunTool(ctx context.Context, t feature.ToolRun) (feature.RunResult, error) {
	a := h.a
	id := "tool-" + randomID()
	ended := a.runEvents.await(id)
	a.emit(eventRunAdopt, RunAdopt{ID: id, Kind: "tool", Title: t.Title, Root: t.Root})
	if t.Started != nil {
		t.Started(id)
	}
	opened := a.mcpSources.Terminals.OpenNew(id, mcptools.KindRun, t.Title, t.Root)
	err := a.runs.Start(id, runner.Spec{
		Steps: []runconfig.Command{t.Command}, Cwd: t.Root, Environ: append([]string{}, t.Env...),
		Filter: func(line []byte) []byte {
			if t.Line != nil && !t.Line(line) {
				return []byte{}
			}
			return line
		},
	})
	if err != nil {
		if opened {
			a.mcpSources.Terminals.Close(id)
		}
		a.runEvents.failed(id, err)
		return feature.RunResult{}, err
	}
	select {
	case res := <-ended:
		return feature.RunResult{ID: id, Code: res.Code, Stopped: res.Stopped, Error: redact.Secrets(res.Error)}, nil
	case <-ctx.Done():
		a.runs.Stop(id)
		return feature.RunResult{}, ctx.Err()
	}
}

// ContainerChanged moves root's language servers.
func (h featureHost) ContainerChanged(root string) { h.a.lsp.Relocate(root) }

// containerFor is the dev container that runs what belongs to path, nil when
// this computer does: no container, or one that does not hold the project's
// own files. An error means that the one in use is gone.
func (a *App) containerFor(path string) (*devcontainer.Container, error) {
	root, err := a.rootOf(path)
	if err != nil {
		return nil, nil // a folder that is not open, such as a task's worktree
	}
	ctx := a.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	c, err := a.features.Container(ctx, root)
	if err != nil || c == nil || c.Unmapped != "" {
		return nil, err
	}
	return c, nil
}

// inContainer rewrites a launch to run in c.
func inContainer(c *devcontainer.Container, l runconfig.Launch) (runconfig.Launch, error) {
	if _, ok := c.Path(l.Cwd); !ok {
		return l, fmt.Errorf("the working folder %s is outside the project, so the dev container does not have it", l.Cwd)
	}
	mark := randomID()
	steps := make([]runconfig.Command, len(l.Steps))
	for i, s := range l.Steps {
		steps[i] = c.Command(s, devcontainer.ExecOptions{Dir: l.Cwd, Env: l.Env, Terminal: l.Terminal, Mark: mark})
	}
	l.Steps, l.Env = steps, nil
	l.Signal = func(kill bool) {
		ctx, cancel := context.WithTimeout(context.Background(), containerSignalTimeout)
		defer cancel()
		signal := "INT"
		if kill {
			signal = "KILL"
		}
		_ = c.Signal(ctx, mark, signal)
	}
	return l, nil
}

const containerBanner = "In the dev container"

// planInContainer rewrites a planned test run to run in c.
func (a *App) planInContainer(c *devcontainer.Container, plan testrun.Plan) (testrun.Plan, func(kill bool), error) {
	if err := a.containerPrograms.copy(c, &plan); err != nil {
		return plan, nil, err
	}
	l, err := inContainer(c, runconfig.Launch{Steps: plan.Steps, Cwd: plan.Cwd, Env: plan.Env})
	plan.Steps, plan.Env = l.Steps, l.Env
	return plan, l.Signal, err
}

// containerTestTools find what a test run in c needs: the project's virtualenv
// when it works there (one made on this computer usually doesn't), else the
// container's python3.
func containerTestTools(c *devcontainer.Container) testrun.Tools {
	return testrun.Tools{
		Python: func(root string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
			defer cancel()
			for _, venv := range []string{".venv", "venv"} {
				if there, ok := c.Path(filepath.Join(root, venv, "bin", "python")); ok {
					if python, err := c.LookPath(ctx, there); err == nil {
						return python, nil
					}
				}
			}
			return c.LookPath(ctx, "python3")
		},
		Command: func(ctx context.Context, root, program string, args ...string) *exec.Cmd {
			run := c.Command(runconfig.NewCommand(program, args...), devcontainer.ExecOptions{Dir: root})
			return exec.CommandContext(ctx, run.Program, run.Args...)
		},
	}
}

// containerPrograms are the containers that have the programs Flint runs
// jest, vitest and pytest with.
type containerPrograms struct {
	mu   sync.Mutex
	have map[string]*devcontainer.Container // by container id
}

// copy puts the programs into c when plan runs one, and makes plan name the
// copies.
func (p *containerPrograms) copy(c *devcontainer.Container, plan *testrun.Plan) error {
	if plan.Format != testrun.FormatJSTool && plan.Format != testrun.FormatPytest {
		return nil
	}
	dir, files, err := testrun.Programs()
	if err != nil {
		return err
	}
	const there = containerTemp + "/testrun"
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.have[c.ID] != c { // the same id again: it was stopped meanwhile
		ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
		defer cancel()
		errs := make(chan error, len(files))
		for name, data := range files {
			go func() { errs <- c.WriteFile(ctx, there+"/"+name, data) }()
		}
		for range files {
			err = cmp.Or(err, <-errs)
		}
		if err != nil {
			return fmt.Errorf("copy Flint's test programs to the dev container: %w", err)
		}
		p.have = map[string]*devcontainer.Container{c.ID: c}
	}
	swap := func(list []string) []string {
		out := make([]string, len(list))
		for i, s := range list {
			out[i] = strings.ReplaceAll(s, dir, there)
		}
		return out
	}
	steps := make([]runconfig.Command, len(plan.Steps))
	for i, s := range plan.Steps {
		s.Args, s.Env, s.Line = swap(s.Args), swap(s.Env), strings.ReplaceAll(s.Line, dir, there)
		steps[i] = s
	}
	plan.Steps, plan.Env = steps, swap(plan.Env)
	return nil
}

// languagePlace is lsp.Manager.Place: root's dev container while it is used.
func (a *App) languagePlace(root string) *lsp.Place {
	c, err := a.containerFor(root)
	if c == nil || err != nil {
		return nil
	}
	return &lsp.Place{
		Name: "the dev container",
		LookPath: func(name string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), containerCopyTimeout)
			defer cancel()
			return c.LookPath(ctx, name)
		},
		Command: func(argv []string) (*exec.Cmd, func()) {
			mark := randomID()
			run := c.Command(runconfig.NewCommand(argv[0], argv[1:]...), devcontainer.ExecOptions{Dir: root, Input: true, Mark: mark})
			cmd := exec.Command(run.Program, run.Args...)
			cmd.Dir = root
			return cmd, func() {
				ctx, cancel := context.WithTimeout(context.Background(), containerSignalTimeout)
				defer cancel()
				_ = c.Signal(ctx, mark, "KILL")
			}
		},
		There: c.Path,
		Here:  c.HostPath,
	}
}

// onThisComputer says that something runs here although path's project uses a
// dev container, "" when it uses none.
func (a *App) onThisComputer(what, path string) string {
	if c, _ := a.containerFor(path); c == nil {
		return ""
	}
	return what + " runs on this computer, not in the dev container"
}
