package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/redact"
	"flint/internal/remote"
	"flint/internal/remoteproto"
	"flint/internal/settings"
)

// Remote workspaces (docs/design/remote-workspaces.md, stage (a)): a folder on
// a configured machine, opened in the desktop app. Its workflow runs, agent
// tasks and agent chats run in the machine's headless Flint daemon, which the
// desktop reaches over the user's own ssh (remote.DaemonLink) and steers with
// the daemon's own command line. This file is the App's side: the narrow
// bindings. Each one builds its command line in Go from validated arguments;
// there is no binding that takes a command line, a word of one, a path on the
// remote that is not one of the daemon's folders, or a machine command. Text
// goes as the commands' --<flag>-file values, never as a word that could look
// like a flag. What comes back is decoded into remoteproto's checked types and
// is data: nothing is rendered as HTML, opened or run here.
//
// The remote decides trust and policy: a folder in Restricted Mode there
// refuses a run with the remote's message, and no local decision is sent or
// consulted. Human decisions (Approve, Allow once) are asked in the desktop's
// native dialog, which the web view cannot answer.

// Frontend events.
const (
	// eventMachineWorkspace carries a remote.WorkspaceStatus.
	eventMachineWorkspace = "machine:workspace"
	// eventRemoteChanged carries a RemoteChanged.
	eventRemoteChanged = "remote:changed"
)

// RemoteChanged tells a remote workspace tab which lists to read again.
type RemoteChanged struct {
	Machine string `json:"machine"`
	remoteproto.Changed
}

// RemoteFolder is a folder the machine's daemon serves.
type RemoteFolder struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Trusted bool   `json:"trusted"`
}

// RemoteWorkspaceInfo is what opening a machine shows: the daemon's folders,
// each trusted or in Restricted Mode on the machine, and its Flint's version.
type RemoteWorkspaceInfo struct {
	Machine string         `json:"machine"`
	Name    string         `json:"name"`
	Version string         `json:"version"`
	Folders []RemoteFolder `json:"folders"`
	Console bool           `json:"console"`
	// Files: the daemon serves the folders' files, search and git (stage (b)).
	Files bool `json:"files"`
	// Languages and Debug: the daemon serves language servers and debugging
	// for the folders (stage (c)).
	Languages bool                   `json:"languages"`
	Debug     bool                   `json:"debug"`
	Status    remote.WorkspaceStatus `json:"status"`
}

// Timeouts of a remote action. A human decision waits for the native dialog,
// which the daemon bounds at remoteproto.ConfirmWait.
const (
	remoteActionWait = 90 * time.Second
	remoteDecideWait = remoteproto.ConfirmWait + time.Minute
)

// maxRemoteText bounds a task description, a note or a message.
const maxRemoteText = cli.MaxText

var stepIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,255}$`)

// RemoteWorkspaceAPI serves the remote workspace tab.
type RemoteWorkspaceAPI struct {
	app *App
	// debugs are the remote debug sessions this API started (stage (c)).
	debugs remoteDebugs
}

// wireRemoteWorkspace connects the Hub's workspace links to the window: their
// state and changes become events, and a question of a daemon is asked in the
// native dialog.
func (a *App) workspaceHubConfig(cfg *remote.HubConfig) {
	cfg.OnWorkspaceStatus = func(st remote.WorkspaceStatus) { a.emit(eventMachineWorkspace, st) }
	cfg.OnChanged = func(machine string, c remoteproto.Changed) {
		a.emit(eventRemoteChanged, RemoteChanged{Machine: machine, Changed: c})
	}
	cfg.OnLanguage = a.remoteLanguageEvent
	cfg.ConfirmQuestion = a.askRemote
}

// askRemote shows a question of a machine's daemon in the native dialog the
// web view cannot answer (Cancel the default): the title names the machine,
// the message says Flint on that machine asks, and the button is the
// remote's. It takes its turn with every other confirmation of the app
// (askUserCtx, a.confirmMu), so a remote question never overlaps a local
// one or another machine's. A question whose ctx ended while it waited for
// its turn is never shown. A dialog on screen cannot be taken back: askRemote
// returns when it closes, and then answers no if ctx ended meanwhile
// (remote.DaemonConfig.Confirm keeps the link's next question waiting until
// then).
func (a *App) askRemote(ctx context.Context, m settings.Machine, q remoteproto.ConfirmParams) bool {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	title := "On " + cli.Clean(name) + ": " + q.Title
	message := "Flint on " + cli.Clean(name) + " asks:\n\n" + q.Message
	yes, _ := a.askUserCtx(ctx, title, message, q.OK)
	return yes && ctx.Err() == nil
}

// link is the machine's connected link, after the machine id is checked
// against the settings.
func (w *RemoteWorkspaceAPI) link(machine string) (*remote.DaemonLink, settings.Machine, error) {
	if w.app.remote == nil {
		return nil, settings.Machine{}, errors.New("remote machines are not available")
	}
	m, ok := w.machine(machine)
	if !ok {
		return nil, settings.Machine{}, fmt.Errorf("unknown machine %q: add it under Settings ▸ Machines", cli.Cut(machine, 40))
	}
	l, err := w.app.remote.Workspace(machine)
	if err != nil {
		return nil, m, err
	}
	return l, m, nil
}

func (w *RemoteWorkspaceAPI) machine(id string) (settings.Machine, bool) {
	if !remoteMachineID.MatchString(id) {
		return settings.Machine{}, false
	}
	for _, m := range w.app.remote.Machines() {
		if m.ID == id {
			return m, true
		}
	}
	return settings.Machine{}, false
}

// remoteMachineID is a machine id's shape (settings.CheckMachine's own check
// runs on the settings entry).
var remoteMachineID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

func machineName(m settings.Machine) string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

// Open connects to the machine's daemon, after the native first-use dialog
// with the exact ssh command, and lists its folders. Opening again after a
// failure is the Retry.
func (w *RemoteWorkspaceAPI) Open(machine string) (RemoteWorkspaceInfo, error) {
	if w.app.remote == nil {
		return RemoteWorkspaceInfo{}, errors.New("remote machines are not available")
	}
	m, ok := w.machine(machine)
	if !ok {
		return RemoteWorkspaceInfo{}, fmt.Errorf("unknown machine %q: add it under Settings ▸ Machines", cli.Cut(machine, 40))
	}
	l, err := w.app.remote.OpenWorkspace(machine)
	if err != nil {
		return RemoteWorkspaceInfo{}, errors.New(cli.Clean(redact.String(err.Error())))
	}
	slog.Info("remote workspace opened", "machine", m.ID)
	return w.info(m, l), nil
}

// Info is the machine's workspace without connecting: its folders while the
// link is up, its status always.
func (w *RemoteWorkspaceAPI) Info(machine string) (RemoteWorkspaceInfo, error) {
	l, m, err := w.link(machine)
	if err != nil {
		if m.ID != "" {
			return RemoteWorkspaceInfo{Machine: m.ID, Name: machineName(m), Folders: []RemoteFolder{}, Status: remote.WorkspaceStatus{ID: m.ID, Name: machineName(m), State: remote.StateIdle}}, nil
		}
		return RemoteWorkspaceInfo{}, err
	}
	return w.info(m, l), nil
}

func (w *RemoteWorkspaceAPI) info(m settings.Machine, l *remote.DaemonLink) RemoteWorkspaceInfo {
	st := l.Status()
	out := RemoteWorkspaceInfo{
		Machine: m.ID, Name: machineName(m), Version: st.Version, Folders: []RemoteFolder{},
		Status: remote.WorkspaceStatus{
			ID: m.ID, Name: machineName(m), State: st.State, Kind: st.Kind, Error: st.Err, Stderr: st.Stderr,
			Attempt: st.Attempt, RetryInSeconds: int(st.RetryIn.Seconds()), Version: st.Version,
		},
	}
	if h, ok := l.Hello(); ok {
		out.Console = h.Console
		out.Files = h.HasFiles()
		out.Languages, out.Debug = h.HasLanguages(), h.HasDebug()
		for _, f := range h.Folders {
			out.Folders = append(out.Folders, RemoteFolder{Path: f.Path, Name: filepath.Base(f.Path), Trusted: f.Trusted})
		}
	}
	return out
}

// Status is the machine's workspace link state.
func (w *RemoteWorkspaceAPI) Status(machine string) remote.WorkspaceStatus {
	if w.app.remote != nil {
		for _, st := range w.app.remote.WorkspaceStatuses() {
			if st.ID == machine {
				return st
			}
		}
	}
	return remote.WorkspaceStatus{ID: machine, State: remote.StateIdle}
}

// Disconnect ends the link; the daemon keeps running on the machine.
func (w *RemoteWorkspaceAPI) Disconnect(machine string) error {
	if w.app.remote == nil {
		return errors.New("remote machines are not available")
	}
	if _, ok := w.machine(machine); !ok {
		return fmt.Errorf("unknown machine %q", cli.Cut(machine, 40))
	}
	w.app.remote.CloseWorkspace(machine)
	return nil
}

// InstallSteps are the steps to install the headless build and start its
// daemon on a machine. Nothing is installed by this call.
func (w *RemoteWorkspaceAPI) InstallSteps() remote.InstallInstructions { return remote.InstallDaemon() }

// act runs one command line of the allowlist in a folder of the machine's
// daemon. need is the command's path, which the daemon must list in hello. It
// returns the command's output; a non-zero exit is the command's refusal, and
// its stderr (cleaned) is the error.
func (w *RemoteWorkspaceAPI) act(machine, folder string, human bool, args []string, files map[string]string) (string, error) {
	l, m, err := w.link(machine)
	if err != nil {
		return "", err
	}
	h, ok := l.Hello()
	if !ok {
		return "", fmt.Errorf("%w: %s is not connected", remote.ErrNotConnected, machineName(m))
	}
	if !slices.ContainsFunc(h.Folders, func(f remoteproto.Folder) bool { return f.Path == folder }) {
		return "", errors.New("that folder is not one of the folders Flint on the machine serves")
	}
	path := remoteproto.Path(args)
	if err := remoteproto.Allowed(args); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if err := remoteproto.AllowedFiles(args, files); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if missing := h.Missing(path); len(missing) > 0 {
		return "", fmt.Errorf("Flint on %s is too old for flint %s: update it", machineName(m), path)
	}
	wait := remoteActionWait
	if human {
		wait = remoteDecideWait
	}
	ctx, cancel := context.WithTimeout(w.app.quitContextOrBackground(), wait)
	defer cancel()
	res, err := l.Call(ctx, folder, args, files)
	id := ""
	if len(args) > 2 && remoteproto.ValidID(args[2]) {
		id = args[2]
	}
	if err != nil {
		slog.Warn("remote action failed", "machine", m.ID, "command", path, "id", id, "error", redact.String(err.Error()))
		return "", errors.New(cli.Clean(redact.String(err.Error())))
	}
	slog.Info("remote action", "machine", m.ID, "command", path, "id", id, "exit", res.Exit)
	if res.Exit != 0 {
		text := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(res.Stderr), "flint: "))
		if text == "" {
			text = "the command failed (status " + strconv.Itoa(res.Exit) + ")"
		}
		return "", errors.New(cli.Clean(redact.String(remoteproto.Cut(text, 2000))))
	}
	return res.Stdout, nil
}

// read runs a command with --json and decodes its output into v.
func (w *RemoteWorkspaceAPI) read(machine, folder string, args []string, v any) error {
	out, err := w.act(machine, folder, false, append(slices.Clone(args), "--json"), nil)
	if err != nil {
		return err
	}
	if err := remoteproto.Decode(out, v); err != nil {
		name := machine
		if m, ok := w.machine(machine); ok {
			name = machineName(m)
		}
		slog.Warn("remote reply not understood", "machine", machine, "command", remoteproto.Path(args))
		return fmt.Errorf("Flint on %s %w", cli.Clean(name), remoteproto.ErrUnderstand)
	}
	return nil
}

func (w *RemoteWorkspaceAPI) text(s, what string) error {
	switch {
	case strings.TrimSpace(s) == "":
		return fmt.Errorf("%s is empty", what)
	case len(s) > maxRemoteText:
		return fmt.Errorf("%s is longer than %d bytes", what, maxRemoteText)
	}
	return nil
}

func checkRemoteID(id, what string) error {
	if !remoteproto.ValidID(id) {
		return fmt.Errorf("invalid %s", what)
	}
	return nil
}

func checkOptionalAgent(agent string) error {
	if agent != "" && !remoteproto.ValidName(agent) {
		return errors.New("invalid agent name")
	}
	return nil
}

// within reports whether dir is folder or below it.
func withinRemote(dir, folder string) bool { return dir == folder || under(dir, folder) }

// Workflows lists the workflows the folder offers on the machine.
func (w *RemoteWorkspaceAPI) Workflows(machine, folder string) (remoteproto.WorkflowList, error) {
	var v remoteproto.WorkflowList
	err := w.read(machine, folder, []string{"workflow", "list"}, &v)
	return v, err
}

// Runs lists the folder's workflow runs, newest first.
func (w *RemoteWorkspaceAPI) Runs(machine, folder string) ([]remoteproto.Run, error) {
	var all []remoteproto.Run
	if err := w.read(machine, folder, []string{"run", "list"}, &all); err != nil {
		return nil, err
	}
	runs := []remoteproto.Run{}
	for _, r := range all {
		if withinRemote(r.Dir, folder) {
			runs = append(runs, r)
		}
	}
	return runs, nil
}

// Run shows one run: its steps, what it waits for, its log.
func (w *RemoteWorkspaceAPI) Run(machine, folder, run string) (remoteproto.Run, error) {
	var v remoteproto.Run
	if err := checkRemoteID(run, "run id"); err != nil {
		return v, err
	}
	err := w.read(machine, folder, []string{"run", "show", run}, &v)
	return v, err
}

// RunLog is the whole output Flint keeps of a script step (attempt 0: the
// latest).
func (w *RemoteWorkspaceAPI) RunLog(machine, folder, run, step string, attempt int) (remoteproto.StepOutput, error) {
	var v remoteproto.StepOutput
	if err := checkRemoteID(run, "run id"); err != nil {
		return v, err
	}
	if !stepIDPattern.MatchString(step) || attempt < 0 || attempt > 1<<20 {
		return v, errors.New("invalid step or attempt")
	}
	args := []string{"run", "log", run, step}
	if attempt > 0 {
		args = append(args, "--attempt", strconv.Itoa(attempt))
	}
	err := w.read(machine, folder, args, &v)
	return v, err
}

// StartRun starts a run of one of the folder's workflows on the machine. The
// machine decides whether it may run (trust, sandbox).
func (w *RemoteWorkspaceAPI) StartRun(machine, folder, workflow, task, agent string) (remoteproto.Run, error) {
	var v remoteproto.Run
	if !remoteproto.ValidName(workflow) {
		return v, errors.New("invalid workflow name")
	}
	if err := w.text(task, "the task"); err != nil {
		return v, err
	}
	if err := checkOptionalAgent(agent); err != nil {
		return v, err
	}
	args := []string{"workflow", "run", workflow}
	if agent != "" {
		args = append(args, "--agent", agent)
	}
	out, err := w.act(machine, folder, false, append(args, "--json"), map[string]string{"task": task})
	if err != nil {
		return v, err
	}
	err = remoteproto.Decode(out, &v)
	return v, w.understood(machine, err)
}

func (w *RemoteWorkspaceAPI) understood(machine string, err error) error {
	if err == nil {
		return nil
	}
	name := machine
	if m, ok := w.machine(machine); ok {
		name = machineName(m)
	}
	return fmt.Errorf("Flint on %s %w", cli.Clean(name), remoteproto.ErrUnderstand)
}

// runAction runs a command on a run that prints the run.
func (w *RemoteWorkspaceAPI) runAction(machine, folder, run string, human bool, args []string, files map[string]string) (remoteproto.Run, error) {
	var v remoteproto.Run
	if err := checkRemoteID(run, "run id"); err != nil {
		return v, err
	}
	out, err := w.act(machine, folder, human, append(args, "--json"), files)
	if err != nil {
		return v, err
	}
	return v, w.understood(machine, remoteproto.Decode(out, &v))
}

// Retry takes the run's failed step again.
func (w *RemoteWorkspaceAPI) Retry(machine, folder, run string) (remoteproto.Run, error) {
	return w.runAction(machine, folder, run, false, []string{"run", "retry", run}, nil)
}

// SendBack takes the steps from one step on again, with a note.
func (w *RemoteWorkspaceAPI) SendBack(machine, folder, run, step, note string) (remoteproto.Run, error) {
	if !stepIDPattern.MatchString(step) {
		return remoteproto.Run{}, errors.New("invalid step")
	}
	if len(note) > maxRemoteText {
		return remoteproto.Run{}, fmt.Errorf("the note is longer than %d bytes", maxRemoteText)
	}
	files := map[string]string{}
	if strings.TrimSpace(note) != "" {
		files["note"] = note
	}
	return w.runAction(machine, folder, run, false, []string{"run", "send-back", run, "--step", step}, files)
}

// Approve passes the approval step the run waits at. It is a human decision:
// the machine asks, and this window shows its native dialog ("On <machine>:
// Approve this step?" with the machine's own question text).
func (w *RemoteWorkspaceAPI) Approve(machine, folder, run string) (remoteproto.Run, error) {
	return w.runAction(machine, folder, run, true, []string{"run", "approve", run}, nil)
}

// StopRun stops the run and its running step; the agent task stays.
func (w *RemoteWorkspaceAPI) StopRun(machine, folder, run string) (remoteproto.Run, error) {
	return w.runAction(machine, folder, run, false, []string{"run", "stop", run}, nil)
}

// Tasks lists the agent tasks of the folder's repository.
func (w *RemoteWorkspaceAPI) Tasks(machine, folder string) ([]remoteproto.Task, error) {
	v := []remoteproto.Task{}
	err := w.read(machine, folder, []string{"task", "list"}, &v)
	if v == nil {
		v = []remoteproto.Task{}
	}
	return v, err
}

// NewTask hands a description to an agent in a new branch and worktree on the
// machine.
func (w *RemoteWorkspaceAPI) NewTask(machine, folder, description, agent string) (remoteproto.Task, error) {
	var v remoteproto.Task
	if err := w.text(description, "the description"); err != nil {
		return v, err
	}
	if err := checkOptionalAgent(agent); err != nil {
		return v, err
	}
	args := []string{"task", "new"}
	if agent != "" {
		args = append(args, "--agent", agent)
	}
	out, err := w.act(machine, folder, false, append(args, "--json"), map[string]string{"description": description})
	if err != nil {
		return v, err
	}
	return v, w.understood(machine, remoteproto.Decode(out, &v))
}

// StopTask stops the task's running chats and keeps its worktree.
func (w *RemoteWorkspaceAPI) StopTask(machine, folder, task string) error {
	if err := checkRemoteID(task, "task id"); err != nil {
		return err
	}
	_, err := w.act(machine, folder, false, []string{"task", "stop", task}, nil)
	return err
}

// Chats lists the chats that run in the folder or in one of its tasks'
// worktrees.
func (w *RemoteWorkspaceAPI) Chats(machine, folder string) ([]remoteproto.Chat, error) {
	v := []remoteproto.Chat{}
	err := w.read(machine, folder, []string{"chat", "list"}, &v)
	if v == nil {
		v = []remoteproto.Chat{}
	}
	return v, err
}

// ChatEvents returns a chat's events after a number: what the chat view
// shows, from the transcript the daemon keeps. Reset says the events are all
// that is kept; Earlier says nothing from before the daemon started exists.
func (w *RemoteWorkspaceAPI) ChatEvents(machine, folder, chat string, after uint64) (remoteproto.ChatEvents, error) {
	var v remoteproto.ChatEvents
	if err := checkRemoteID(chat, "chat id"); err != nil {
		return v, err
	}
	err := w.read(machine, folder, []string{"chat", "show", chat, "--after", strconv.FormatUint(after, 10)}, &v)
	if err == nil && v.Events == nil {
		v.Events = []as.Event{}
	}
	return v, err
}

// SendMessage sends a message to a chat on the machine: text only. The
// machine refuses it while the chat waits for approval or is busy.
func (w *RemoteWorkspaceAPI) SendMessage(machine, folder, chat, text string) error {
	if err := checkRemoteID(chat, "chat id"); err != nil {
		return err
	}
	if err := w.text(text, "the message"); err != nil {
		return err
	}
	_, err := w.act(machine, folder, false, []string{"chat", "send", chat}, map[string]string{"text": text})
	return err
}

// StopChat ends a chat and the agents it started.
func (w *RemoteWorkspaceAPI) StopChat(machine, folder, chat string) error {
	if err := checkRemoteID(chat, "chat id"); err != nil {
		return err
	}
	_, err := w.act(machine, folder, false, []string{"chat", "stop", chat}, nil)
	return err
}

// Questions lists the open permission questions of the folder's chats. The
// machine's approval policy has answered the others already; they never
// reach this window.
func (w *RemoteWorkspaceAPI) Questions(machine, folder string) ([]remoteproto.Question, error) {
	chats, err := w.Chats(machine, folder)
	if err != nil {
		return nil, err
	}
	var all []remoteproto.Question
	if err := w.read(machine, folder, []string{"chat", "questions"}, &all); err != nil {
		return nil, err
	}
	out := []remoteproto.Question{}
	for _, q := range all {
		if slices.ContainsFunc(chats, func(c remoteproto.Chat) bool { return c.ID == q.Chat }) {
			out = append(out, q)
		}
	}
	return out, nil
}

// Allow allows one permission question once: a human decision, asked in this
// window's native dialog. There is no "always": that is the machine's own
// decision.
func (w *RemoteWorkspaceAPI) Allow(machine, folder, chat, request string) error {
	if err := checkRemoteID(chat, "chat id"); err != nil {
		return err
	}
	if err := checkRemoteID(request, "request id"); err != nil {
		return err
	}
	_, err := w.act(machine, folder, true, []string{"chat", "allow", chat, request}, nil)
	return err
}

// Deny refuses a permission question.
func (w *RemoteWorkspaceAPI) Deny(machine, folder, chat, request string) error {
	if err := checkRemoteID(chat, "chat id"); err != nil {
		return err
	}
	if err := checkRemoteID(request, "request id"); err != nil {
		return err
	}
	_, err := w.act(machine, folder, false, []string{"chat", "deny", chat, request}, nil)
	return err
}

// quitContextOrBackground is the context that ends when Flint quits.
func (a *App) quitContextOrBackground() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}
