package settings

import (
	"regexp"
	"strings"

	"gioui.org/layout"

	"flint/internal/agent"
	isettings "flint/internal/settings"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The pages whose values are plain settings (SettingsView.tsx and the
// *Section.tsx files named on each).

// check is why the settings after change would not be saved ("" when they
// would): Go's own rules (settings.Validate), as the web UI's checks mirror
// them.
func (a *Area) check(change func(s *isettings.Settings)) string {
	next := a.cur.Clone()
	change(&next)
	if err := isettings.Validate(next); err != nil {
		return err.Error()
	}
	return ""
}

// openSettingsFile opens settings.json in an editor tab ("Open
// settings.json"), through the files area.
func (a *Area) openSettingsFile() {
	shell.Go(a.s, func() (string, error) { return a.b.FilePath(), nil }, func(path string, _ error) {
		if !a.s.Bus.Publish(files.OpenFileRequest{Path: path}) {
			a.s.Toast("settings.json not opened: no editor in this window", shell.ToastError)
		}
	})
}

// ---- Appearance (AppearanceSection, ContributedThemeRow) ----

func (a *Area) loadThemes() {
	shell.Go(a.s, func() ([]Theme, error) { return a.b.Themes(), nil }, func(t []Theme, _ error) { a.themes = t })
}

func (v *view) appearancePage() []layout.Widget {
	a := v.a
	mode := a.cur.Theme
	custom := a.cur.CustomTheme
	opts := []controls.SegmentOption{{Value: "dark", Label: "Dark"}, {Value: "light", Label: "Light"}, {Value: "system", Label: "System"}}
	if hasCustomTheme(custom) || mode == isettings.ThemeCustom {
		opts = append(opts, controls.SegmentOption{Value: "custom", Label: "Custom"})
	}
	hint := ""
	switch mode {
	case isettings.ThemeSystem:
		now := "light"
		if a.systemDark {
			now = "dark"
		}
		sys := "the system"
		if isMac {
			sys = "macOS"
		}
		hint = "Follows " + sys + " (now " + now + ")"
	case isettings.ThemeCustom:
		name := custom.Name
		if name == "" {
			name = "Imported theme"
		}
		hint = name + " on the " + custom.Base + " palette"
	}
	out := []layout.Widget{
		v.h2("Appearance"),
		v.row("Theme", hint, func(gtx C) D {
			seg := get[controls.Segment](v, "theme")
			seg.Value = mode
			d := seg.Layout(gtx, v.k, controls.SegmentProps{Options: opts, Size: controls.SegSM})
			if seg.Changed() {
				m := seg.Value
				a.update(func(s *isettings.Settings) { s.Theme = m })
			}
			return d
		}),
	}
	if len(a.themes) > 0 {
		out = append(out, v.row("Color theme", "From your extensions (Settings ▸ Extensions). Chosen, it becomes the Custom theme, terminal colors included.",
			func(gtx C) D {
				sel := get[controls.Select](v, "colorTheme")
				sel.Value = activeThemeID(a.cur, a.themes)
				options := make([]controls.Option, len(a.themes))
				for i, t := range a.themes {
					options[i] = controls.Option{Value: t.ID, Label: t.Label, Hint: t.Custom.Base, Group: t.Group}
				}
				search := controls.SearchMode(0)
				if len(a.themes) > 12 {
					search = controls.SearchOn
				} else {
					search = controls.SearchOff
				}
				d := sel.Layout(gtx, v.k, controls.SelectProps{Options: options, Placeholder: "Choose a theme…", Search: search, Size: controls.SM})
				if sel.Changed() {
					a.chooseTheme(sel.Value)
				}
				return d
			}))
	}
	return out
}

// chooseTheme makes a contributed theme the custom theme.
func (a *Area) chooseTheme(id string) {
	for _, t := range a.themes {
		if t.ID == id {
			c := t.Custom
			a.update(func(s *isettings.Settings) { s.Theme, s.CustomTheme = isettings.ThemeCustom, c })
			return
		}
	}
}

// ---- Editor (EditorSection, FontRows) ----

var badFont = regexp.MustCompile(`[;{}<>\\]`)

// fontRows are the family, size and line height of a monospace font.
func (v *view) fontRows(id string, f isettings.Font, def isettings.Font, set func(s *isettings.Settings, f isettings.Font)) []layout.Widget {
	a := v.a
	change := func(nf isettings.Font) { a.update(func(s *isettings.Settings) { set(s, nf) }) }
	isDefault := f == def
	return []layout.Widget{
		v.row("Font family", "A CSS font list; the first installed font is used.",
			v.text(id+".family", f.FontFamily, "", func(s string) string {
				if strings.TrimSpace(s) == "" || badFont.MatchString(s) {
					return "A font list without ; { } < > or \\"
				}
				return ""
			}, func(s string) { nf := f; nf.FontFamily = strings.TrimSpace(s); change(nf) })),
		v.row("Font size", "", v.number(id+".size", float64(f.FontSize), isettings.MinFontSize, isettings.MaxFontSize, 1, "px", false,
			func(n float64) { nf := f; nf.FontSize = int(n + 0.5); change(nf) })),
		v.row("Line height", "", v.number(id+".lineHeight", f.LineHeight, isettings.MinLineHeight, isettings.MaxLineHeight, 0.05, "", false,
			func(n float64) { nf := f; nf.LineHeight = float64(int(n*100+0.5)) / 100; change(nf) })),
		v.actions(v.button(id+".reset", "Reset to Defaults", controls.Plain, isDefault, func() { change(def) })),
	}
}

func (v *view) editorPage() []layout.Widget {
	a := v.a
	e := a.cur.Editor
	def := isettings.Default().Editor.Font
	out := []layout.Widget{v.h2("Editor")}
	out = append(out, v.fontRows("editor", e.Font, def, func(s *isettings.Settings, f isettings.Font) { s.Editor.Font = f })...)
	out = append(out, v.preview("func greet(name string) string {\n\treturn \"Hello, \" + name // 0O 1lI {}[]\n}"))
	vimHint := "Vim key bindings in every editor; :w saves, :q closes the tab. "
	if isMac {
		vimHint += "A focused Vim editor keeps Vim's ⌃ keys (⌃R redo, not Run)"
	} else {
		vimHint += "A focused Vim editor keeps Ctrl+R, Ctrl+D, Ctrl+U, Ctrl+V, Ctrl+A, Ctrl+X and Ctrl+["
	}
	vimHint += "; other Flint shortcuts keep working."
	out = append(out,
		v.h3("Saving"),
		v.switchRow("autoSave", "Save files when Flint loses focus", "Modified files are written when you switch to another app.",
			a.cur.AutoSave, func(on bool) { a.update(func(s *isettings.Settings) { s.AutoSave = on }) }),
		v.switchRow("formatOnSave", "Format on save", "The file's language server formats it before each save (gofmt through gopls, rustfmt through rust-analyzer, …). Files without a formatter are saved as they are.",
			e.FormatOnSave, func(on bool) { a.update(func(s *isettings.Settings) { s.Editor.FormatOnSave = on }) }),
		v.switchRow("organizeImports", "Organize imports on save", "The language server sorts the file's imports, adds missing ones and removes unused ones before each save, where it offers that.",
			e.OrganizeImportsOnSave, func(on bool) { a.update(func(s *isettings.Settings) { s.Editor.OrganizeImportsOnSave = on }) }),
		v.h3("Keys"),
		v.switchRow("vimMode", "Vim mode", vimHint, e.VimMode, func(on bool) { a.update(func(s *isettings.Settings) { s.Editor.VimMode = on }) }),
	)
	return out
}

// preview is the editor font sample (.settings-preview).
func (v *view) preview(text string) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
			return shell.Card(gtx, v.c("--bg"), v.c("--border"), func(gtx C) D {
				return layout.Inset{Top: 10, Bottom: 10, Left: 12, Right: 12}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return v.k.Text(gtx, strings.ReplaceAll(text, "\t", "    "), controls.TextStyle{Mono: true, Size: 13, Wrap: true})
				})
			})
		})
	}
}

// ---- Terminal (TerminalSection, BackgroundTerminalsSection) ----

func (v *view) terminalPage() []layout.Widget {
	a := v.a
	t := a.cur.Terminal
	def := isettings.Default().Terminal.Font
	out := []layout.Widget{v.h2("Terminal")}
	out = append(out, v.fontRows("terminal", t.Font, def, func(s *isettings.Settings, f isettings.Font) { s.Terminal.Font = f })...)
	out = append(out,
		v.note("Applies to terminals and run consoles (one point smaller there)."),
		v.row("Shell", "The program new terminals start: a path or a name such as pwsh. Automatic: your login shell, or PowerShell on Windows.",
			v.text("terminal.shell", t.Shell, "Automatic", func(s string) string {
				sh := strings.TrimSpace(s)
				return a.check(func(st *isettings.Settings) { st.Terminal.Shell, st.Terminal.ShellArgs = sh, nil })
			}, func(s string) {
				sh := strings.TrimSpace(s)
				a.update(func(st *isettings.Settings) {
					st.Terminal.Shell = sh
					if sh == "" {
						st.Terminal.ShellArgs = []string{}
					}
				})
			})),
		v.row("Arguments", "Empty: the usual ones for that shell (-l, -NoLogo). Needs a shell.",
			v.text("terminal.args", formatShellArgs(t.ShellArgs), "Default", func(s string) string {
				if strings.TrimSpace(s) == "" {
					return ""
				}
				if t.Shell == "" {
					return "Needs a shell."
				}
				args := parseShellArgs(s)
				return a.check(func(st *isettings.Settings) { st.Terminal.ShellArgs = args })
			}, func(s string) {
				args := parseShellArgs(s)
				a.update(func(st *isettings.Settings) { st.Terminal.ShellArgs = args })
			})),
		v.note("Applies to terminals opened from now on."),
		v.h3("Background terminals"),
		v.switchRow("sessions.background", "Keep terminals running when Flint closes",
			`Off by default. When on, terminals run in a separate Flint process: closing the window or quitting leaves them running, and the next start reattaches their tabs. "Quit and Stop Background Sessions" in the menu ends them; closing a tab ends its shell. Agent chats are not kept yet. Takes effect the next time Flint starts.`,
			a.cur.Sessions.Background, func(on bool) { a.update(func(s *isettings.Settings) { s.Sessions.Background = on }) },
			v.restartNote("sessions.background")),
		v.row("Output kept per terminal", "How much recent output a background terminal keeps for the window that reattaches. Applies to terminals started afterwards.",
			v.number("sessions.replay", float64(a.cur.Sessions.ReplayKiB), isettings.MinReplayKiB, isettings.MaxReplayKiB, 256, "KiB", false,
				func(n float64) { a.update(func(s *isettings.Settings) { s.Sessions.ReplayKiB = int(n + 0.5) }) })),
	)
	return out
}

// ---- File Watching (WatchSection, Linux) ----

func (v *view) watchPage() []layout.Widget {
	a := v.a
	saved := strings.Join(a.cur.WatchExclude, "\n")
	return []layout.Widget{
		v.h2("File Watching"),
		v.row("Folders not watched",
			"Folder names, one per line (globs like *.egg-info work). Changes inside them don't refresh the file tree on their own. Dependency folders (node_modules, .venv, Cargo's target…) are never watched. Applies to folders opened after the change.",
			func(gtx C) D {
				return vbox(gtx,
					v.area("watchExclude", saved, "dist\n.cache", func(text string) (func(), string) {
						patterns, invalid := parseLines(text, validWatchExclude, 100)
						if len(invalid) > 0 {
							return nil, "Not allowed: " + strings.Join(invalid, ", ") + " (folder names only: no slashes, leading ! or commas)"
						}
						if strings.Join(patterns, "\n") == saved {
							return nil, ""
						}
						return func() {
							a.update(func(s *isettings.Settings) { s.WatchExclude = append([]string{}, patterns...) })
						}, ""
					}),
					v.restartNote("watchExclude"))
			}),
	}
}

// ---- Usage (UsageSection, PricesField) ----

func (v *view) usagePage() []layout.Widget {
	a := v.a
	u := a.cur.Usage
	set := func(f func(u *isettings.Usage)) { a.update(func(s *isettings.Settings) { f(&s.Usage) }) }
	const usdMax, tokMax = 1_000_000, 1_000_000_000_000
	def := isettings.Default().Usage
	savedPrices := formatPrices(u.Prices)
	return []layout.Widget{
		v.h2("Usage"),
		v.note("Flint counts the tokens (and the cost, when the agent reports it) of every agent turn per day, folder, agent, model and agent task, in usage.json in its configuration folder. Nothing leaves this Mac. See the Usage panel (∑)."),
		v.row("Keep daily totals for", "Older days are dropped.",
			v.number("usage.retention", float64(u.RetentionDays), 7, 3650, 1, "days", false, func(n float64) { set(func(u *isettings.Usage) { u.RetentionDays = int(n + 0.5) }) })),
		v.h3("Budgets"),
		v.note("0 turns a budget off. When one is reached, the chat shows a warning and a notification tells you once per day (or per task)."),
		v.row("Daily budget", "All agent chats of the day. Costs Codex doesn't report count only with a price below.",
			v.number("usage.dailyUsd", u.DailyBudgetUSD, 0, usdMax, 1, "USD", false, func(n float64) { set(func(u *isettings.Usage) { u.DailyBudgetUSD = n }) })),
		v.row("Daily token budget", "Input plus output tokens; cached input only if counted below.",
			v.number("usage.dailyTokens", float64(u.DailyBudgetTokens), 0, tokMax, 100000, "tokens", false, func(n float64) { set(func(u *isettings.Usage) { u.DailyBudgetTokens = int64(n + 0.5) }) })),
		v.row("Budget per agent task", "Everything one agent task's chats used, over the days kept.",
			v.number("usage.taskUsd", u.TaskBudgetUSD, 0, usdMax, 1, "USD", false, func(n float64) { set(func(u *isettings.Usage) { u.TaskBudgetUSD = n }) })),
		v.row("Token budget per agent task", "",
			v.number("usage.taskTokens", float64(u.TaskBudgetTokens), 0, tokMax, 100000, "tokens", false, func(n float64) { set(func(u *isettings.Usage) { u.TaskBudgetTokens = int64(n + 0.5) }) })),
		v.switchRow("usage.cacheReads", "Count cached input in token budgets",
			"Off: token budgets leave out input read from the prompt cache, which a long Claude chat re-reads on every call and which costs a fraction of fresh input.",
			u.CountCacheReads, func(on bool) { set(func(u *isettings.Usage) { u.CountCacheReads = on }) }),
		v.switchRow("usage.pause", "Pause new turns over budget", "A chat over budget doesn't send new messages until you choose Continue anyway in its warning.",
			u.PauseOverBudget, func(on bool) { set(func(u *isettings.Usage) { u.PauseOverBudget = on }) }),
		v.h3("Prices"),
		v.row("Model prices",
			`One "model input output [cacheRead [cacheWrite]]" per line, in USD per million tokens. Claude models have built-in list prices that a line here overrides; add a line for agents that report no cost (Codex). The model name must match the Usage panel. Without a cache-read price, cached tokens are left out of the estimate; without a cache-write price, they cost as input. Costs computed from prices are marked as estimates.`,
			v.area("usage.prices", savedPrices, "gpt-5-codex 1.25 10 0.125", func(text string) (func(), string) {
				prices, invalid := parsePrices(text)
				if len(invalid) > 0 {
					return nil, "Not a price line: " + strings.Join(invalid, ", ")
				}
				if formatPrices(prices) == savedPrices {
					return nil, ""
				}
				return func() { set(func(u *isettings.Usage) { u.Prices = prices }) }, ""
			})),
		v.actions(v.button("usage.reset", "Reset to Defaults", controls.Plain, sameJSONValue(u, def), func() {
			set(func(u *isettings.Usage) { *u = isettings.Default().Usage })
		})),
	}
}

// sameJSONValue: a and b are the same JSON.
func sameJSONValue(a, b any) bool {
	ja, errA := jsonMarshal(a)
	jb, errB := jsonMarshal(b)
	return errA == nil && errB == nil && sameJSON(ja, jb)
}

// ---- CI (CISection) ----

func (v *view) ciPage() []layout.Widget {
	a := v.a
	ci, pr := a.cur.CI, a.cur.PRReview
	def := isettings.Default()
	setCI := func(f func(c *isettings.CI)) { a.update(func(s *isettings.Settings) { f(&s.CI) }) }
	setPR := func(f func(p *isettings.PRReview)) { a.update(func(s *isettings.Settings) { f(&s.PRReview) }) }
	notifyHint := "A desktop notification when your pull request's CI fails or turns green while Flint isn't the active app."
	if !a.cur.NotifyInBackground {
		notifyHint += ` Needs "Tell me when work finishes in the background" (Settings ▸ Agents), which is off.`
	}
	return []layout.Widget{
		v.h2("CI"),
		v.note("Flint follows the checks of your current branch's pull request and of agent tasks' pull requests through GitHub's API (Settings ▸ Accounts); polls are conditional requests, which cost no rate limit while nothing changes. A failing check gets a red CI badge in the status bar and Fix with agent, which puts the failed step's log (redacted) in the agent chat for you to review."),
		v.row("Check again every", "How often your pull request's checks are re-read while some are still running (longer while nothing changes). Nothing is read while no check runs.",
			v.number("ci.poll", float64(ci.PollSeconds), isettings.MinCIPollSeconds, isettings.MaxCIPollSeconds, 1, "s", false, func(n float64) { setCI(func(c *isettings.CI) { c.PollSeconds = int(n + 0.5) }) })),
		v.row("Log lines from the end", "Lines from the end of the failed step that Fix with agent puts in the agent's draft.",
			v.number("ci.tail", float64(ci.LogTailLines), isettings.MinCILogTailLines, isettings.MaxCILogTailLines, 1, "lines", false, func(n float64) { setCI(func(c *isettings.CI) { c.LogTailLines = int(n + 0.5) }) })),
		v.row("Error lines before them", "Test failures, compiler errors and file:line references picked from the rest of the failed step.",
			v.number("ci.errors", float64(ci.LogErrorLines), 0, isettings.MaxCILogErrorLines, 1, "lines", false, func(n float64) { setCI(func(c *isettings.CI) { c.LogErrorLines = int(n + 0.5) }) })),
		v.switchRow("ci.notify", "Tell me when CI fails or passes", notifyHint, ci.Notify, func(on bool) { setCI(func(c *isettings.CI) { c.Notify = on }) }),
		v.h3("Review comments"),
		v.note("Ask agent on a review thread and Address review comments on a pull request put the reviewers' comments (quoted and redacted) and the code they are about in the agent chat for you to review."),
		v.row("Review threads per draft", "Unresolved threads one Address review comments draft carries; the rest are listed at its end for the next round.",
			v.number("pr.threads", float64(pr.MaxThreads), isettings.MinPRReviewThreads, isettings.MaxPRReviewThreads, 1, "threads", false, func(n float64) { setPR(func(p *isettings.PRReview) { p.MaxThreads = int(n + 0.5) }) })),
		v.row("Code around a comment", "Lines before and after a commented line that go into the draft: from the working tree when the pull request's branch is checked out, else from its diff. 0 leaves the code out.",
			v.number("pr.context", float64(pr.ContextLines), 0, isettings.MaxPRReviewContextLines, 1, "lines", false, func(n float64) { setPR(func(p *isettings.PRReview) { p.ContextLines = int(n + 0.5) }) })),
		v.actions(v.button("ci.reset", "Reset to Defaults", controls.Plain, ci == def.CI && pr == def.PRReview, func() {
			a.update(func(s *isettings.Settings) { s.CI, s.PRReview = isettings.Default().CI, isettings.Default().PRReview })
		})),
	}
}

// ---- Agent Context (McpServerSection) ----

func (v *view) agentContextPage() []layout.Widget {
	a := v.a
	m := a.cur.MCPServer
	set := func(f func(m *isettings.MCPServer)) { a.update(func(s *isettings.Settings) { f(&s.MCPServer) }) }
	tool := func(id, label, hint string, on bool, put func(t *isettings.MCPTools, on bool)) layout.Widget {
		return v.row(label, hint, v.toggle("mcp.tool."+id, on, !m.Enabled, func(on bool) { set(func(m *isettings.MCPServer) { put(&m.Tools, on) }) }))
	}
	action := func(id, label, hint string, on bool, put func(t *isettings.MCPActions, on bool)) layout.Widget {
		return v.row(label, hint, v.toggle("mcp.action."+id, on, !m.Enabled, func(on bool) { set(func(m *isettings.MCPServer) { put(&m.Actions, on) }) }))
	}
	return []layout.Widget{
		v.h2("Agent Context"),
		v.switchRow("mcp.enabled", "Share Flint's context with agents", "Agent chats started in Flint can read what Flint knows through MCP tools. The tools under Tools only read.",
			m.Enabled, func(on bool) { set(func(m *isettings.MCPServer) { m.Enabled = on }) }),
		v.h3("Tools"),
		tool("diagnostics", "Diagnostics", "Errors and warnings from the language servers.", m.Tools.Diagnostics, func(t *isettings.MCPTools, on bool) { t.Diagnostics = on }),
		tool("editor", "Open editors and selection", "Which files are open, the active one, and the selected text.", m.Tools.Editor, func(t *isettings.MCPTools, on bool) { t.Editor = on }),
		tool("terminals", "Terminal output", "Recent output printed in the chat's folder by terminals and run consoles. Off by default; the agent asks before each call.", m.Tools.Terminals, func(t *isettings.MCPTools, on bool) { t.Terminals = on }),
		tool("tests", "Test results", "The last test run: totals and failed tests with their output.", m.Tools.Tests, func(t *isettings.MCPTools, on bool) { t.Tests = on }),
		v.row("Terminal lines", "The most lines of one terminal's output an agent gets.",
			v.number("mcp.lines", float64(m.TerminalLines), isettings.MinTerminalLines, isettings.MaxTerminalLines, 10, "", false, func(n float64) { set(func(m *isettings.MCPServer) { m.TerminalLines = int(n + 0.5) }) })),
		v.h3("Actions"),
		v.note(`Tools that do something in Flint for an agent. They are off until you turn them on, and Flint asks you before every call: in the chat when the agent asks there, otherwise in a dialog. "Always allow" and "Do everything" don't apply to them.`),
		action("tests", "Run tests", "run_tests: a Go package, a test file or single tests, in the Tests tab, like the ▶ in the gutter.", m.Actions.Tests, func(t *isettings.MCPActions, on bool) { t.Tests = on }),
		action("run", "Run configurations", "run_configuration starts one of the folder's run configurations in its run tab; get_run_output reads its output.", m.Actions.Run, func(t *isettings.MCPActions, on bool) { t.Run = on }),
		action("http", "Send HTTP requests", "send_http_request: a named request of a .http file in the chat's folder; the response is kept in the file's history.", m.Actions.HTTP, func(t *isettings.MCPActions, on bool) { t.HTTP = on }),
		action("sql", "Run SQL queries", "run_sql_query: one reading statement on a saved connection, only when that connection is read-only.", m.Actions.SQL, func(t *isettings.MCPActions, on bool) { t.SQL = on }),
		action("projects", "Add project items", "add_project_item: writes a new item into the backlog of a project whose folder is trusted, after you approve each one", m.Actions.Projects, func(t *isettings.MCPActions, on bool) { t.Projects = on }),
		v.row("Test wait (seconds)", "How long run_tests waits for a test run before it answers with the results so far.",
			v.number("mcp.wait", float64(m.TestWaitSeconds), isettings.MinTestWaitSeconds, isettings.MaxTestWaitSeconds, 10, "", false, func(n float64) { set(func(m *isettings.MCPServer) { m.TestWaitSeconds = int(n + 0.5) }) })),
		v.actions(v.button("mcp.reset", "Reset to Defaults", controls.Plain, m == isettings.Default().MCPServer, func() {
			set(func(m *isettings.MCPServer) { *m = isettings.Default().MCPServer })
		})),
		v.note("Flint serves these tools on 127.0.0.1 only, with a separate token per chat that ends with the chat: an agent sees only its own folder. Answers are bounded and credentials are redacted. Folders in Restricted Mode get no access. Turning the server or a tool off applies at once. Commit messages and other one-shot runs don't use it."),
	}
}

// ---- Agents (AgentsSection: the agent CLIs, OrchestrationSection,
// NotificationsSection) ----

var cliAgents = []struct{ id, label, modelHint string }{
	{"claude", "Claude Code", "An alias (sonnet, opus) or a full model name."},
	{"codex", "Codex", "A model name such as gpt-5-codex."},
}

var tierLabels = map[string]string{agent.TierFast: "Fast model", agent.TierBalanced: "Balanced model", agent.TierStrong: "Strong model"}

func (v *view) agentsPage() []layout.Widget {
	clis := func() []layout.Widget {
		out := []layout.Widget{v.h2("Agents")}
		for _, c := range cliAgents {
			out = append(out, v.agentRows(c.id, c.label, c.modelHint)...)
		}
		return append(out, v.note("Applies to new chats, commit messages and conflict resolution; running chats keep their settings. Extra arguments go before Flint's own flags, may not change the flags Flint sets (output format, permission prompt, setting sources, sandbox, approvals, model) and are ignored in Restricted Mode."))
	}
	// Other areas' sections (AddSection) go between these by order.
	return v.withSections("agents", []ownSection{
		{AgentsOrderCLIs, clis},
		{AgentsOrderOrchestration, v.orchestrationRows},
		{AgentsOrderNotifications, v.notificationRows},
	})
}

// agentRows are the path, model, tier models and extra arguments of one
// agent CLI (AgentRows): Go checks each value before it is saved.
func (v *view) agentRows(id, label, modelHint string) []layout.Widget {
	a := v.a
	cur := a.cur.Agents[id]
	with := func(change func(x *isettings.AgentSettings)) isettings.AgentSettings {
		x := cur
		x.Args = append([]string{}, cur.Args...)
		x.Tiers = isettings.ModelTiers{}
		for k, t := range cur.Tiers {
			x.Tiers[k] = t
		}
		change(&x)
		return x
	}
	commit := func(x isettings.AgentSettings) {
		a.update(func(s *isettings.Settings) {
			if s.Agents == nil {
				s.Agents = map[string]isettings.AgentSettings{}
			}
			s.Agents[id] = x
		})
	}
	field := func(key, value, placeholder string, multiline bool, change func(x *isettings.AgentSettings, draft string)) layout.Widget {
		return v.checked("agent."+id+"."+key, value, placeholder, multiline,
			func(draft string) string {
				return a.b.CheckAgent(id, with(func(x *isettings.AgentSettings) { change(x, draft) }))
			},
			func(draft string) { commit(with(func(x *isettings.AgentSettings) { change(x, draft) })) })
	}
	out := []layout.Widget{
		v.h3(label),
		v.row("Path", "Empty looks up "+id+" on your login shell's PATH; otherwise a command name or an absolute path.",
			field("path", cur.Path, id, false, func(x *isettings.AgentSettings, d string) { x.Path = d })),
		v.row("Model", "Empty uses the CLI's default. "+modelHint,
			field("model", cur.Model, "CLI default", false, func(x *isettings.AgentSettings, d string) { x.Model = d })),
	}
	defaults := agent.DefaultTiers(agent.Kind(id))
	for _, tier := range agent.Tiers() {
		fallback := defaults[tier]
		model, set := cur.Tiers[tier]
		cleared := set && model == ""
		placeholder := "Model above"
		if fallback != "" && !cleared {
			placeholder = fallback
		}
		var hint string
		if cleared {
			hint = "For defined agents with model: " + tier + `. Set to "" in settings.json, so they use the model above.`
		} else {
			uses := fallback
			if uses == "" {
				uses = "the model above"
			}
			hint = "For defined agents with model: " + tier + ". Empty uses " + uses + "."
		}
		tier := tier
		out = append(out, v.row(tierLabels[tier], hint, field("tier."+tier, model, placeholder, false, func(x *isettings.AgentSettings, d string) {
			if d == "" {
				delete(x.Tiers, tier)
			} else {
				x.Tiers[tier] = d
			}
		})))
	}
	argsPlaceholder := "--add-dir\n/Users/me/notes"
	if id == "codex" {
		argsPlaceholder = "-c\nmodel_reasoning_effort=high"
	}
	out = append(out, v.row("Extra arguments", "One per line.",
		field("args", strings.Join(cur.Args, "\n"), argsPlaceholder, true, func(x *isettings.AgentSettings, d string) { x.Args = parseArgs(d) })))
	isDefault := cur.Path == "" && cur.Model == "" && len(cur.Args) == 0 && len(cur.Tiers) == 0
	if !isDefault {
		out = append(out, v.actions(v.button("agent."+id+".reset", "Reset "+label+" to Defaults", controls.Plain, false, func() {
			commit(isettings.AgentSettings{Args: []string{}, Tiers: isettings.ModelTiers{}})
		})))
	}
	return out
}

// checkedField is CheckedField: a field whose value Go checks before it is
// saved; the reason a draft is refused shows under it.
type checkedField struct {
	in       controls.Input
	ta       controls.TextArea
	value    string
	init     bool
	focused  bool
	err      string
	checking int
}

func (v *view) checked(id, value, placeholder string, multiline bool, check func(string) string, commit func(string)) layout.Widget {
	return func(gtx C) D {
		f := get[checkedField](v, id)
		text := func() string {
			if multiline {
				return f.ta.Text()
			}
			return f.in.Text()
		}
		setText := func(s string) {
			if multiline {
				f.ta.SetText(s)
			} else {
				f.in.SetText(s)
			}
		}
		if !f.init || value != f.value {
			setText(value)
			f.init, f.value, f.err = true, value, ""
		}
		var d D
		if multiline {
			d = width(420, func(gtx C) D {
				return f.ta.Layout(gtx, v.k, controls.TextAreaProps{Size: controls.SM, Mono: true, Placeholder: placeholder, Error: f.err})
			})(gtx)
		} else {
			d = width(420, func(gtx C) D {
				return f.in.Layout(gtx, v.k, controls.InputProps{Size: controls.SM, Mono: true, Placeholder: placeholder, Error: f.err})
			})(gtx)
		}
		doCommit := func() {
			next := text()
			if !multiline {
				next = strings.TrimSpace(next)
			}
			if next == value {
				f.err = ""
				return
			}
			f.checking++
			seq := f.checking
			shell.Go(v.a.s, func() (string, error) { return check(next), nil }, func(reason string, _ error) {
				if seq != f.checking {
					return
				}
				f.err = reason
				if reason == "" {
					commit(next)
				}
			})
		}
		if !multiline {
			if _, ok := f.in.Submitted(); ok {
				doCommit()
			}
			if f.in.Cancelled() {
				setText(value)
			}
		}
		var focused bool
		if multiline {
			focused = f.ta.Focused(gtx)
		} else {
			focused = f.in.Focused(gtx)
		}
		if f.focused && !focused {
			doCommit()
		}
		f.focused = focused
		return d
	}
}

func (v *view) orchestrationRows() []layout.Widget {
	a := v.a
	o := a.cur.Orchestration
	set := func(f func(o *isettings.Orchestration)) {
		a.update(func(s *isettings.Settings) { f(&s.Orchestration) })
	}
	n := func(id, label, hint, suffix string, value, hi int, put func(o *isettings.Orchestration, n int)) layout.Widget {
		return v.row(label, hint, v.number("orch."+id, float64(value), 1, float64(hi), 1, suffix, false, func(f float64) {
			set(func(o *isettings.Orchestration) { put(o, int(f+0.5)) })
		}))
	}
	return []layout.Widget{
		v.h3("Agent orchestration"),
		v.switchRow("orch.enabled", "Let agents start and direct agents",
			"Off by default. When on, an agent in a trusted folder can start other agents there, send them messages and read their output through Flint's MCP server (which must be on). The first time a chat does, Flint asks you once; what it sends appears in the other chats, redacted, without a preview.",
			o.Enabled, func(on bool) { set(func(o *isettings.Orchestration) { o.Enabled = on }) }),
		n("children", "Agents per chat", "How many agents one chat may have started at a time.", "agents", o.MaxChildren, isettings.MaxOrchestrationChildren, func(o *isettings.Orchestration, n int) { o.MaxChildren = n }),
		n("depth", "Levels deep", "How many levels of agents may start agents: 1 lets your chat start agents that cannot start any.", "levels", o.MaxDepth, isettings.MaxOrchestrationDepth, func(o *isettings.Orchestration, n int) { o.MaxDepth = n }),
		n("wait", "Longest wait", "Caps one wait_for_agent call (Flint's MCP server never holds a call longer than 10 minutes).", "s", o.MaxWaitSeconds, isettings.MaxOrchestrationWait, func(o *isettings.Orchestration, n int) { o.MaxWaitSeconds = n }),
		n("lines", "Output lines", "Most lines read_agent_output returns, redacted.", "lines", o.OutputLines, isettings.MaxOrchestrationOutputLines, func(o *isettings.Orchestration, n int) { o.OutputLines = n }),
		n("turns", "Turns without you", "Most turns agents may start in each other (messages, first prompts, notices) before you write in one of their chats again. Past it they are told to stop and report to you.", "turns", o.MaxAutoTurns, isettings.MaxOrchestrationAutoTurns, func(o *isettings.Orchestration, n int) { o.MaxAutoTurns = n }),
		v.switchRow("orch.notify", "Tell a chat when its agents need it", "When an agent a chat started waits for approval, fails or finishes, Flint sends that chat one short message with the agent's last lines, so it need not poll.",
			o.NotifyParent, func(on bool) { set(func(o *isettings.Orchestration) { o.NotifyParent = on }) }),
	}
}

// notificationStatusLabel is lib/attention.ts' label of a status.
func notificationStatusLabel(state string) string {
	switch state {
	case "allowed":
		return "Allowed"
	case "denied":
		return "Not allowed by the system"
	case "failed":
		return "Allowed, but the last one was not delivered"
	case "unavailable":
		return "Not available"
	}
	return "Unknown"
}

// notifyState is NotificationsSection's: the system's status and the test.
type notifyState struct {
	status     *NotificationStatus
	testing    bool
	testResult string
}

func (a *Area) loadNotificationStatus() {
	shell.Go(a.s, func() (NotificationStatus, error) { return a.b.Status(), nil }, func(st NotificationStatus, _ error) {
		a.view.notify.status = &st
	})
}

func (a *Area) testNotification() {
	n := &a.view.notify
	n.testing, n.testResult = true, ""
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Test() }, func(_ struct{}, err error) {
		n.testing = false
		if err != nil {
			n.testResult = "Not delivered: " + err.Error()
		} else {
			n.testResult = "Sent: it shows like this when an agent needs you."
		}
		a.loadNotificationStatus()
	})
}

func (v *view) notificationRows() []layout.Widget {
	a := v.a
	n := &v.notify
	badge := ""
	if isMac {
		badge = " and a count on the Dock icon"
	}
	approvalHint := "Also a desktop notification when an agent asks for approval (in a chat, or an agent CLI in a terminal) or Flint asks you a question in a dialog (an agent's action, an agent directing others, a project's start): at once in the background, or when you leave Flint while it still waits. It counts on the badge until you answer."
	if !a.cur.NotifyInBackground {
		approvalHint += ` Needs "Tell me when work finishes in the background", which is off.`
	}
	statusHint := ""
	if n.status != nil {
		statusHint = n.status.Detail
	}
	if statusHint == "" && !isMac {
		statusHint = "Linux has no Dock badge, so nothing counts what waits for you while Flint is in the background. In Flint, the ✦ Agents button counts the agents that need you (waiting, failed, or finished while you were in another tab); Flint's own questions are dialogs and are not in that count."
	}
	statusText := "Checking…"
	if n.status != nil {
		statusText = notificationStatusLabel(n.status.State)
	}
	return []layout.Widget{
		v.h3("Notifications"),
		v.switchRow("notify.background", "Tell me when work finishes in the background",
			"A desktop notification"+badge+" when an agent's turn, a run, tests, CI or a project's automatic start finish or fail while Flint isn't the active app. Off: nothing is sent and there is no badge; a budget warning waits until you are back.",
			a.cur.NotifyInBackground, func(on bool) { a.update(func(s *isettings.Settings) { s.NotifyInBackground = on }) }),
		v.switchRow("notify.approval", "Tell me when an agent waits for my approval", approvalHint,
			a.cur.NotifyOnApproval, func(on bool) { a.update(func(s *isettings.Settings) { s.NotifyOnApproval = on }) }),
		v.row("Desktop notifications", statusHint, func(gtx C) D { return v.k.Text(gtx, statusText, controls.TextStyle{Size: 13}) }),
		v.actions(v.button("notify.test", "Send Test Notification", controls.Plain, n.testing, a.testNotification), v.muted(n.testResult)),
	}
}

// ---- Import (ImportSection) ----

func (v *view) importPage() []layout.Widget {
	return []layout.Widget{
		v.h2("Import"),
		v.note("Bring your fonts, auto-save, keyboard shortcuts, color theme and Vim extension over from Visual Studio Code, Cursor or VSCodium. You see everything that would change, and what is skipped and why, before anything is saved."),
		v.actions(v.button("import.open", "Import from VS Code…", controls.Plain, false, v.a.OpenImport)),
	}
}
