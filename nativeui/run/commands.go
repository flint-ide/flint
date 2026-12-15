package run

import (
	"image/color"
	"path"

	"flint/internal/runconfig"
	"flint/internal/testrun"
	"flint/nativeui/shell"
)

// registerCommands registers the run, test, profile and debug commands of
// commands/featureCommands.ts with their ids, so the default keys
// (shell.DefaultKeys) and the user's keymap apply.
func (a *Area) registerCommands() {
	testFile := func() bool { return TestLang(a.activeFile()) != "" }
	goTestFile := func() bool { return TestLang(a.activeFile()) == testrun.LangGo }
	hasSelected := func() bool { _, ok := a.Selected(); return ok }
	a.s.Commands.RegisterAll(
		// runCommands
		shell.Command{ID: "run.selected", Title: "Run", Category: "Run", Keywords: "start launch configuration",
			When: hasSelected, Run: a.RunSelected},
		shell.Command{ID: "run.context", Title: "Run Test at Cursor", Category: "Run", Keywords: "test context", Run: a.RunContext},
		shell.Command{ID: "run.rerun", Title: "Rerun", Category: "Run", Keywords: "restart again",
			When: func() bool { return a.lastKey != "" }, Run: func() { a.Rerun("") }},
		shell.Command{ID: "run.stop", Title: "Stop", Category: "Run", Keywords: "kill terminate",
			When: a.currentRunning, Run: func() { a.Stop("") }},
		shell.Command{ID: "run.edit", Title: "Edit Configurations…", Category: "Run", Keywords: "run.json settings",
			When: hasSelected, Run: a.EditSelected},
		shell.Command{ID: "run.new", Title: "Add Configuration…", Category: "Run", Keywords: "new run.json",
			Run: func() { a.NewConfig(runconfig.TypeCommand) }},
		shell.Command{ID: "test.file", Title: "Run Tests in File", Category: "Run", When: testFile,
			Run: func() { a.RunTestsInFile(a.activeFile()) }},
		shell.Command{ID: "test.package", Title: "Run Package Tests", Category: "Run", Keywords: "directory folder", When: testFile,
			Run: func() { a.RunTestsInPackage(a.activeFile()) }},
		shell.Command{ID: "test.rerunFailed", Title: "Rerun Failed Tests", Category: "Run", When: a.hasFailures, Run: a.RerunFailedTests},
		shell.Command{ID: "test.fixWithAgent", Title: "Fix Failed Tests with Agent", Category: "Agent", Keywords: "claude codex tests",
			When: a.hasFailures, Run: func() { a.FixFailedTestsWithAgent(false) }},
		shell.Command{ID: "run.fixExitWithAgent", Title: "Fix Failed Run with Agent", Category: "Agent", Keywords: "claude codex exit code crash build",
			When: func() bool { return a.fixableRunKey() != "" }, Run: func() { a.FixRunExitWithAgent("", false) }},

		// profileCommands
		shell.Command{ID: "profile.testsInFile", Title: "Profile Tests in File", Category: "Profile", Keywords: "pprof cpu memory flame graph",
			When: goTestFile, Run: func() { a.ProfileTestsInFile(a.activeFile()) }},
		shell.Command{ID: "profile.package", Title: "Profile Package Tests", Category: "Profile", Keywords: "pprof cpu memory flame graph",
			When: goTestFile, Run: func() { a.ProfileTestsInPackage(a.activeFile()) }},
		shell.Command{ID: "profile.selected", Title: "Profile", Category: "Profile", Keywords: "pprof cpu flame graph configuration profileURL",
			When: func() bool { c, ok := a.Selected(); return ok && !a.isProfiling(ConfigKey(a.root, c.ID)) }, Run: a.ProfileSelected},
		shell.Command{ID: "profile.cancel", Title: "Cancel Profiling", Category: "Profile", Keywords: "pprof stop",
			When: func() bool { return a.isProfiling("") }, Run: func() { a.cancelProfiling("") }},
		shell.Command{ID: "profile.open", Title: "Open Profile File…", Category: "Profile", Keywords: "pprof flame graph .pprof", Run: a.OpenProfileFile},

		// debugCommands
		shell.Command{ID: "debug.selected", Title: "Debug", Category: "Debug", Keywords: "dlv delve debugpy python js-debug node breakpoint launch",
			When: func() bool { c, ok := a.Selected(); return ok && a.canDebug(c) }, Run: a.DebugSelected},
		shell.Command{ID: "debug.testsInFile", Title: "Debug Tests in File", Category: "Debug", Keywords: "dlv delve js-debug node jest vitest",
			When: func() bool { return testFile() && CanDebugTests(a.activeFile()) }, Run: func() { a.DebugTestsInFile(a.activeFile()) }},
		shell.Command{ID: "debug.file", Title: "Debug File", Category: "Debug", Keywords: "python debugpy node js-debug pytest extension debugger breakpoint",
			When: func() bool { return CanDebugFile(a.activeFile()) }, Run: func() { a.DebugFile(a.activeFile()) }},
		shell.Command{ID: "debug.resume", Title: "Resume Program", Category: "Debug", Keywords: "continue", When: a.isPaused, Run: func() { a.DebugStep("continue") }},
		shell.Command{ID: "debug.stepOver", Title: "Step Over", Category: "Debug", Keywords: "next", When: a.isPaused, Run: func() { a.DebugStep("next") }},
		shell.Command{ID: "debug.stepInto", Title: "Step Into", Category: "Debug", When: a.isPaused, Run: func() { a.DebugStep("stepIn") }},
		shell.Command{ID: "debug.stepOut", Title: "Step Out", Category: "Debug", When: a.isPaused, Run: func() { a.DebugStep("stepOut") }},
		shell.Command{ID: "debug.pause", Title: "Pause Program", Category: "Debug", Keywords: "break",
			When: func() bool { return a.dbg.session != nil && a.dbg.session.status == statusRunning }, Run: func() { a.DebugStep("pause") }},
		shell.Command{ID: "debug.stop", Title: "Stop Debugging", Category: "Debug", Keywords: "kill terminate", When: a.isDebugging, Run: a.StopDebug},
		shell.Command{ID: "debug.toggleBreakpoint", Title: "Toggle Line Breakpoint", Category: "Debug",
			When: func() bool { return CanSetBreakpoints(a.activeFile()) }, Run: a.ToggleBreakpointAtCursor},
		shell.Command{ID: "debug.clearBreakpoints", Title: "Remove All Breakpoints", Category: "Debug",
			When: func() bool { return len(a.dbg.breakpoints) > 0 }, Run: func() { a.SetAllBreakpoints(BreakpointMap{}) }},
	)
}

// addTitleItems adds the title bar's run widget (RunWidget.tsx): the
// configuration selector, Run / Rerun, Debug and Stop. They show while a
// folder is open.
func (a *Area) addTitleItems() {
	s := a.s
	open := func() bool {
		a.follow() // the configurations follow the active tab's folder
		return a.root != ""
	}
	selectedKey := func() string {
		if c, ok := a.Selected(); ok && a.root != "" {
			return ConfigKey(a.root, c.ID)
		}
		return ""
	}
	running := func() bool {
		sess := a.sessions[selectedKey()]
		return sess != nil && sess.running
	}
	name := func() string {
		if c, ok := a.Selected(); ok {
			return c.Name
		}
		return "configuration"
	}
	s.AddTitleItem(shell.BarItem{ID: "run.config", Side: shell.Right, Order: 10,
		Text: func() string {
			if !open() {
				return ""
			}
			if c, ok := a.Selected(); ok {
				return c.Name
			}
			return "Add Configuration…"
		},
		Draw: s.KindDraw("run"), IconSize: 16, Caret: true, Color: func() string { return "--fg" },
		Busy: running,
		Extra: func() string {
			if ws := s.Workspace(); len(ws.Roots) > 1 {
				return rootLabel(ws.Roots, a.root)
			}
			return ""
		},
		Tooltip: func() string {
			if ws := s.Workspace(); len(ws.Roots) > 1 {
				return "Run configurations of " + rootLabel(ws.Roots, a.root)
			}
			return "Run configurations"
		},
		OnClick: a.OpenConfigMenu,
	})
	s.AddTitleItem(shell.BarItem{ID: "run.start", Side: shell.Right, Order: 11,
		Hidden: func() bool { return !open() },
		Draw: func(gtx shell.C, px int, col color.NRGBA) shell.D {
			if running() {
				return s.ToolDraw("rerun")(gtx, px, col)
			}
			return s.ToolDraw("play")(gtx, px, col)
		},
		Tooltip: func() string {
			verb := "Run"
			if running() {
				verb = "Rerun"
			}
			return verb + " '" + name() + "' (" + s.KeyHint("run.selected") + ")"
		},
		OnClick: a.RunSelected,
	})
	s.AddTitleItem(shell.BarItem{ID: "run.debug", Side: shell.Right, Order: 12,
		Hidden:   func() bool { return !open() },
		Draw:     s.ToolDraw("debug"),
		Disabled: func() bool { return !a.selectedDebuggable() },
		Tooltip: func() string {
			if a.selectedDebuggable() {
				return "Debug '" + name() + "' (" + s.KeyHint("debug.selected") + ")"
			}
			return NotDebuggableHint
		},
		OnClick: a.DebugSelected,
	})
	s.AddTitleItem(shell.BarItem{ID: "run.stopAll", Side: shell.Right, Order: 13, Gap: 8,
		Hidden: func() bool { return !open() },
		Draw:   s.ToolDraw("stop"),
		Color: func() string {
			if a.stopKey(selectedKey()) == "" {
				return ""
			}
			return "--danger"
		},
		Disabled: func() bool { return a.stopKey(selectedKey()) == "" },
		Tooltip:  func() string { return "Stop (" + s.KeyHint("run.stop") + ")" },
		OnClick: func() {
			if k := a.stopKey(selectedKey()); k != "" {
				a.Stop(k)
			}
		},
	})
}

// stopKey is what the title bar's Stop stops: the selected
// configuration's process, else the run in front.
func (a *Area) stopKey(selected string) string {
	if sess := a.sessions[selected]; sess != nil && sess.running {
		return selected
	}
	k := a.currentKey()
	if sess := a.sessions[k]; sess != nil && sess.running {
		return k
	}
	return ""
}

// selectedDebuggable: the selected configuration's capabilities say it
// debugs (RunWidget.tsx debuggable).
func (a *Area) selectedDebuggable() bool {
	c, ok := a.Selected()
	if !ok {
		return false
	}
	caps, ok := a.capabilities(c.ID)
	return ok && caps.Debug
}

func rootLabel(roots []string, root string) string {
	labels := shell.RootLabels(roots)
	for i, r := range roots {
		if r == root {
			return labels[i]
		}
	}
	return path.Base(root)
}

// OpenConfigMenu opens the configuration selector's menu (RunWidget.tsx
// items): the configurations, editing, profiling, the active test file's
// actions and Rerun Failed Tests.
func (a *Area) OpenConfigMenu() {
	anchor := a.s.BarAnchor()
	a.loadConfigs(a.root, func() {
		a.s.OpenDropdown(a.configMenu(), shell.MenuOptions{Anchor: anchor, MinWidth: 320, Filter: true,
			Placeholder: "Filter configurations…"})
	})
}

func (a *Area) configMenu() []shell.MenuItem {
	var items []shell.MenuItem
	sel, hasSel := a.Selected()
	if ws := a.s.Workspace(); len(ws.Roots) > 1 && a.root != "" {
		items = append(items, shell.MenuItem{Label: "Configurations of " + rootLabel(ws.Roots, a.root), Section: true})
	}
	if a.cur.loadError != "" {
		items = append(items, shell.MenuItem{Label: ".flint/run.json: " + a.cur.loadError, Section: true})
	}
	item := func(c runconfig.Config) shell.MenuItem {
		root := a.root
		return shell.MenuItem{Label: c.Name, Hint: Describe(c), Checked: hasSel && c.ID == sel.ID, Keywords: string(c.Type),
			Run: func() { a.Select(c.ID, root) }}
	}
	for _, c := range a.cur.saved {
		items = append(items, item(c))
	}
	if len(a.cur.detected) > 0 {
		items = append(items, shell.MenuItem{Label: "Detected", Section: true})
		for _, c := range a.cur.detected {
			items = append(items, item(c))
		}
	}
	items = append(items, shell.MenuItem{Separator: true},
		shell.MenuItem{Label: "Edit Configuration…", Disabled: !hasSel, Run: a.EditSelected})
	if hasSel {
		key := ConfigKey(a.root, sel.ID)
		if a.isProfiling(key) {
			items = append(items, shell.MenuItem{Label: "Cancel Profiling '" + sel.Name + "'", Run: func() { a.cancelProfiling(key) }})
		} else {
			hint := "needs a Profile URL (net/http/pprof)"
			if caps, ok := a.capabilities(sel.ID); ok && caps.Profile {
				hint = "CPU via profileURL"
			}
			items = append(items, shell.MenuItem{Label: "Profile '" + sel.Name + "'", Hint: hint, Run: a.ProfileSelected})
		}
	}
	items = append(items, shell.MenuItem{Label: "Add Configuration…", Run: func() { a.NewConfig(runconfig.TypeCommand) }})
	if f := a.activeFile(); TestLang(f) != "" {
		base := path.Base(f)
		goFile := TestLang(f) == testrun.LangGo
		pkg := "Run All Tests"
		if goFile {
			pkg = "Run Package Tests"
		}
		items = append(items,
			shell.MenuItem{Label: "Tests", Section: true},
			shell.MenuItem{Label: "Run Tests in " + base, Keys: a.s.KeyHint("run.context"), Run: func() { a.RunTestsInFile(f) }},
			shell.MenuItem{Label: pkg, Run: func() { a.RunTestsInPackage(f) }},
			shell.MenuItem{Label: "Debug Tests in " + base, Run: func() { a.DebugTestsInFile(f) }},
		)
		if goFile {
			items = append(items,
				shell.MenuItem{Label: "Profile Tests in " + base, Hint: "CPU + memory", Run: func() { a.ProfileTestsInFile(f) }},
				shell.MenuItem{Label: "Profile Package Tests", Run: func() { a.ProfileTestsInPackage(f) }},
			)
		}
	}
	if f := a.activeFile(); CanDebugFile(f) {
		items = append(items, shell.MenuItem{Label: path.Base(f), Section: true},
			shell.MenuItem{Label: "Debug " + path.Base(f), Hint: DebuggerLabels[BuiltinDebugger(f)], Run: func() { a.DebugFile(f) }})
	}
	if a.hasFailures() {
		items = append(items, shell.MenuItem{Label: "Rerun Failed Tests", Run: a.RerunFailedTests})
	}
	return items
}

// TestMarkMenu is the menu of a test marker (store/testMenu.ts): run,
// debug and profile the test, or the file and package at the file mark
// (a right click on a test's ▶, gutter.go).
func (a *Area) TestMarkMenu(p string, m testrun.Mark) []shell.MenuItem {
	goFile := TestLang(p) == testrun.LangGo
	file := path.Base(p)
	jsHint := ""
	if !goFile {
		jsHint = "js-debug"
	}
	if m.Kind == "file" {
		pkg := "Run All Tests"
		if goFile {
			pkg = "Run Package Tests"
		}
		items := []shell.MenuItem{
			{Label: "Run Tests in " + file, Run: func() { a.RunTestsInFile(p) }},
			{Label: pkg, Run: func() { a.RunTestsInPackage(p) }},
			{Label: "Debug Tests in " + file, Hint: jsHint, Run: func() { a.DebugTestMark(p, m) }},
		}
		if goFile {
			items = append(items, shell.MenuItem{Separator: true},
				shell.MenuItem{Label: "Profile Tests in " + file, Hint: "CPU + memory", Run: func() { a.ProfileTestsInFile(p) }},
				shell.MenuItem{Label: "Profile Package Tests", Run: func() { a.ProfileTestsInPackage(p) }})
		}
		return items
	}
	items := []shell.MenuItem{
		{Label: "Run " + m.Name, Run: func() { a.RunTestAt(p, m.Name) }},
		{Label: "Debug " + m.Name, Hint: jsHint, Run: func() { a.DebugTestMark(p, m) }},
	}
	if goFile {
		items = append(items, shell.MenuItem{Label: "Profile " + m.Name, Hint: "CPU + memory", Run: func() { a.ProfileTestAt(p, m.Name) }})
	}
	return items
}
