package remote

import (
	"strconv"
	"strings"

	"gioui.org/layout"

	iremote "flint/internal/remote"
	"flint/internal/remoteproto"
	"flint/nativeui/agents"
	"flint/nativeui/markdown"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The remote workspace tab (RemoteWorkspaceView.tsx): a machine list, a
// machine's folders, or a folder's runs, agent tasks and chats on the
// machine. Everything shown is text from another machine; nothing in it is
// opened or run here. "Approve…" and "Allow once…" are asked in a native
// dialog by Go.

type workspaceTab struct {
	a               *Area
	u               *ui
	machine, folder string

	err   string
	busy  string // the machine being connected (machine list)
	steps []iremote.InstallStep
	shown bool // the install steps are shown

	runs      []remoteproto.Run
	tasks     []remoteproto.Task
	chats     []remoteproto.Chat
	questions []remoteproto.Question
	workflows []string
	openRun   string
	openChat  string
	tr        *Transcript
	md        map[*agents.Item]*itemMarkdown // the transcript's messages as Markdown

	reading bool
	pending Reads

	newRun, newTask bool
	backStep        string // the step a "Send back" note is for
	log             *struct{ step, text string }
}

func newWorkspaceTab(a *Area, machine, folder string) *workspaceTab {
	return &workspaceTab{a: a, u: newUI(a.s), machine: machine, folder: folder, tr: NewTranscript()}
}

// opened: a machine's tab reads the link's state (useStatus); a connected
// folder reads everything.
func (w *workspaceTab) opened() {
	if w.machine == "" {
		return
	}
	w.a.RefreshStatus(w.machine)
	if w.folder != "" && ActionsEnabled(w.a.Link(w.machine)) {
		w.connected()
	}
}

// Dispose ends the machine's link when it was its last tab.
func (w *workspaceTab) Dispose() { w.a.workspaceClosed(w.machine) }

// connected: after a connect or reconnect the tab reads everything again,
// and the workflows.
func (w *workspaceTab) connected() {
	w.read(ReadAll())
	m, f := w.machine, w.folder
	shell.Go(w.a.s, func() (remoteproto.WorkflowList, error) { return w.a.b.Workflows(m, f) },
		func(l remoteproto.WorkflowList, err error) {
			if err != nil {
				w.err = err.Error()
				return
			}
			w.workflows = nil
			for _, wf := range l.Workflows {
				if wf.Problem == "" {
					w.workflows = append(w.workflows, wf.Name)
				}
			}
		})
}

// readResult is what one read set brought.
type readResult struct {
	r         Reads
	runs      []remoteproto.Run
	tasks     []remoteproto.Task
	chats     []remoteproto.Chat
	questions []remoteproto.Question
	chat      string
	replies   []remoteproto.ChatEvents
	err       error
	// got: the lists read without an error
	got Reads
}

// read asks for a read set. One set is in flight per tab, and one merged
// set waits after it, however many remote:changed arrive (readCoalescer).
func (w *workspaceTab) read(r Reads) {
	if !r.Any() {
		return
	}
	w.pending = w.pending.Merge(r)
	if !w.reading {
		w.pump()
	}
}

func (w *workspaceTab) pump() {
	r := w.pending
	w.pending = Reads{}
	if !r.Any() {
		return
	}
	w.reading = true
	m, f, b := w.machine, w.folder, w.a.b
	chat, last := w.openChat, w.tr.Last
	shell.Go(w.a.s, func() (readResult, error) {
		res := readResult{r: r, chat: chat}
		keep := func(err error) {
			if err != nil && res.err == nil {
				res.err = err
			}
		}
		var err error
		if r.Runs {
			res.runs, err = b.Runs(m, f)
			res.got.Runs = err == nil
			keep(err)
		}
		if r.Tasks {
			res.tasks, err = b.Tasks(m, f)
			res.got.Tasks = err == nil
			keep(err)
		}
		if r.Chats {
			res.chats, err = b.Chats(m, f)
			res.got.Chats = err == nil
			keep(err)
		}
		if r.Questions {
			res.questions, err = b.Questions(m, f)
			res.got.Questions = err == nil
			keep(err)
		}
		if r.Transcript && chat != "" {
			// readTranscript: until the machine has nothing more, bounded.
			for range MaxTranscriptReads {
				reply, err := b.ChatEvents(m, f, chat, last)
				if err != nil {
					keep(err)
					break
				}
				res.replies = append(res.replies, reply)
				next, progressed := NextAfter(last, reply)
				last = next
				if !reply.More || !progressed {
					break
				}
			}
		}
		return res, nil
	}, func(res readResult, _ error) {
		if res.got.Runs {
			w.runs = res.runs
		}
		if res.got.Tasks {
			w.tasks = res.tasks
		}
		if res.got.Chats {
			w.chats = res.chats
		}
		if res.got.Questions {
			w.questions = res.questions
		}
		if res.chat != "" && res.chat == w.openChat {
			for _, reply := range res.replies {
				w.tr.Merge(reply)
			}
		}
		if res.err != nil {
			w.err = res.err.Error()
		} else {
			w.err = ""
		}
		w.reading = false
		w.a.s.Invalidate()
		w.pump()
	})
}

// act runs a remote action; the lists are read again after it (guard).
func (w *workspaceTab) act(work func() error, after func()) {
	shell.Go(w.a.s, func() (struct{}, error) { return struct{}{}, work() }, func(_ struct{}, err error) {
		if err != nil {
			w.err = err.Error()
			return
		}
		w.err = ""
		if after != nil {
			after()
		}
		w.read(Reads{Runs: true, Tasks: true, Chats: true, Questions: true})
	})
}

func (w *workspaceTab) pickChat(id string) {
	w.tr = NewTranscript()
	w.openChat = id
	w.read(Reads{Transcript: true})
}

func (w *workspaceTab) connect() {
	w.a.Connect(w.machine, func(e string) { w.err = e })
}

// Layout draws the tab by what it is.
func (w *workspaceTab) Layout(gtx C) D {
	switch {
	case w.machine == "":
		return w.u.page(gtx, w.machineList())
	case w.folder == "":
		return w.u.page(gtx, w.folderList())
	}
	return w.u.page(gtx, w.workspace())
}

func (w *workspaceTab) errorRow() layout.Widget {
	if w.err == "" {
		return nil
	}
	return w.u.bar(ToneError, w.u.wrap(w.err, "--danger"))
}

// machineList is "Open Remote Workspace…": the machines (MachineList).
func (w *workspaceTab) machineList() []layout.Widget {
	u, a := w.u, w.a
	rows := []layout.Widget{
		u.heading("Open Remote Workspace", 20),
		u.wrap("Drive Flint on another computer over your own ssh: its workflow runs, agent tasks and agent chats, with gates approved here. Start "+
			"its daemon first: flint daemon --allow-desktop --trust <folder>. Its files, search and git are in the Remote panel; language servers "+
			"and debugging there are not in this window yet.", "--fg-muted"),
	}
	if len(a.machines) == 0 {
		rows = append(rows, u.text("No machines yet. Add one under Settings ▸ Machines.", "--fg-muted"))
	}
	rows = append(rows, w.errorRow())
	for _, m := range a.machines {
		id := m.ID
		label := "Open"
		if w.busy == id {
			label = "Connecting…"
		}
		var badge layout.Widget
		if l := a.Link(id); l != nil && l.State == iremote.StateConnected {
			badge = u.badge("connected")
		}
		rows = append(rows, row(0, u.text(MachineLabel(m), ""), u.text(MachineAddress(m), "--fg-muted"), badge,
			u.small("open:"+id, label, controls.Primary, w.busy != "", func() {
				w.busy, w.err = id, ""
				a.Connect(id, func(e string) {
					w.busy = ""
					if e != "" {
						w.err = e
						return
					}
					a.OpenWorkspace(id, "")
				})
			})))
	}
	return compact(rows)
}

// banner is the connection's line (ConnectionBanner).
func (w *workspaceTab) banner() layout.Widget {
	u, st := w.u, w.a.Link(w.machine)
	b := WorkspaceBanner(st)
	if b == nil {
		return nil
	}
	failed := st != nil && st.State == iremote.StateFailed
	kind := ""
	if st != nil {
		kind = st.Kind
	}
	text := b.Text
	if failed {
		text = ErrorTitle(kind) + ". " + text
	}
	var btn layout.Widget
	switch {
	case st == nil || st.State == iremote.StateIdle:
		btn = u.small("connect", "Connect", controls.Primary, false, w.connect)
	case b.Retry:
		btn = u.small("connect", "Retry", controls.Primary, false, w.connect)
	}
	var steps layout.Widget
	if failed && ShowsInstallSteps(kind) {
		steps = u.small("steps", "Install steps", controls.Plain, false, func() {
			shell.Go(w.a.s, func() (iremote.InstallInstructions, error) { return w.a.b.InstallSteps(), nil },
				func(i iremote.InstallInstructions, _ error) { w.steps, w.shown = i.Steps, true })
		})
	}
	parts := []layout.Widget{row(0, u.wrap(text, ""), btn, steps, u.text(w.a.MachineName(w.machine), "--fg-muted"))}
	if w.shown {
		for i, s := range w.steps {
			parts = append(parts, u.wrap(strconv.Itoa(i+1)+". "+s.Title, ""))
			if s.Command != "" {
				parts = append(parts, indent(16, u.mono(s.Command)))
			}
			if s.Note != "" {
				parts = append(parts, indent(16, u.wrap(s.Note, "--fg-muted")))
			}
		}
	}
	return u.bar(b.Tone, col(parts...))
}

// folderList is the folders the machine's daemon serves (FolderList).
func (w *workspaceTab) folderList() []layout.Widget {
	u, a := w.u, w.a
	name := a.MachineName(w.machine)
	rows := []layout.Widget{u.heading(name, 20), w.banner(), w.errorRow()}
	fr := FolderRows(a.folders[w.machine], name)
	if len(fr) > 0 {
		rows = append(rows, u.text("The folders Flint on "+name+" serves. Trust is the machine's own decision.", "--fg-muted"))
	}
	for _, r := range fr {
		p := r.Path
		rows = append(rows, row(0, u.text(r.Name, ""), u.text(r.Path, "--fg-muted"), u.badge(r.Detail),
			u.small("folder:"+p, "Open", controls.Primary, false, func() { a.OpenWorkspace(w.machine, p) })))
	}
	if ActionsEnabled(a.Link(w.machine)) {
		rows = append(rows, u.small("disconnect", "Disconnect", controls.Plain, false, func() { a.Disconnect(w.machine) }))
	}
	return compact(rows)
}

// workspace is a folder's runs, agent tasks and chats (Workspace).
func (w *workspaceTab) workspace() []layout.Widget {
	u, a := w.u, w.a
	m, f := w.machine, w.folder
	b := a.b
	enabled := ActionsEnabled(a.Link(m))
	name := a.MachineName(m)
	rows := []layout.Widget{
		row(0, u.heading(name+" ▸ "+f, 20), u.small("files", "Files", controls.Plain, false, func() { a.s.ShowPanel(PanelID) })),
		w.banner(), w.errorRow(),
	}

	// Runs.
	rows = append(rows, row(-1, u.heading("Runs", 16), u.badge(strconv.Itoa(len(w.runs)))))
	rows = append(rows, w.newRunForm(enabled)...)
	var open *remoteproto.Run
	for i := range w.runs {
		r := &w.runs[i]
		id := r.ID
		title := r.Title
		if title == "" {
			title = r.Workflow
		}
		if r.ID == w.openRun {
			open = r
		}
		rows = append(rows, row(0, u.link("run:"+id, u.text(title, "--accent"), func() {
			if w.openRun == id {
				w.openRun = ""
			} else {
				w.openRun = id
			}
		}), u.text(r.Workflow, "--fg-muted"), u.badge(RunStateLabel(r.State))))
	}
	if open != nil {
		rows = append(rows, indent(16, col(w.runDetail(*open, enabled)...)))
	}

	// Agent tasks.
	rows = append(rows, row(-1, u.heading("Agent tasks", 16), u.badge(strconv.Itoa(len(w.tasks)))))
	rows = append(rows, w.newTaskForm(enabled)...)
	for _, t := range w.tasks {
		id := t.ID
		state := t.State
		if t.Blocked != "" {
			state += " (" + t.Blocked + ")"
		}
		var openChat layout.Widget
		for _, c := range w.chats {
			if c.Task == id {
				cid := c.ID
				openChat = u.small("taskchat:"+id, "Open chat", controls.Plain, false, func() { w.pickChat(cid) })
				break
			}
		}
		rows = append(rows, row(0, u.text(t.Title, ""), u.text(t.Branch, "--fg-muted"), u.badge(state), openChat,
			u.small("stoptask:"+id, "Stop", controls.Plain, !enabled || !TaskStoppable(t.State), func() {
				w.act(func() error { return b.StopTask(m, f, id) }, nil)
			})))
	}

	// Chats and questions.
	rows = append(rows, row(-1, u.heading("Chats", 16), u.badge(strconv.Itoa(len(w.chats)))))
	for _, c := range w.chats {
		id := c.ID
		agent := c.Agent
		if agent == "" {
			agent = "agent"
		}
		rows = append(rows, row(0, u.link("chat:"+id, u.text(agent+" · "+short(id, 8), "--accent"), func() { w.pickChat(id) }), u.badge(c.State)))
	}
	for _, q := range w.questions {
		q := q
		key := q.Chat + "/" + q.Request
		parts := []layout.Widget{u.text(q.Title, "")}
		if q.Input != "" {
			parts = append(parts, u.mono(q.Input))
		}
		parts = append(parts, row(-1,
			u.small("allow:"+key, QuestionButtons[0], controls.Primary, !enabled, func() {
				w.act(func() error { return b.Allow(m, f, q.Chat, q.Request) }, nil)
			}),
			u.small("deny:"+key, QuestionButtons[1], controls.Plain, !enabled, func() {
				w.act(func() error { return b.Deny(m, f, q.Chat, q.Request) }, nil)
			})))
		rows = append(rows, u.bar(ToneBusy, col(parts...)))
	}
	if w.openChat != "" {
		rows = append(rows, w.chatPane(enabled)...)
	}
	return compact(rows)
}

func short(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func compact(ws []layout.Widget) []layout.Widget {
	out := ws[:0]
	for _, w := range ws {
		if w != nil {
			out = append(out, w)
		}
	}
	return out
}

func (w *workspaceTab) newRunForm(enabled bool) []layout.Widget {
	u := w.u
	if !w.newRun {
		return []layout.Widget{u.small("newrun", "Run Workflow…", controls.Plain, !enabled, func() { w.newRun = true })}
	}
	sel := get(u.sels, "workflow")
	if sel.Value == "" && len(w.workflows) > 0 {
		sel.Value = w.workflows[0]
	}
	opts := make([]controls.Option, len(w.workflows))
	for i, wf := range w.workflows {
		opts[i] = controls.Option{Value: wf, Label: wf}
	}
	task, taskW := u.area("runtask", controls.TextAreaProps{Size: controls.SM, Placeholder: "What should the run deliver?"})
	agent, agentW := u.input("runagent", controls.InputProps{Size: controls.SM, Placeholder: "Agent (optional)"})
	m, f, b := w.machine, w.folder, w.a.b
	return []layout.Widget{
		row(-1, u.text("Workflow", ""), func(gtx C) D { return sel.Layout(gtx, u.k, controls.SelectProps{Options: opts, Size: controls.SM}) }),
		taskW, agentW,
		row(-1,
			u.small("runstart", "Start", controls.Primary, !enabled || sel.Value == "" || strings.TrimSpace(task.Text()) == "", func() {
				wf, t, ag := sel.Value, task.Text(), agent.Text()
				shell.Go(w.a.s, func() (remoteproto.Run, error) { return b.StartRun(m, f, wf, t, ag) }, func(r remoteproto.Run, err error) {
					if err != nil {
						w.err = err.Error()
						return
					}
					w.err, w.openRun, w.newRun = "", r.ID, false
					task.SetText("")
					w.read(Reads{Runs: true, Tasks: true, Chats: true, Questions: true})
				})
			}),
			u.small("runcancel", "Cancel", controls.Plain, false, func() { w.newRun = false })),
	}
}

func (w *workspaceTab) newTaskForm(enabled bool) []layout.Widget {
	u := w.u
	if !w.newTask {
		return []layout.Widget{u.small("newtask", "New Agent Task…", controls.Plain, !enabled, func() { w.newTask = true })}
	}
	desc, descW := u.area("taskdesc", controls.TextAreaProps{Size: controls.SM, Placeholder: "What should the agent do?"})
	agent, agentW := u.input("taskagent", controls.InputProps{Size: controls.SM, Placeholder: "Agent (optional)"})
	m, f, b := w.machine, w.folder, w.a.b
	return []layout.Widget{descW, agentW, row(-1,
		u.small("taskcreate", "Create", controls.Primary, !enabled || strings.TrimSpace(desc.Text()) == "", func() {
			d, ag := desc.Text(), agent.Text()
			w.act(func() error { _, err := b.NewTask(m, f, d, ag); return err }, func() {
				w.newTask = false
				desc.SetText("")
			})
		}),
		u.small("taskcancel", "Cancel", controls.Plain, false, func() { w.newTask = false }))}
}

// runDetail is an open run's steps and actions (RunDetail).
func (w *workspaceTab) runDetail(r remoteproto.Run, enabled bool) []layout.Widget {
	u := w.u
	m, f, b, id := w.machine, w.folder, w.a.b, r.ID
	acts := RunActionsOf(r.Actions)
	var out []layout.Widget
	if r.Error != "" {
		out = append(out, u.bar(ToneError, u.wrap(r.Error, "--danger")))
	}
	for i, s := range r.Steps {
		s := s
		state := s.State
		if state == "" {
			state = "pending"
		}
		out = append(out, row(-1, u.text(strconv.Itoa(i+1)+". "+s.Title, ""), u.badge(state), u.text(s.Kind, "--fg-muted")))
		if s.Question != nil {
			out = append(out, indent(16, u.wrap("Waiting for an answer in a chat: "+s.Question.Title, "--fg-muted")))
		}
		if s.Failures != "" {
			out = append(out, indent(16, u.mono(s.Failures)))
		}
		if s.Output != "" {
			out = append(out, indent(16, u.mono(s.Output)))
		}
		var logBtn, backBtn layout.Widget
		kept := false
		for _, o := range s.Outputs {
			kept = kept || o.Kept
		}
		if s.Kind == "script" && kept {
			logBtn = u.small("log:"+s.ID, "Show log", controls.Plain, false, func() {
				shell.Go(w.a.s, func() (remoteproto.StepOutput, error) { return b.RunLog(m, f, id, s.ID, 0) },
					func(l remoteproto.StepOutput, err error) {
						if err != nil {
							w.err = err.Error()
							return
						}
						w.log = &struct{ step, text string }{s.Title, l.Text}
					})
			})
		}
		if acts.SendBack {
			backBtn = u.small("back:"+s.ID, "Send back…", controls.Plain, !enabled, func() { w.backStep = s.ID })
		}
		if logBtn != nil || backBtn != nil {
			out = append(out, indent(16, row(-1, logBtn, backBtn)))
		}
	}
	var btns []layout.Widget
	if acts.Approve {
		btns = append(btns, u.small("approve", "Approve…", controls.Primary, !enabled, func() {
			w.act(func() error { _, err := b.Approve(m, f, id); return err }, nil)
		}))
	}
	if acts.Retry {
		btns = append(btns, u.small("retry", "Retry", controls.Plain, !enabled, func() {
			w.act(func() error { _, err := b.Retry(m, f, id); return err }, nil)
		}))
	}
	if acts.Stop {
		btns = append(btns, u.small("stoprun", "Stop", controls.Plain, !enabled, func() {
			w.act(func() error { _, err := b.StopRun(m, f, id); return err }, nil)
		}))
	}
	if len(btns) > 0 {
		out = append(out, row(-1, btns...))
	}
	if w.backStep != "" {
		note, noteW := u.area("backnote", controls.TextAreaProps{Size: controls.SM, Placeholder: "What should the step's agent change?"})
		step := w.backStep
		out = append(out, noteW, row(-1,
			u.small("backsend", "Send back", controls.Primary, !enabled, func() {
				n := note.Text()
				w.act(func() error { _, err := b.SendBack(m, f, id, step, n); return err }, func() {
					w.backStep = ""
					note.SetText("")
				})
			}),
			u.small("backcancel", "Cancel", controls.Plain, false, func() { w.backStep = "" })))
	}
	if w.log != nil {
		out = append(out, row(-1, u.text(w.log.step, ""), u.small("logclose", "Close", controls.Plain, false, func() { w.log = nil })),
			u.mono(w.log.text))
	}
	if len(r.Log) > 0 {
		out = append(out, u.text("Log", "--fg-muted"))
		for _, l := range r.Log {
			out = append(out, u.wrap(l.Text, "--fg-muted"))
		}
	}
	return out
}

// chatPane is a chat's transcript, a composer and Stop (ChatPane).
func (w *workspaceTab) chatPane(enabled bool) []layout.Widget {
	u := w.u
	var chat *remoteproto.Chat
	for i := range w.chats {
		if w.chats[i].ID == w.openChat {
			chat = &w.chats[i]
		}
	}
	var out []layout.Widget
	if w.tr.Cut {
		out = append(out, u.text("— "+TranscriptCutNote+" —", "--fg-faint"))
	} else if w.tr.Earlier {
		out = append(out, u.text("— "+EarlierNote(w.a.MachineName(w.machine))+" —", "--fg-faint"))
	}
	md := make(map[*agents.Item]*itemMarkdown, len(w.tr.Chat.Items))
	for _, it := range w.tr.Chat.Items {
		if m := w.md[it]; m != nil {
			md[it] = m
		}
	}
	w.md = md // drops the views of items no longer shown
	for _, it := range w.tr.Chat.Items {
		out = append(out, w.item(it))
	}
	canSend := enabled && chat != nil && ChatAcceptsMessages(chat.Live, chat.State)
	hint := "The agent is working or waiting for you"
	if canSend {
		hint = "Message the agent"
	}
	msg, msgW := u.area("message", controls.TextAreaProps{Size: controls.SM, Placeholder: hint, Disabled: !canSend})
	m, f, b, id := w.machine, w.folder, w.a.b, w.openChat
	out = append(out, msgW, row(-1,
		u.small("send", "Send", controls.Primary, !canSend || strings.TrimSpace(msg.Text()) == "", func() {
			text := msg.Text()
			msg.SetText("")
			shell.Go(w.a.s, func() (struct{}, error) { return struct{}{}, b.SendMessage(m, f, id, text) }, func(_ struct{}, err error) {
				if err != nil {
					w.err = err.Error()
					if msg.Text() == "" {
						msg.SetText(text)
					}
					return
				}
				w.err = ""
			})
		}),
		u.small("stopchat", "Stop", controls.Plain, !enabled || chat == nil || !chat.Live, func() {
			w.act(func() error { return b.StopChat(m, f, id) }, func() { w.a.s.Toast("Chat stopped", shell.ToastInfo) })
		})))
	return out
}

// item draws a transcript entry as text: who, then what.
func (w *workspaceTab) item(it *agents.Item) layout.Widget {
	u := w.u
	switch it.Type {
	case agents.ItemUser:
		who := "You"
		if it.From != "" {
			who = "From " + it.From
		}
		return col(u.text(who, "--fg-muted"), w.markdown(it))
	case agents.ItemAssistant:
		return w.markdown(it)
	case agents.ItemThought:
		// As the agents area draws a thought (ChatMessage role="thought").
		return func(gtx C) D {
			return layout.Inset{Left: 8}.Layout(gtx, col(u.text("thinking", "--fg-muted"), w.markdown(it)))
		}
	case agents.ItemTool:
		c := it.Call
		title := c.Title
		if title == "" {
			title = c.Kind
		}
		if title == "" {
			title = "tool"
		}
		parts := []layout.Widget{row(-1, u.text(title, ""), u.badge(c.Status))}
		for i, p := range c.Paths {
			if i == 4 {
				break
			}
			parts = append(parts, u.text(p, "--fg-muted"))
		}
		if c.Input != "" {
			parts = append(parts, u.mono(c.Input))
		}
		if c.Output != "" {
			parts = append(parts, u.mono(c.Output))
		}
		return u.bar(ToneQuiet, col(parts...))
	case agents.ItemError:
		return u.wrap(it.Text(), "--danger")
	}
	return func(gtx C) D { return D{} }
}

// itemMarkdown is a transcript message's Markdown view (ChatMarkdown).
type itemMarkdown struct {
	v       *markdown.View
	version int
}

// markdown draws a message's text as Markdown, re-read when it changed.
func (w *workspaceTab) markdown(it *agents.Item) layout.Widget {
	m := w.md[it]
	if m == nil {
		m = &itemMarkdown{v: markdown.New(markdown.Options{Compact: true, Embedded: true, Invalidate: w.a.s.Invalidate}), version: -1}
		w.md[it] = m
	}
	if m.version != it.Version {
		m.version = it.Version
		m.v.SetSource(it.Text())
	}
	s := w.a.s
	return func(gtx C) D { return m.v.Layout(gtx, s.Theme, s.UIShaper) }
}
