package agents

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"flint/internal/git"
	"flint/nativeui/shell"
)

// The Agent Tasks panel's state and actions (store/agentTasks.ts). State
// changes come as tasks:changed; the changed-file counts follow file
// events. Lists are re-read only while a panel that shows them is open
// (followTasks), and on the events, never by a timer.

type taskStore struct {
	list     []TaskView
	changes  map[string]git.DiffStat
	expanded map[string]bool
	busy     map[string]bool
	err      string
	loaded   bool

	listWait, countWait debounce
	pending             []string // tasks whose counts wait for the burst to settle
}

func (t *taskStore) init() {
	t.changes, t.expanded, t.busy = map[string]git.DiffStat{}, map[string]bool{}, map[string]bool{}
}

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func btoa(b bool) string { return strconv.FormatBool(b) }

// Tasks are the tasks listed now.
func (a *Area) Tasks() []TaskView { return slices.Clone(a.tasks.list) }

// follow starts or stops following the tasks: a panel that shows them was
// shown or hidden (followTasks).
func (a *Area) follow(on bool) {
	if on {
		a.followed++
		if a.followed == 1 {
			a.LoadTasks(true)
		}
		return
	}
	a.followed = max(0, a.followed-1)
}

func (t *taskStore) relist(a *Area) {
	t.listWait.run(a.s, 100*time.Millisecond, func() { a.LoadTasks(false) })
}

// filesChanged recounts the tasks whose worktree changed, once the burst
// settled.
func (t *taskStore) filesChanged(a *Area, paths []string) {
	if a.followed == 0 {
		return
	}
	ids := TasksTouchedBy(paths, t.list)
	t.recount(a, ids)
}

// recountAll recounts every task once the burst settled (git:changed).
func (t *taskStore) recountAll(a *Area) {
	ids := make([]string, len(t.list))
	for i, x := range t.list {
		ids[i] = x.ID
	}
	t.recount(a, ids)
}

func (t *taskStore) recount(a *Area, ids []string) {
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		if !slices.Contains(t.pending, id) {
			t.pending = append(t.pending, id)
		}
	}
	t.countWait.run(a.s, 800*time.Millisecond, func() {
		batch := t.pending
		t.pending = nil
		a.loadChanges(batch)
	})
}

// LoadTasks lists the tasks of every folder of the window; with counts it
// then reads what each changed (loadTasks, loadChanges). then, if given,
// runs once the list is read (or failed).
func (a *Area) LoadTasks(counts bool, then ...func()) {
	roots := a.s.Workspace().Roots
	shell.Go(a.s, func() ([]TaskView, error) { return a.b.ListAll(roots) }, func(list []TaskView, err error) {
		defer func() {
			for _, f := range then {
				f()
			}
		}()
		if err != nil {
			a.tasks.err = err.Error()
			return
		}
		slices.SortStableFunc(list, func(x, y TaskView) int {
			if x.CreatedAt != y.CreatedAt {
				return int(y.CreatedAt - x.CreatedAt)
			}
			return strings.Compare(x.Title, y.Title)
		})
		a.tasks.list, a.tasks.err, a.tasks.loaded = list, "", true
		for id := range a.tasks.changes {
			if !slices.ContainsFunc(list, func(t TaskView) bool { return t.ID == id }) {
				delete(a.tasks.changes, id)
			}
		}
		a.revealSettled()
		a.followTaskCI()
		if counts {
			a.loadChanges(nil)
		}
	})
}

// loadChanges re-reads what the given tasks (nil: every live one) changed.
func (a *Area) loadChanges(ids []string) {
	for _, t := range a.tasks.list {
		if t.Stale || ids != nil && !slices.Contains(ids, t.ID) {
			continue
		}
		id := t.ID
		shell.Go(a.s, func() (git.DiffStat, error) { return a.b.Changes(id) }, func(d git.DiffStat, err error) {
			if err == nil { // a worktree removed meanwhile shows as stale next
				a.tasks.changes[id] = d
			}
		})
	}
}

// ToggleChanges shows or hides a task's changed files.
func (a *Area) ToggleChanges(t TaskView) {
	open := !a.tasks.expanded[t.ID]
	a.tasks.expanded[t.ID] = open
	if open {
		a.loadChanges([]string{t.ID})
	}
}

// chatOf is the open chat working in a task's folder, the latest first.
func (a *Area) chatOf(t TaskView) string {
	for i := len(a.order) - 1; i >= 0; i-- {
		if c := a.chats[a.order[i]]; c != nil && c.info.Cwd == t.Worktree {
			return a.order[i]
		}
	}
	return ""
}

// OpenTask shows the task's chat, or starts one in its worktree
// (openTask). The tasks of a joint group have one chat, in the lead's
// worktree. done, if given, gets the chat ("" for none).
func (a *Area) OpenTask(t TaskView, done ...func(chat string)) {
	target := JointLead(t, a.tasks.list)
	if target.Joint != "" && !target.Lead {
		a.s.Toast("This task shares one agent chat with its group, and the group's lead task is not listed: its repository may not be open in this window", shell.ToastError)
		for _, f := range done {
			f("")
		}
		return
	}
	a.showFolder(target.Worktree)
	if id := a.chatOf(target); id != "" {
		a.unsettle(id)
		a.s.ActivateTab(ChatTabID(id))
		for _, f := range done {
			f(id)
		}
		return
	}
	// The task's earlier conversation (its tab is gone, e.g. after a
	// restart): reopened dormant, the agent picks it up with the next
	// message, rather than a new chat that knows nothing of it.
	if saved, ok := ResumableChat(target); ok {
		id := a.restoreChat(saved)
		a.unsettle(id)
		a.s.ActivateTab(ChatTabID(id))
		for _, f := range done {
			f(id)
		}
		return
	}
	a.StartChat(target.Agent, target.Worktree, done...)
}

// AskAboutTask hands a failed task to its agent: a draft in the task's
// chat, for the user to send (askAgentAboutTask).
func (a *Area) AskAboutTask(t TaskView) {
	a.OpenTask(t, func(chat string) {
		if chat == "" {
			return
		}
		a.Ask(AskRequest{Prompt: FailurePrompt(t), Root: JointLead(t, a.tasks.list).Worktree})
	})
}

func (a *Area) withBusy(t TaskView, work func() error, done func(error)) {
	if a.tasks.busy[t.ID] {
		return
	}
	a.tasks.busy[t.ID] = true
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, work() }, func(_ struct{}, err error) {
		a.tasks.busy[t.ID] = false
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
		if done != nil {
			done(err)
		}
	})
}

// StartQueuedNow starts a queued task although the limit of working tasks
// is reached (startQueuedNow).
func (a *Area) StartQueuedNow(t TaskView) {
	var started TaskView
	a.withBusy(t, func() (err error) { started, err = a.b.StartNow(t.ID); return err }, func(err error) {
		if err != nil {
			return
		}
		a.LoadTasks(false)
		// Go starts a joint group's chat, and a project item's, itself.
		if started.Joint != "" || started.FlintStarts {
			return
		}
		a.beginTask(started, t.Prompt)
	})
}

// beginTask starts a task's chat and sends its description, then tells Go
// the start is over, whether the turn began or not (beginTask).
func (a *Area) beginTask(t TaskView, text string) {
	id := t.ID
	a.showFolder(t.Worktree)
	a.StartChat(t.Agent, t.Worktree, func(chat string) {
		if chat != "" {
			a.SetDraft(chat, text)
			a.Send(chat)
		}
		go func() { _ = a.b.StartDone(id) }()
	})
}

// MergeTask merges the task into its base checkout after asking (mergeTask);
// done learns whether it was merged.
func (a *Area) MergeTask(t TaskView, done func(merged bool)) {
	a.s.Confirm(fmt.Sprintf("Merge %s (%d commit(s)) into %s?", t.Branch, t.Ahead, t.Base), "Merge", func(ok bool) {
		if !ok {
			done(false)
			return
		}
		var res MergeResult
		a.withBusy(t, func() (err error) { res, err = a.b.Merge(t.ID); return err }, func(err error) {
			switch {
			case err != nil:
				done(false)
			case res.Merged:
				a.s.Toast("Merged "+t.Branch+" into "+t.Base, shell.ToastInfo)
				done(true)
			default:
				list := strings.Join(res.Conflicts[:min(5, len(res.Conflicts))], ", ")
				if len(res.Conflicts) > 5 {
					list += ", …"
				}
				// The web UI offers to merge the base into the task and let
				// an agent resolve the conflicts in a terminal; that needs
				// the terminals area (open points).
				a.s.Toast("Merging into "+t.Base+" would conflict in "+list+". Nothing was changed.", shell.ToastError)
				done(false)
			}
		})
	})
}

// CreatePullRequest pushes the branch and opens a pull request; Go asks
// first (createTaskPullRequest).
func (a *Area) CreatePullRequest(t TaskView, done func(created bool)) {
	a.tasks.busy[t.ID] = true
	shell.Go(a.s, func() (string, error) { return a.b.CreatePullRequest(t.ID) }, func(url string, err error) {
		a.tasks.busy[t.ID] = false
		if err != nil {
			if !strings.Contains(err.Error(), "cancelled") {
				a.s.Toast(err.Error(), shell.ToastError)
			}
			done(false)
			return
		}
		a.s.Toast("Pull request created: "+url, shell.ToastInfo)
		done(true)
	})
}

// KeepTask keeps one task of a group: merges it or opens its pull request,
// then offers to remove the others (keepTask).
func (a *Area) KeepTask(t TaskView, merge bool) {
	after := func(kept bool) {
		if !kept {
			return
		}
		var others []TaskView
		for _, o := range a.tasks.list {
			if t.Group != "" && o.Group == t.Group && o.ID != t.ID {
				others = append(others, o)
			}
		}
		if len(others) == 0 {
			return
		}
		var names []string
		for _, o := range others {
			names = append(names, o.Branch)
		}
		what, label := fmt.Sprintf("%d tasks", len(others)), "Remove them"
		if len(others) == 1 {
			what, label = "task", "Remove it"
		}
		q := `Kept "` + t.Branch + `". Remove the other ` + what + ` of this comparison (` + strings.Join(names, ", ") +
			`)? Their chats are stopped and their worktrees deleted; Flint asks again before deleting uncommitted work or an unmerged branch.`
		a.s.Confirm(q, label, func(ok bool) {
			if ok {
				a.removeAll(others, func() {
					if a.Comparing() == t.Group {
						a.CloseCompare()
					}
				})
			}
		})
	}
	if merge {
		a.MergeTask(t, after)
	} else {
		a.CreatePullRequest(t, after)
	}
}

func (a *Area) removeAll(ts []TaskView, done func()) {
	if len(ts) == 0 {
		done()
		return
	}
	a.removeTask(ts[0], true, func() { a.removeAll(ts[1:], done) })
}

// RemoveTask removes a task after asking; its chats are stopped first
// (removeTask).
func (a *Area) RemoveTask(t TaskView) { a.removeTask(t, false, func() {}) }

func (a *Area) removeTask(t TaskView, asked bool, next func()) {
	if roots := a.s.Workspace().Roots; len(roots) > 0 && roots[0] == t.Worktree {
		a.s.Toast("The task's folder is this window's main folder: open another folder first", shell.ToastError)
		next()
		return
	}
	shell.Go(a.s, func() (RemoveInfo, error) { return a.b.RemoveCheck(t.ID) }, func(info RemoveInfo, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			next()
			return
		}
		what := "Its chats are stopped and the folder " + t.Worktree + " is deleted."
		if t.Stale {
			what = "The task is forgotten (its folder is already gone)."
		}
		if j := RemoveJointNote(info); j != "" {
			what += " " + j
		}
		discard, branch := RemoveQuestions(info)
		which := ""
		if asked {
			which = t.Branch + ": "
		}
		steps := []func(cont func(bool)){}
		if !asked {
			steps = append(steps, func(cont func(bool)) { a.s.Confirm(`Remove the task "`+t.Title+`"? `+what, "Remove", cont) })
		}
		if discard != "" {
			steps = append(steps, func(cont func(bool)) { a.s.Confirm(which+discard, "Delete them", cont) })
		}
		deleteBranch := false
		if branch != "" {
			steps = append(steps, func(cont func(bool)) {
				a.s.Confirm(which+branch, "Delete branch", func(ok bool) { deleteBranch = ok; cont(true) })
			})
		}
		chain(steps, func(ok bool) {
			if !ok {
				next()
				return
			}
			a.stopChatsIn(t.Worktree)
			if info.StopsJointChat {
				if lead := JointLead(t, a.tasks.list); lead.ID != t.ID {
					a.stopChatsIn(lead.Worktree)
				}
			}
			var res RemoveResult
			opts := RemoveOptions{DiscardChanges: discard != "", DeleteBranch: deleteBranch}
			a.withBusy(t, func() (err error) { res, err = a.b.Remove(t.ID, opts); return err }, func(err error) {
				if err == nil {
					msg := "Task removed"
					if res.BranchKept {
						msg = "Task removed; the branch " + t.Branch + " was kept"
					}
					a.s.Toast(msg, shell.ToastInfo)
					a.LoadTasks(false)
				}
				next()
			})
		})
	})
}

// chain runs confirmation steps one after the other; done(false) at the
// first no.
func chain(steps []func(cont func(bool)), done func(bool)) {
	if len(steps) == 0 {
		done(true)
		return
	}
	steps[0](func(ok bool) {
		if !ok {
			done(false)
			return
		}
		chain(steps[1:], done)
	})
}

// stopChatsIn closes the chats working in folder (their agents stop).
func (a *Area) stopChatsIn(folder string) {
	for _, id := range slices.Clone(a.order) {
		if c := a.chats[id]; c != nil && isWithin(folder, c.info.Cwd) {
			a.s.CloseTab(ChatTabID(id))
		}
	}
}

// OpenNewTask opens the New Agent Task form in the Agent Tasks panel.
func (a *Area) OpenNewTask() {
	a.s.ShowPanel(PanelTasks)
	a.tasksPanel.openForm()
}

// StartTasks creates the tasks of a new description and starts the ones Go
// gave a slot; the others are queued (startTask). done gets an error
// message, "" when the tasks exist.
func (a *Area) StartTasks(description string, agents []string, base string, done func(problem string)) {
	req := NewTaskGroup{Dir: a.s.ActiveRoot(), Description: description, Base: base, Agents: agents}
	shell.Go(a.s, func() ([]TaskView, error) { return a.b.CreateGroup(req) }, func(ts []TaskView, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		done("")
		a.LoadTasks(false)
		queued := 0
		for _, t := range ts {
			if t.State == "queued" {
				queued++
			}
		}
		if queued == 1 {
			a.s.Toast("1 task is queued: it starts when a working task settles", shell.ToastInfo)
		} else if queued > 1 {
			a.s.Toast(fmt.Sprintf("%d tasks are queued: they start when a working task settles", queued), shell.ToastInfo)
		}
		for _, t := range ts {
			if t.State != "queued" {
				a.beginTask(t, strings.TrimSpace(description))
			}
		}
	})
}
