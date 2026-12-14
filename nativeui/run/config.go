package run

import (
	"image"
	"slices"
	"strings"

	"gioui.org/layout"
	"gioui.org/widget"

	"flint/internal/runconfig"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// configTypes are the dialog's types (RunConfigDialog.tsx TYPES).
var configTypes = []controls.Option{
	{Value: string(runconfig.TypeCommand), Label: "Command", Hint: "program or shell line"},
	{Value: string(runconfig.TypeGo), Label: "Go", Hint: "go build + run"},
	{Value: string(runconfig.TypeNpm), Label: "npm script", Hint: "package.json"},
	{Value: string(runconfig.TypePython), Label: "Python", Hint: "script or module"},
	{Value: string(runconfig.TypeMake), Label: "Make", Hint: "Makefile target"},
}

// configEditor creates or edits a run configuration, saved to
// .flint/run.json and validated in Go (RunConfigDialog.tsx). The web UI
// shows it as a modal dialog; here it is a tab (ConfigTab).
type configEditor struct {
	a *Area
	// orig is the configuration as opened; replaces the id it replaces
	// ("" for a new one: detected configurations are saved as new).
	orig     runconfig.Config
	replaces string
	root     string

	name, command, args, pkg, buildFlags, script, module, program, target controls.Input
	cwd, before, profileURL                                               controls.Input
	env                                                                   controls.TextArea
	typ                                                                   controls.Select
	python                                                                controls.Segment

	deleteB, cancelB, saveRunB, saveB controls.Button

	busy bool
	err  string
	list widget.List
}

// EditSelected opens the editor for the selected configuration
// (editRunConfig), or for a new one.
func (a *Area) EditSelected() {
	if c, ok := a.Selected(); ok {
		a.EditConfig(c)
		return
	}
	a.NewConfig(runconfig.TypeCommand)
}

// EditConfig opens the editor for c; a detected one is saved as new.
func (a *Area) EditConfig(c runconfig.Config) {
	replaces := c.ID
	if IsDetected(c) {
		replaces = ""
	}
	a.openEditor(c, replaces)
}

// NewConfig opens the editor for a new configuration of type t.
func (a *Area) NewConfig(t runconfig.Type) {
	a.openEditor(runconfig.Config{Type: t}, "")
}

func (a *Area) openEditor(c runconfig.Config, replaces string) {
	e := &configEditor{a: a, orig: c, replaces: replaces, root: a.root}
	e.list.Axis = layout.Vertical
	e.name.SetText(c.Name)
	e.command.SetText(c.Command)
	e.args.SetText(JoinArgs(c.Args))
	e.pkg.SetText(c.Package)
	e.buildFlags.SetText(JoinArgs(c.BuildFlags))
	e.script.SetText(c.Script)
	e.module.SetText(c.Module)
	e.program.SetText(c.Program)
	e.target.SetText(c.Target)
	e.cwd.SetText(c.Cwd)
	e.before.SetText(c.Before)
	e.profileURL.SetText(c.ProfileURL)
	e.env.SetText(FormatEnv(c.Env))
	t := c.Type
	if t == "" {
		t = runconfig.TypeCommand
	}
	e.typ.Value = string(t)
	e.python.Value = "script"
	if c.Module != "" {
		e.python.Value = "module"
	}
	a.editing = e
	title := "New run configuration"
	switch {
	case replaces != "":
		title = "Edit " + c.Name
	case c.Name != "":
		title = "Save " + c.Name
	}
	if _, ok := a.s.Tab(ConfigTab); ok {
		a.s.CloseTab(ConfigTab)
	}
	a.s.OpenTab(shell.Tab{ID: ConfigTab, Kind: ConfigTabKind, Title: title, Content: e})
}

// closeEditor closes the editor (closeRunConfigDialog).
func (a *Area) closeEditor() {
	a.editing = nil
	if _, ok := a.s.Tab(ConfigTab); ok {
		a.s.CloseTab(ConfigTab)
	}
}

// Dispose forgets the editor when its tab closes.
func (e *configEditor) Dispose() {
	if e.a.editing == e {
		e.a.editing = nil
	}
}

// Build is the configuration as saved: only the fields its type uses.
func (e *configEditor) Build() runconfig.Config {
	t := runconfig.Type(e.typ.Value)
	list := func(s string) []string {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return SplitArgs(s)
	}
	env := ParseEnv(e.env.Text())
	c := runconfig.Config{
		ID:         e.orig.ID,
		Name:       strings.TrimSpace(e.name.Text()),
		Type:       t,
		Cwd:        strings.TrimSpace(e.cwd.Text()),
		Before:     strings.TrimSpace(e.before.Text()),
		Debug:      e.orig.Debug,
		ProfileURL: strings.TrimSpace(e.profileURL.Text()),
	}
	if len(env) > 0 {
		c.Env = env
	}
	if t != runconfig.TypeMake {
		c.Args = list(e.args.Text())
	}
	module := e.python.Value == "module"
	switch t {
	case runconfig.TypeCommand:
		c.Command = e.command.Text()
	case runconfig.TypeGo:
		c.Package = e.pkg.Text()
		c.BuildFlags = list(e.buildFlags.Text())
	case runconfig.TypeNpm:
		c.Script = e.script.Text()
	case runconfig.TypeMake:
		c.Target = e.target.Text()
	case runconfig.TypePython:
		if module {
			c.Module = strings.TrimSpace(e.module.Text())
		} else {
			c.Program = strings.TrimSpace(e.program.Text())
		}
	}
	return c
}

// save writes the configuration; andRun runs it once saved.
func (e *configEditor) save(andRun bool) {
	e.busy, e.err = true, ""
	a := e.a
	a.saveConfig(e.root, e.Build(), e.replaces, func(stored runconfig.Config, err error) {
		e.busy = false
		if err != nil {
			e.err = err.Error()
			return
		}
		a.closeEditor()
		if andRun {
			a.RunConfiguration(stored, e.root, nil)
		}
	})
}

// saveConfig writes c into root's .flint/run.json, replacing replaces, and
// selects it (saveRunConfig).
func (a *Area) saveConfig(root string, c runconfig.Config, replaces string, done func(runconfig.Config, error)) {
	if root == "" {
		done(runconfig.Config{}, errNoFolder)
		return
	}
	saved := a.loaded[root].saved
	list := slices.Clone(saved)
	index := -1
	if replaces != "" {
		for i, s := range list {
			if s.ID == replaces {
				list[i], index = c, i
			}
		}
	}
	if index < 0 {
		list = append(list, c)
		index = len(list) - 1
	}
	shell.Go(a.s, func() ([]runconfig.Config, error) { return a.b.SaveConfigs(root, list) }, func(res []runconfig.Config, err error) {
		if err != nil {
			done(runconfig.Config{}, err)
			return
		}
		var stored runconfig.Config
		if index < len(res) {
			stored = res[index]
		} else if len(res) > 0 {
			stored = res[len(res)-1]
		}
		l := a.loaded[root]
		l.saved = res
		a.loaded[root] = l
		if a.root == root {
			a.cur.saved = res
		}
		a.Select(stored.ID, root)
		a.loadConfigs(root, nil) // capabilities and detection
		done(stored, nil)
	})
}

// deleteConfig removes id from root's .flint/run.json (deleteRunConfig).
func (a *Area) deleteConfig(root, id string, done func(error)) {
	saved := slices.DeleteFunc(slices.Clone(a.loaded[root].saved), func(c runconfig.Config) bool { return c.ID == id })
	shell.Go(a.s, func() ([]runconfig.Config, error) { return a.b.SaveConfigs(root, saved) }, func(res []runconfig.Config, err error) {
		if err == nil {
			l := a.loaded[root]
			l.saved = res
			a.loaded[root] = l
			if a.root == root {
				a.cur.saved = res
			}
			if a.selected[root] == id {
				a.Select("", root)
			}
		}
		done(err)
	})
}

type errString string

func (e errString) Error() string { return string(e) }

const errNoFolder = errString("No folder open")

func (e *configEditor) remove() {
	a := e.a
	a.s.Confirm("Delete the run configuration "+e.orig.Name+"?", "Delete", func(ok bool) {
		if !ok {
			return
		}
		a.deleteConfig(e.root, e.replaces, func(err error) {
			if err != nil {
				e.err = err.Error()
				return
			}
			a.closeEditor()
		})
	})
}

// Layout draws the form.
func (e *configEditor) Layout(gtx C) D {
	a := e.a
	k := a.kit
	shell.Fill(gtx, a.s.Color("--bg-editor"), image.Rectangle{Max: gtx.Constraints.Max})
	t := runconfig.Type(e.typ.Value)
	module := e.python.Value == "module"
	in := func(f *controls.Input, label, placeholder string) layout.Widget {
		return func(gtx C) D {
			return f.Layout(gtx, k, controls.InputProps{Size: controls.SM, Label: label, Placeholder: placeholder})
		}
	}
	pair := func(l, r layout.Widget) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Spacing: layout.SpaceBetween}.Layout(gtx,
				layout.Flexed(1, l), gap(12), layout.Flexed(1, r))
		}
	}
	var rows []layout.Widget
	rows = append(rows, pair(in(&e.name, "Name", "Server"), func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D { return a.label(gtx, "Type", "--fg", 14) }),
			layout.Rigid(layout.Spacer{Height: 6}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return e.typ.Layout(gtx, k, controls.SelectProps{Options: configTypes, Size: controls.SM})
			}))
	}))
	switch t {
	case runconfig.TypeCommand:
		rows = append(rows,
			in(&e.command, "Command", "./bin/server --dev (shell line, or a program when arguments are set)"),
			in(&e.args, "Arguments", "optional; quoted like in a shell"))
	case runconfig.TypeGo:
		rows = append(rows,
			in(&e.pkg, "Package or file", "./cmd/server, . or main.go"),
			pair(in(&e.buildFlags, "Build flags", "-race -tags dev"), in(&e.args, "Program arguments", "-port 8080")))
	case runconfig.TypeNpm:
		rows = append(rows, pair(in(&e.script, "Script", "dev"), in(&e.args, "Arguments", "--port 3000")))
	case runconfig.TypePython:
		argsHint := "--port 8000"
		first := in(&e.program, "Script", "app.py (relative to the working directory)")
		if module {
			argsHint = "tests/test_api.py::test_login -x"
			first = in(&e.module, "Module", "pytest or app.main")
		}
		rows = append(rows,
			func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D { return a.label(gtx, "Runs", "--fg", 14) }),
					layout.Rigid(layout.Spacer{Height: 6}.Layout),
					layout.Rigid(func(gtx C) D {
						return e.python.Layout(gtx, k, controls.SegmentProps{Options: []controls.SegmentOption{
							{Value: "script", Label: "Script"}, {Value: "module", Label: "Module"}}})
					}))
			},
			pair(first, in(&e.args, "Arguments", argsHint)),
			func(gtx C) D {
				return a.label(gtx, "Runs with the interpreter from Settings > Debugger, else the folder’s .venv or venv, else python3.", "--fg-muted", textSize)
			})
	case runconfig.TypeMake:
		rows = append(rows, in(&e.target, "Target", "default target"))
	}
	rows = append(rows,
		pair(in(&e.cwd, "Working directory", "workspace folder (relative path)"), in(&e.before, "Before launch", "e.g. make generate")),
		func(gtx C) D {
			return e.env.Layout(gtx, k, controls.TextAreaProps{Size: controls.SM, Label: "Environment", Placeholder: "KEY=value\nDEBUG=1", Mono: true})
		},
		in(&e.profileURL, "Profile URL", "http://localhost:6060/debug/pprof/profile?seconds=10 (optional, net/http/pprof)"),
		func(gtx C) D {
			savedDebugger := ""
			if caps, ok := a.capabilities(e.orig.ID); ok {
				savedDebugger = caps.Debugger
			}
			return a.label(gtx, DebuggerNote(FormDebugger(t, e.orig.Type, savedDebugger)), "--fg-muted", textSize)
		},
	)
	if e.err != "" {
		msg := e.err
		rows = append(rows, func(gtx C) D { return a.label(gtx, msg, "--danger", textSize) })
	}
	rows = append(rows, e.layoutActions)
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(640))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return e.list.List.Layout(gtx, len(rows)+1, func(gtx C, i int) D {
			if i == 0 {
				return layout.Inset{Top: 20, Bottom: 12}.Layout(gtx, func(gtx C) D {
					title := "New run configuration"
					if t, ok := a.s.Tab(ConfigTab); ok {
						title = t.Title
					}
					return a.bold(gtx, title, "--fg", 16)
				})
			}
			return layout.Inset{Bottom: 12}.Layout(gtx, rows[i-1])
		})
	})
}

func (e *configEditor) layoutActions(gtx C) D {
	a := e.a
	btn := func(b *controls.Button, label string, v controls.Variant, disabled bool, run func()) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			ok, d := a.button(gtx, b, label, v, disabled, "")
			if ok {
				run()
			}
			return d
		})
	}
	var kids []layout.FlexChild
	if e.replaces != "" {
		kids = append(kids, btn(&e.deleteB, "Delete", controls.Danger, e.busy, e.remove), gap(8))
	}
	kids = append(kids,
		layout.Flexed(1, func(gtx C) D { return a.label(gtx, ".flint/run.json", "--fg-muted", textSize) }),
		btn(&e.cancelB, "Cancel", controls.Plain, false, a.closeEditor), gap(8),
		btn(&e.saveRunB, "Save & Run", controls.Plain, e.busy, func() { e.save(true) }), gap(8),
		btn(&e.saveB, "Save", controls.Primary, e.busy, func() { e.save(false) }),
	)
	return layout.Inset{Top: 4, Bottom: 24}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
	})
}
