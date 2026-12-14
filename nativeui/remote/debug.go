package remote

import (
	"flint/nativeui/run"
	"flint/nativeui/shell"
)

// Debugging a machine's folder (RemoteRun.tsx, RemoteFileView.tsx): the
// Remote panel's Debug button and the breakpoint column of remote file
// tabs. The debugger, its tab and the breakpoints are the run area's
// (nativeui/run, store/debug.ts); this area asks it over the bus.

// DebugConfig debugs a run configuration of t's folder on the machine
// (debugRemoteConfiguration); name is the machine's.
func (a *Area) DebugConfig(t Target, name string, c RunConfig) {
	if DebugWhy(c) != "" || a.debugging {
		return
	}
	a.s.Bus.Publish(run.DebugRemoteRequest{Machine: t.Machine, Folder: t.Folder, Label: name,
		ConfigID: c.ID, Name: c.Name, Adapter: c.Debug})
}

// Debugging reports whether a debug session is active (isDebugging).
func (a *Area) Debugging() bool { return a.debugging }

func (a *Area) subscribeDebug() {
	shell.Subscribe(a.s.Bus, func(e run.DebugActive) {
		a.debugging = e.Active
		a.s.Invalidate()
	})
	shell.Subscribe(a.s.Bus, func(e run.OpenRemoteFileRequest) {
		a.OpenFile(Address{Machine: e.Machine, Folder: e.Folder, Path: e.Path}, e.Line)
	})
}

// uri is the file's address.
func (f *fileTab) uri() string { return URI(Address{f.t.Machine, f.t.Folder, f.path}) }

// editorMade hands the new editor to the debugger (its breakpoint column);
// editorGone tells that it went away.
func (f *fileTab) editorMade() {
	f.a.s.Bus.Publish(run.RemoteEditorOpened{URI: f.uri(), Editor: f.ed})
}

func (f *fileTab) editorGone() { f.a.s.Bus.Publish(run.RemoteEditorClosed{URI: f.uri()}) }
