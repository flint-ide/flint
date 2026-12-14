package workflows

import (
	"slices"
	"strconv"
	"strings"

	"gioui.org/layout"

	fw "flint/internal/features/workflows"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Settings ▸ Workflows (features/workflows/WorkflowsSection.tsx): attempts
// per step, usage limits, the script sandbox and the schedules, the
// "workflows" key. The schedules are added and edited in a dialog
// (schedule.go), reviewed and removed here.

// SettingsPage is the page's id (OpenRequest).
const SettingsPage = "workflows"

// MaxWritable is MAX_WRITABLE.
const MaxWritable = 10

func (a *Area) addSettingsPage() {
	settings.AddPage(a.s, settings.Page{ID: SettingsPage, Title: "Workflows", Order: 125, Rows: a.settingsRows, Shown: a.settingsShown})
}

// settingsShown reads the agents for the fallback picker and the
// schedules' state again.
func (a *Area) settingsShown() {
	type read struct {
		list     []string
		fallback string
	}
	shell.Go(a.s, func() (read, error) { l, fb := a.b.Agents(); return read{l, fb}, nil }, func(r read, _ error) {
		a.settingsAgents, a.settingsDefault = r.list, r.fallback
	})
	a.LoadSchedules()
}

// setWorkflows changes the "workflows" settings.
func setWorkflows(f *settings.Form, change func(s *fw.Settings)) {
	f.Update(func(s *isettings.Settings) {
		v := fw.Section.Get(*s)
		change(&v)
		*s = fw.Section.With(*s, v)
	})
}

// isWritablePath: absolute, or under the home folder as ~/path.
func isWritablePath(v string) bool {
	clean := len(v) < 4096 && !strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f })
	return clean && (strings.HasPrefix(v, "/") || (strings.HasPrefix(v, "~/") && len(v) > 2))
}

// WritableProblem is writableProblem: why the folders can't be saved ("").
func WritableProblem(lines []string) string {
	if len(lines) > MaxWritable {
		return "At most " + strconv.Itoa(MaxWritable) + " folders."
	}
	for _, l := range lines {
		if !isWritablePath(l) {
			return l + " is not an absolute folder, or one under ~/."
		}
	}
	for i, l := range lines {
		if slices.Index(lines, l) != i {
			return l + " is listed twice."
		}
	}
	return ""
}

// parseFolders: one per line, blanks dropped.
func parseFolders(text string) []string {
	out := []string{}
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

var networkOptions = []controls.Option{
	{Value: string(fw.NetworkOff), Label: "None"},
	{Value: string(fw.NetworkLoopback), Label: "Its own loopback (local test servers)"},
	{Value: string(fw.NetworkOn), Label: "Full network"},
}

const networkHint = "On Linux the loopback is the step's own: services on this computer's localhost are not reachable. " +
	"Where the system cannot make one, the step gets no network and the run tab says so. On macOS it is this computer's localhost."

// removeSchedule asks, then removes the schedule of that name.
func (a *Area) removeSchedule(f *settings.Form, name string) {
	a.s.Confirm("Remove the schedule "+name+"? It will no longer start runs.", "Remove", func(ok bool) {
		if ok {
			// Read the list again: it may have changed while the question was open.
			setWorkflows(f, func(s *fw.Settings) {
				s.Schedules = slices.DeleteFunc(slices.Clone(s.Schedules), func(x fw.Schedule) bool { return x.Name == name })
			})
		}
	})
}

func (a *Area) settingsRows(f *settings.Form) []layout.Widget {
	st := fw.Section.Get(f.Settings())
	set := func(change func(s *fw.Settings)) { setWorkflows(f, change) }
	off := st.Sandbox != "on"
	agents := a.settingsAgents
	if st.FallbackAgent != "" && !slices.Contains(agents, st.FallbackAgent) {
		agents = append(slices.Clone(agents), st.FallbackAgent) // a saved agent not installed now stays
	}
	options := []controls.Option{{Value: "", Label: "none"}}
	for _, n := range agents {
		o := controls.Option{Value: n, Label: n}
		if n == a.settingsDefault {
			o.Hint = "default"
		}
		options = append(options, o)
	}
	writable := strings.Join(st.SandboxWritable, "\n")
	out := []layout.Widget{
		f.H2("Workflows"),
		f.Row("Attempts per step", "How many times Flint takes a step again after a check fails. After that the run stops and waits for you.",
			f.Number("maxAttempts", float64(st.MaxAttempts), 1, 10, 1, "", false, func(n float64) { set(func(s *fw.Settings) { s.MaxAttempts = int(n + 0.5) }) })),
		f.Row("Ask again without a result", "When an agent's turn ends without its result line (often while it says it waits for something in the background), Flint asks it to finish this many times before the run waits for you. 0 means it waits at once.",
			f.Number("nudges", float64(st.Nudges), 0, 5, 1, "", false, func(n float64) { set(func(s *fw.Settings) { s.Nudges = int(n + 0.5) }) })),
		f.Row("Agent for a usage limit", "When an agent reaches its usage limit, this agent takes the step instead. With none, the run is “Paused by a limit”.",
			f.Select("fallbackAgent", st.FallbackAgent, options, false, func(v string) { set(func(s *fw.Settings) { s.FallbackAgent = v }) })),
		f.Row("Resume after", "A run that is “Paused by a limit” goes on by itself after this long. 0 means it waits until you click Resume.",
			f.Number("resumeAfter", float64(st.ResumeAfterMinutes), 0, 720, 5, "minutes", false, func(n float64) { set(func(s *fw.Settings) { s.ResumeAfterMinutes = int(n + 0.5) }) })),
		f.Row("Continue an agent step's chat after Flint restarts", "An agent or review step that was running when Flint quit goes on in its own chat, without counting a new attempt. A run you paused is never continued. Off: the step fails and Retry takes it again in a new chat.",
			f.Switch("resumeInterrupted", st.ResumeInterrupted, false, func(on bool) { set(func(s *fw.Settings) { s.ResumeInterrupted = on }) })),
		f.Row("Largest file a step may leave", "A step that must leave a file (artifacts: in its workflow) fails when the file is larger. Flint keeps a copy with the run, at most 32 MiB per run.",
			f.Number("artifactMaxKiB", float64(st.ArtifactMaxKiB), 1, 16384, 256, "KiB", false, func(n float64) { set(func(s *fw.Settings) { s.ArtifactMaxKiB = int(n + 0.5) }) })),
		f.Row("Ask me for every tool call of a review step", "Off by default: Flint answers a review step's tool calls itself. The reviewer may read files in the run's folder and read git through Flint's own review tools; anything else (an edit, any command, a fetch) is refused and the reviewer is told why. On: you answer every one (commands stay refused), and the run waits for you.",
			f.Switch("reviewerAsks", st.ReviewerAsks, false, func(on bool) { set(func(s *fw.Settings) { s.ReviewerAsks = on }) })),
		f.Row("Let review steps run on Codex", "Off by default: a review step whose agent is Codex (directly, as a defined agent's engine, or as the fallback agent) does not start. Codex runs the commands it considers read-only (git diff, git log, cat …) without asking Flint, so a repository's git configuration written by the agent under review can make them run a program, and they can read files outside the run's folder into the review (Codex's read-only sandbox still keeps them from writing and from the network). Use Claude Code or an ACP agent for review steps; turn this on only for changes you trust.",
			f.Switch("codexReview", st.CodexReview == fw.CodexReviewAllow, false, func(on bool) {
				set(func(s *fw.Settings) {
					s.CodexReview = ""
					if on {
						s.CodexReview = fw.CodexReviewAllow
					}
				})
			})),
		f.Row("Use each step's model (fast, balanced, strong)", "A step's model: key picks the model of its chat, so planning and review can use a strong model and implementing a cheaper one. Off: every step runs on the run's agent and its model. Which model a tier means is set in Settings ▸ Agents.",
			f.Switch("useStepModels", st.UseStepModels, false, func(on bool) { set(func(s *fw.Settings) { s.UseStepModels = on }) })),
		f.H3("Sandbox"),
		f.Row("Run script steps in a sandbox", "On by default. A script step can write only in the run's folder, a temporary folder of its own (TMPDIR) and the shared temp folders, and reaches only its own loopback. If a build or test needs a cache folder, the network, Unix sockets or a terminal, allow it below. Agent steps are not affected.",
			f.Switch("sandbox", st.Sandbox == "on", false, func(on bool) {
				set(func(s *fw.Settings) {
					s.Sandbox = "off"
					if on {
						s.Sandbox = "on"
					}
				})
			})),
		f.Row("Network in the sandbox", networkHint,
			f.Select("sandboxNetwork", string(st.SandboxNetwork), networkOptions, off, func(v string) { set(func(s *fw.Settings) { s.SandboxNetwork = fw.NetworkMode(v) }) })),
		f.Row("Unix sockets in the sandbox", "Script steps can then connect to Unix sockets they can reach, which can include Docker's socket, ssh-agent, gpg-agent and the session bus. Without network they still have none. Full network includes them.",
			f.Switch("sandboxLocalSockets", st.SandboxLocalSockets, off, func(on bool) { set(func(s *fw.Settings) { s.SandboxLocalSockets = on }) })),
		f.Row("Pseudo-terminals in the sandbox", "For tests that open a terminal (/dev/ptmx). On Linux, where user namespaces are allowed, a step gets terminals of its own. Elsewhere, including macOS, it can then also open your other terminals: read what is typed there and print into them. The run tab says which.",
			f.Switch("sandboxTerminals", st.SandboxTerminals, off, func(on bool) { set(func(s *fw.Settings) { s.SandboxTerminals = on }) })),
		f.Row("Extra folders a script may write", "One folder per line (an absolute folder, or one under ~/), at most "+strconv.Itoa(MaxWritable)+". Saved when you leave the field.",
			f.Lines("sandboxWritable", writable, "/Users/me/.cache/build", off, func(text string) (func(), string) {
				folders := parseFolders(text)
				if p := WritableProblem(folders); p != "" {
					return nil, p
				}
				if strings.Join(folders, "\n") == writable {
					return nil, ""
				}
				return func() { set(func(s *fw.Settings) { s.SandboxWritable = folders }) }, ""
			})),
		f.H3("Schedules"),
		f.Note("A schedule starts a workflow run at a time, while Flint is open and the folder is open and trusted. A missed time is not caught up."),
	}
	if len(st.Schedules) == 0 {
		out = append(out, f.Muted("No schedule yet."))
	}
	for _, sc := range st.Schedules {
		var changed *fw.ScheduleView
		for i := range a.schedules {
			if a.schedules[i].Name == sc.Name && a.schedules[i].Changed {
				changed = &a.schedules[i]
			}
		}
		lines := []layout.Widget{f.Muted(sc.Workflow + " · " + sc.At + " " + DaysText(sc.Days))}
		buttons := []layout.Widget{}
		if changed != nil {
			lines = append(lines, f.Error(ScheduleChangedNote))
			view := *changed
			buttons = append(buttons, f.Button("review."+sc.Name, "Review and accept…", controls.Ghost, false, func() { a.OpenScheduleReview(view) }))
		}
		name, edit := sc.Name, sc
		buttons = append(buttons,
			f.Button("edit."+name, "Edit…", controls.Ghost, false, func() { a.OpenScheduleDialog(f, &edit) }),
			f.Button("remove."+name, "Remove", controls.Ghost, false, func() { a.removeSchedule(f, name) }))
		out = append(out, f.Row(sc.Name, "", f.Stack(lines...), f.Stack(buttons...)))
	}
	return append(out, f.Button("addSchedule", "Add Schedule…", controls.Plain, len(st.Schedules) >= MaxSchedules,
		func() { a.OpenScheduleDialog(f, nil) }))
}
