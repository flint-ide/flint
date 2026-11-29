//go:build headless

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/redact"
)

// The headless build's questions (docs/design/headless.md, "Questions on
// the console"): asked on the daemon's terminal when it has one, refused
// otherwise. Nothing here says yes without reading it from the console.

// askNative asks on the console and reports whether the human typed yes;
// false without a console, after the end of its input, or on quit.
func (a *App) askNative(title, message, ok string) bool {
	c := headless.console
	if c == nil || c.Closed() {
		headlessNotice("refused a question (no one to ask): %s", title)
		return false
	}
	return c.Ask(a.quitContext(), title, message, ok)
}

// chooseNative asks on the console and returns the button chosen; "" (as
// Cancel) without a console, after the end of its input, or on quit.
func (a *App) chooseNative(title, message string, buttons []string) string {
	c := headless.console
	if c == nil || c.Closed() {
		headlessNotice("refused a question (no one to ask): %s", title)
		return ""
	}
	return c.Choose(a.quitContext(), title, message, buttons)
}

// quitContext ends when Flint quits.
func (a *App) quitContext() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

// headlessNotice logs a refusal and shows it: the log reaches stderr only
// when there is no console, so with one (closed) it is printed as well.
func headlessNotice(format string, args ...any) {
	text := cli.Clean(fmt.Sprintf(format, args...))
	slog.Warn(text)
	if headless.console != nil {
		fmt.Fprintln(os.Stderr, "flint: "+text)
	}
}

// headlessEvent answers what the window's chat would: a permission request
// the approval policy left open (the manager emits only those) is asked
// on the console, and refused when no one is there, so an unattended step
// fails with the agent's explanation instead of waiting forever.
func (a *App) headlessEvent(e as.Event) {
	if e.Kind != as.KindPermission || e.Permission == nil {
		return
	}
	go a.answerPermission(e.SessionID, *e.Permission)
}

// answerPermission asks about one permission request, or refuses it.
func (a *App) answerPermission(session string, req as.PermissionRequest) {
	title, message := a.permissionQuestion(session, req)
	c := headless.console
	if c == nil || c.Closed() {
		if a.holdForDesktop(session, req, title) {
			return // a desktop session answers it, or it is refused after desktopGrace
		}
		headlessNotice("refused an agent's permission request (no one to ask): %s", title)
		a.refusePermission(session, req)
		return
	}
	// The question ends when the request is answered elsewhere (a page's
	// chat, flint chat allow or deny): nothing is answered from here then.
	ctx, cancel := context.WithCancel(a.quitContext())
	defer cancel()
	if gone := a.questionGone(ctx, session, req.ID); gone != nil {
		go func() {
			select {
			case <-gone:
				cancel()
			case <-ctx.Done():
			}
		}()
	}
	labels := make([]string, len(req.Options))
	for i, o := range req.Options {
		labels[i] = optionLabel(o)
		if slices.Contains(labels[:i], labels[i]) {
			labels[i] = fmt.Sprintf("%s (%d)", labels[i], i+1) // each button its own
		}
	}
	choice := c.Choose(ctx, title, message, labels)
	if ctx.Err() != nil {
		return // quitting (the turn is interrupted anyway), or answered elsewhere
	}
	if i := slices.Index(labels, choice); choice != "" && i >= 0 {
		if err := a.agents.Respond(session, req.ID, req.Options[i].ID); err != nil {
			a.logf("answer a permission request: %v", err)
		}
		return
	}
	slog.Info("refused an agent's permission request", "title", title)
	a.refusePermission(session, req)
}

// refusePermission answers with the request's reject option (once rather
// than always), or cancels the turn when it has none.
func (a *App) refusePermission(session string, req as.PermissionRequest) {
	for _, kind := range []string{as.RejectOnce, as.RejectAlways} {
		if i := slices.IndexFunc(req.Options, func(o as.PermissionOption) bool { return o.Kind == kind }); i >= 0 {
			if err := a.agents.Respond(session, req.ID, req.Options[i].ID); err != nil {
				a.logf("refuse a permission request: %v", err)
			}
			return
		}
	}
	if err := a.agents.Cancel(session); err != nil {
		a.logf("cancel a turn after a refused permission request: %v", err)
	}
}

// maxPermissionInput bounds the tool call's input shown on the console.
const maxPermissionInput = 1500

// permissionQuestion is what the console shows for a request: the agent,
// the tool call, the chat and its folder, the files and the input
// (redacted).
func (a *App) permissionQuestion(session string, req as.PermissionRequest) (title, message string) {
	agent, cwd := "an agent", ""
	if a.orch != nil {
		if n, ok := a.orch.Get(session); ok {
			agent, cwd = n.Agent, n.Cwd
		}
	}
	what := req.ToolCall.Title
	if what == "" {
		what = "use a tool"
	}
	title = fmt.Sprintf("Allow %s to %s?", agent, what)
	var b strings.Builder
	fmt.Fprintf(&b, "Chat %s", session)
	if cwd != "" {
		fmt.Fprintf(&b, " in %s", cwd)
	}
	b.WriteString("\n")
	if req.ToolCall.Kind != "" {
		fmt.Fprintf(&b, "Kind: %s\n", req.ToolCall.Kind)
	}
	paths := req.ToolCall.Paths
	if len(paths) > 10 {
		paths = append(slices.Clone(paths[:10]), fmt.Sprintf("and %d more", len(paths)-10))
	}
	if len(paths) > 0 {
		fmt.Fprintf(&b, "Files: %s\n", strings.Join(paths, ", "))
	}
	if in := strings.TrimSpace(redact.String(req.ToolCall.Input)); in != "" {
		if len(in) > maxPermissionInput {
			in = strings.ToValidUTF8(in[:maxPermissionInput], "") + "…"
		}
		b.WriteString("Input:\n" + in + "\n")
	}
	return title, b.String()
}

// optionLabel names an option as a button.
func optionLabel(o as.PermissionOption) string {
	if o.Name != "" {
		return o.Name
	}
	return o.Kind
}
