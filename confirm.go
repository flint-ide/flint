//go:build !headless

package main

// askNative asks the window's native question (uiHost.Ask) and reports
// whether the user chose ok; false without a window. Go shows it and reads
// the click, so no code in the web view can answer or skip it. It waits as
// long as the question is on screen, or until Flint quits (false then). An
// asker that can't wait that long gives up on its own (askUserCtx) and
// ignores the late answer.
func (a *App) askNative(title, message, ok string) bool {
	if a.ui == nil {
		return false
	}
	return a.ui.Ask(a.quitContext(), title, message, ok)
}

// chooseNative asks the window's native question with buttons (plus Cancel,
// the default) and returns the button chosen, "" for Cancel; it waits like
// askNative.
func (a *App) chooseNative(title, message string, buttons []string) string {
	if a.ui == nil {
		return ""
	}
	return a.ui.Choose(a.quitContext(), title, message, buttons)
}
