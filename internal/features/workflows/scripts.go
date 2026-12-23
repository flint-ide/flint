package workflows

import (
	"cmp"
	"fmt"
	"strings"
)

// What a script step runs, said where the user decides. Only the run
// configuration's entry comes from the checkout the run starts from; the
// code it runs (the package's scripts, the Makefile, the tests, the
// program) is the agent's, in the worktree. Run Workflow… and
// start_workflow's confirmation show each script step's command line and
// whether the sandbox confines it.

// SandboxUnavailable is Listing.Sandbox when workflows.sandbox is on and
// this system has no sandbox (a script step then fails).
const SandboxUnavailable = "unavailable"

// SandboxUnconfined is Listing.Sandbox when workflows.sandbox is on, this
// system has no sandbox and the user allowed script steps to run without one
// (Windows): they run like SandboxOff, after the per-checkout OK.
const SandboxUnconfined = "unconfined"

// sandboxState is how script steps run now: SandboxOn, SandboxOff,
// SandboxUnconfined or SandboxUnavailable.
func (a *API) sandboxState() string {
	state, _ := a.sandboxStateWhy()
	return state
}

// sandboxStateWhy is sandboxState and, for SandboxUnavailable, what the user
// can turn on to run script steps anyway ("" where nothing can: a system
// that has no sandbox keeps failing the step closed).
func (a *API) sandboxStateWhy() (state, refusal string) {
	if Section.Get(a.host.Settings()).Sandbox != SandboxOn {
		return SandboxOff, ""
	}
	sup := a.host.ScriptSandbox()
	switch {
	case sup.Available:
		return SandboxOn, ""
	case sup.Unconfined:
		return SandboxUnconfined, ""
	}
	return SandboxUnavailable, sup.UnconfinedRefusal
}

// scriptCommand is the command line the run configuration name of checkout
// runs, or why it cannot be resolved.
func (a *API) scriptCommand(checkout, name string) (line, problem string) {
	l, err := a.host.RunLaunch(checkout, name)
	if err != nil {
		return "", err.Error()
	}
	return cut(l.CommandLine(), maxToolText), ""
}

// fitBuiltins leaves out the script steps of the built-in workflows, also
// inside a workflow that names one, that cannot run in checkout: a built-in
// is offered in every project, so a project without tests, or a system
// without a sandbox, gets the workflow without the step and not a run that
// fails there. left says so, for the user, "" when every step fits. A script
// step the user or the repository wrote is never left out.
func (a *API) fitBuiltins(checkout string, steps []Step) (fit []Step, left string) {
	var why []string
	for _, s := range steps {
		if s.Kind == KindScript && s.builtin {
			if _, problem := a.scriptCommand(checkout, s.Run); problem != "" {
				why = append(why, fmt.Sprintf("%s is left out, because Flint cannot run this project's tests: %s.", s.Title, problem))
				continue
			}
			if a.sandboxState() == SandboxUnavailable {
				why = append(why, s.Title+" is left out: the sandbox is on and this system has none.")
				continue
			}
		}
		fit = append(fit, s)
	}
	return fit, strings.Join(why, " ")
}

// withScripts fills in the commands of l's script steps and gates' servers, offered in dir with
// the checkout checkout ("": dir is in no git repository), and how they run
// (Listing.Sandbox).
func (a *API) withScripts(dir, checkout string, l Listing) Listing {
	l.Sandbox = a.sandboxState()
	for wi, w := range l.Workflows {
		for si, st := range w.Steps {
			name := cmp.Or(st.Run, st.Server)
			if name == "" {
				continue
			}
			if checkout == "" {
				l.Workflows[wi].Steps[si].CommandProblem = fmt.Sprintf("%s is not in a git repository", dir)
				continue
			}
			l.Workflows[wi].Steps[si].Command, l.Workflows[wi].Steps[si].CommandProblem = a.scriptCommand(checkout, name)
		}
	}
	return l
}

// scriptLines says, for the confirmation of a start, what each script step
// of c, and the server of a gate, runs and whether the sandbox confines it,
// and what Flint checks itself at a gate; "" without any.
func (a *API) scriptLines(c checkedRun) string {
	return a.commandLines(c) + a.checkLines(c)
}

// checkLines says what Flint sends and runs itself at each gate of c.
func (a *API) checkLines(c checkedRun) string {
	var b strings.Builder
	ctx, cancel := a.ctx(requestTimeout)
	defer cancel()
	for _, st := range c.steps {
		for _, ch := range st.Checks {
			if b.Len() == 0 {
				b.WriteString("Flint itself makes these checks when the run waits for approval, outside the sandbox:\n")
			}
			p := a.engine.planCheck(ctx, st, ch, c.checkout, c.checkout)
			line, _, _ := strings.Cut(p.text, "\n")
			if ch.Kind == checkQuery {
				line = oneLine(p.text)
			}
			if p.why != "" {
				line = p.why + " (Flint asks you before it uses what the run adds)"
			}
			fmt.Fprintf(&b, "- %s: %s: %s\n", st.Title, ch.Name, cut(line, maxConsentLine))
		}
	}
	return b.String()
}

func (a *API) commandLines(c checkedRun) string {
	var b strings.Builder
	for _, st := range c.steps {
		if st.runs() == "" {
			continue
		}
		if b.Len() == 0 {
			b.WriteString("Script steps run on the agent's code in the worktree (only the run configuration comes from your checkout):\n")
		}
		line, problem := a.scriptCommand(c.stepCheckout(st), st.runs())
		if problem != "" {
			line = "cannot be resolved: " + problem
		}
		fmt.Fprintf(&b, "- %s: run configuration %q: %s\n", st.Title, st.runs(), line)
	}
	if b.Len() == 0 {
		if c.left != "" {
			return c.left + "\n"
		}
		return ""
	}
	if c.left != "" {
		b.WriteString(c.left + "\n")
	}
	switch a.sandboxState() {
	case SandboxOn:
		b.WriteString("They run in the sandbox (workflows.sandbox is on).\n")
	case SandboxUnconfined:
		b.WriteString("They run WITHOUT a sandbox, with your rights: Flint has no sandbox for Windows and you allowed script steps to run without one (Settings ▸ Windows).\n")
	case SandboxUnavailable:
		b.WriteString("The sandbox is on but this system has none, so they will fail: switch off “Run script steps in a sandbox” in Settings ▸ Workflows to run them without one (Flint asks you once per folder).\n")
	default:
		b.WriteString("They run WITHOUT a sandbox, with your rights (workflows.sandbox is off).\n")
	}
	return b.String()
}
