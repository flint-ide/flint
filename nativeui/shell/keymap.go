package shell

// The web UI's default shortcuts, as data (every `keys:` of a command in
// frontend/src: commands/appCommands.ts, commands/featureCommands.ts,
// store/mergeEditor.ts, features/database/commands.ts,
// features/extensions/index.ts). Commands.Register gives a command without
// keys its default from here, so an area that registers the web UI's command
// id gets the web UI's shortcut. Keep ids and keys in step with the web UI
// until it is removed; after that this table is the source.

// DefaultKeys returns command id → default shortcut for a platform. Run and
// Debug differ: on macOS IntelliJ's ⌃R / ⌃⇧R / ⌃D, elsewhere (where
// Ctrl+Shift+R and Ctrl+D are taken) IntelliJ's Linux keys
// (featureCommands.ts).
func DefaultKeys(mac bool) map[string]string {
	m := map[string]string{
		// General (appCommands.ts)
		"app.commandPalette": "Mod+Shift+P",
		"app.settings":       "Mod+,",
		// Navigate
		"nav.goToFile":        "Mod+P",
		"nav.findInFiles":     "Mod+Shift+F",
		"nav.replaceInFiles":  "Mod+Shift+R",
		"nav.back":            "Mod+[",
		"nav.forward":         "Mod+]",
		"nav.nextTab":         "Ctrl+Tab", // literal Ctrl on every platform
		"nav.previousTab":     "Ctrl+Shift+Tab",
		"nav.goToSymbol":      "Mod+Alt+O",
		"editor.closeTab":     "Mod+W",
		"agent.sendSelection": "Mod+L",
		"agent.inlineEdit":    "Mod+I",
		// Git
		"git.commit": "Mod+K",
		"git.push":   "Mod+Shift+K",
		// Terminal
		"terminal.toggle": "Mod+J",
		"terminal.new":    "Mod+Shift+T",
		// View, Workspace
		"view.toggleSidebar":     "Mod+B",
		"project.recent":         "Mod+O",
		"project.addToWorkspace": "Mod+Shift+O",
		// featureCommands.ts
		"preview.toggleMarkdown": "Mod+Shift+V",
		"run.stop":               "Mod+F2",
		"debug.resume":           "F9",
		"debug.stepOver":         "F8",
		"debug.stepInto":         "F7",
		"debug.stepOut":          "Shift+F8",
		"debug.stop":             "Mod+F2",
		"debug.toggleBreakpoint": "Mod+F8",
		// store/mergeEditor.ts
		"merge.nextConflict":            "Mod+Alt+N",
		"merge.previousConflict":        "Mod+Alt+P",
		"merge.acceptCurrent":           "Mod+Alt+1",
		"merge.acceptIncoming":          "Mod+Alt+2",
		"merge.acceptBoth":              "Mod+Alt+3",
		"merge.acceptBothIncomingFirst": "Mod+Alt+4",
		"merge.markResolved":            "Mod+Shift+Enter",
		// features/database/commands.ts
		"scratch.newSql":     "Mod+N",
		"sql.explain":        "Mod+Shift+E",
		"sql.explainAnalyze": "Mod+Shift+A",
		"sql.history":        "Mod+Shift+H",
		// features/extensions/index.ts
		"extensions.quickFix": "Alt+Shift+Enter",
	}
	if mac {
		m["run.selected"], m["run.context"], m["debug.selected"] = "Ctrl+R", "Ctrl+Shift+R", "Ctrl+D"
	} else {
		m["run.selected"], m["run.context"], m["debug.selected"] = "Shift+F10", "Ctrl+Shift+F10", "Shift+F9"
	}
	return m
}

// DefaultHintKeys are shortcuts the focused widget handles (an editor's,
// web UI: CodeMirror keymaps): shown in the palette, never dispatched.
var DefaultHintKeys = map[string]string{
	"nav.goToDeclaration":    "Mod+B",
	"nav.findUsages":         "Alt+F7",
	"nav.goToImplementation": "Mod+Alt+B",
	"nav.goToTypeDefinition": "Mod+Shift+B",
	"nav.fileStructure":      "Mod+F12",
	"nav.goToLine":           "Mod+Alt+G",
	"editor.rename":          "Shift+F6",
	"editor.quickFix":        "Alt+Enter",
	"editor.format":          "Mod+Alt+L",
	"editor.organizeImports": "Shift+Alt+O",
	"editor.parameterInfo":   "Mod+Shift+Space",
	"editor.find":            "Mod+F",
	"editor.save":            "Mod+S",
	"merge.save":             "Mod+S",
	"sql.runQuery":           "Mod+Enter",
	"http.send":              "Mod+Enter",
	"agent.fixFileProblems":  "Mod+Alt+Shift+L",
}

// DefaultIgnoredIn is where a default shortcut is left to the focused widget
// (keysIgnoredIn in the web UI): Mod+B in an editor, Mod+K, Mod+I, Run and
// Debug in a terminal.
var DefaultIgnoredIn = map[string]Scope{
	"view.toggleSidebar": ScopeEditor,
	"git.commit":         ScopeTerminal,
	"git.push":           ScopeTerminal,
	"agent.inlineEdit":   ScopeTerminal,
	"run.selected":       ScopeTerminal,
	"run.context":        ScopeTerminal,
	"debug.selected":     ScopeTerminal,
}
