package projects

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	fp "flint/internal/features/projects"
	"flint/nativeui/workflows/cards"
)

// The pure rules of the panel and the board (projects.ts, issues.ts,
// cardParts.ts), tested without a window.

// Statuses: the panel's order and the board's columns.
var (
	PanelStatuses = []string{"doing", "review", "todo", "done"}
	BoardStatuses = []string{"todo", "doing", "review", "done"}
)

var statusLabels = map[string]string{"todo": "To do", "doing": "Doing", "review": "Review", "done": "Done"}

func isStatus(s string) bool { _, ok := statusLabels[s]; return ok }

// StatusLabel is a status in words.
func StatusLabel(s string) string {
	if l, ok := statusLabels[s]; ok {
		return l
	}
	return s
}

// GroupByStatus is the items of each status in the order they arrived; an
// unknown status counts as todo.
func GroupByStatus(items []fp.ItemView) map[string][]fp.ItemView {
	out := map[string][]fp.ItemView{}
	for _, it := range items {
		s := it.Status
		if !isStatus(s) {
			s = "todo"
		}
		out[s] = append(out[s], it)
	}
	return out
}

// AgentText is the agent an item runs with: its own, else the default.
func AgentText(item fp.ItemView, defaultAgent string) string {
	if item.Agent != "" {
		return item.Agent
	}
	if defaultAgent != "" {
		return "default: " + defaultAgent
	}
	return "default: no agent available"
}

// ReposText is "api, web", or "active folder" for an item naming none.
func ReposText(item fp.ItemView) string {
	if len(item.Repos) == 0 {
		return "active folder"
	}
	return strings.Join(item.Repos, ", ")
}

// Delegate fixes (DelegateFix).
const (
	FixLocate = "locate"
	FixAttach = "attach"
	FixTrust  = "trust"
	FixFolder = "folder"
	FixNone   = "none"
)

// DelegateIssue is why Delegate would be refused now and what can be done.
type DelegateIssue struct {
	Fix, Repo, URL, Folder, Message string
}

// DelegateIssues is what stands in the way of Delegate, most urgent first.
func DelegateIssues(item fp.ItemView, repos []fp.RepositoryView, root string) []DelegateIssue {
	if item.AgentProblem != "" {
		return []DelegateIssue{{Fix: FixNone, Message: item.AgentProblem}}
	}
	if len(item.Repos) == 0 {
		if root != "" {
			return nil
		}
		return []DelegateIssue{{Fix: FixFolder, Message: "The item names no repository, so it runs in the active folder: open the folder it is for first."}}
	}
	var out []DelegateIssue
	for _, name := range item.Repos {
		i := slices.IndexFunc(repos, func(r fp.RepositoryView) bool { return r.Name == name })
		if i < 0 {
			out = append(out, DelegateIssue{Fix: FixNone, Repo: name, Message: fmt.Sprintf("The item names the repository %q, which flint-project.json does not list.", name)})
		} else if is := RepoIssue(repos[i]); is != nil {
			out = append(out, *is)
		}
	}
	return out
}

// RepoIssue is what keeps a repository from being used by Delegate.
func RepoIssue(r fp.RepositoryView) *DelegateIssue {
	b := DelegateIssue{Repo: r.Name, URL: r.URL, Folder: r.Folder}
	switch {
	case r.Problem != "":
		b.Fix, b.Message = FixLocate, r.Name+": "+r.Problem
	case r.Folder == "":
		b.Fix, b.Message = FixLocate, "No checkout of "+r.Name+" was found: locate it."
	case !r.InWorkspace:
		b.Fix, b.Message = FixAttach, fmt.Sprintf("%s (%s) is not in the workspace yet.", r.Name, r.Folder)
	case !r.Trusted:
		b.Fix, b.Message = FixTrust, fmt.Sprintf("%s (%s) is in Restricted Mode: trust the folder first.", r.Name, r.Folder)
	default:
		return nil
	}
	return &b
}

// DelegateStep is the walk-through's next step: Kind "delegate", "fix" or
// "stuck".
type DelegateStep struct {
	Kind    string
	Issue   DelegateIssue
	Sig     string
	Message string
}

// NextDelegateStep decides the next step from the issues left and the
// signature of the issue the previous step fixed.
func NextDelegateStep(issues []DelegateIssue, last string) DelegateStep {
	if len(issues) == 0 {
		return DelegateStep{Kind: "delegate"}
	}
	is := issues[0]
	sig := is.Fix + ":" + is.Repo + ":" + is.Folder
	if is.Fix == FixNone || is.Fix == FixFolder || sig == last {
		return DelegateStep{Kind: "stuck", Message: "Delegate can't go on: " + is.Message}
	}
	return DelegateStep{Kind: "fix", Issue: is, Sig: sig}
}

func lines(parts ...string) string { return strings.Join(parts, "\n") }

func withNote(base []string, note string) string {
	if note != "" {
		base = append(base, "", note)
	}
	return lines(base...)
}

// LocateQuestion is asked before the folder picker of Locate….
func LocateQuestion(repo, url, note string) string {
	return withNote([]string{
		fmt.Sprintf("Locate your checkout of %q", repo), "",
		fmt.Sprintf("Flint needs a folder on this computer that is a git checkout of %s (a remote with that URL).", url),
		"It is remembered on this computer only, not in the project.",
	}, note)
}

// NoCheckoutQuestion is Delegate's question for a repository with no
// checkout: locate one, or clone it.
func NoCheckoutQuestion(repo, url, note string) string {
	return withNote([]string{
		fmt.Sprintf("There is no checkout of %q on this computer", repo), "", url, "",
		"Locate… takes a folder that already is a checkout of it. Clone… asks for a folder to clone it into, then shows the URL and the destination once more before it runs git.",
	}, note)
}

// TogetherNote is the sentence about an item that runs as one agent.
func TogetherNote(item fp.ItemView) string {
	if item.Together && len(item.Repos) > 1 {
		return "It runs as one agent across the repositories " + strings.Join(item.Repos, ", ") + ": every one of them must be usable before it starts."
	}
	return ""
}

// TrustQuestion is asked before trusting a repository's folder.
func TrustQuestion(repo, folder, note string) string {
	return withNote([]string{
		fmt.Sprintf("Trust the folder %s?", folder), "",
		repo + " is checked out there, and it is in Restricted Mode, so no agent can start in it.",
		"Trusting it turns Restricted Mode off for the whole folder from now on, not just for this Delegate: its hooks, settings and language servers run, and agents use the agent settings it holds. Trust it only if you trust its authors. Revoke Folder Trust turns it back on.",
	}, note)
}

// TrustProjectQuestion is asked before trusting a project's own folder.
func TrustProjectQuestion(name, folder string) string {
	return lines(fmt.Sprintf("Trust the folder %s?", folder), "",
		fmt.Sprintf("It holds the project %q. Trusted, agents can read its items with get_project, and Delegate stops asking before it sends an item.", name),
		"Trust is for the whole folder from now on: its hooks, settings and language servers run too. Trust it only if you trust its authors.")
}

// Marker is a small badge with a tone and a hint (RepoMarker, ItemMarker).
type Marker struct {
	Label string
	Tone  cards.Tone
	Hint  string
}

// RepoMarkers are the markers of a repository row.
func RepoMarkers(r fp.RepositoryView) []Marker {
	if r.Problem != "" {
		return []Marker{{"problem", "error", r.Problem}}
	}
	if r.Folder == "" {
		return []Marker{{"no checkout", "error", "No folder open in the window and no located folder has a remote with this URL: Locate… it"}}
	}
	var out []Marker
	if r.Located {
		out = append(out, Marker{"located", "muted", "Chosen with Locate… (remembered on this computer)"})
	}
	if !r.InWorkspace {
		out = append(out, Marker{"not in workspace", "warn", "Delegate adds the folder to the workspace first"})
	}
	if !r.Trusted {
		out = append(out, Marker{"Restricted Mode", "warn", "No agent can start here until you trust the folder"})
	}
	return out
}

// AllReposResolve: every repository can be used by Delegate now.
func AllReposResolve(repos []fp.RepositoryView) bool {
	for _, r := range repos {
		if RepoIssue(r) != nil {
			return false
		}
	}
	return true
}

// TaskPill is the state badge of an item's agent task: tone key, label, hint.
func TaskPill(t fp.TaskView) (string, string, string) {
	key, label, hint := cards.TaskState(t.State)
	if t.Merged {
		return "finished", "merged", "Merged into its base branch"
	}
	if t.Stale && !t.Gone {
		return "stale", "stale", "The worktree folder is gone"
	}
	if t.Error != "" {
		hint = t.Error
	}
	return key, label, hint
}

func jointLead(t fp.TaskView, all []fp.TaskView) fp.TaskView {
	if t.Joint == "" || t.Lead {
		return t
	}
	for _, o := range all {
		if o.Joint == t.Joint && o.Lead {
			return o
		}
	}
	return t
}

// CanOpenTask: Open finds the task's folder and chat (a member of a joint
// group goes to its lead).
func CanOpenTask(t fp.TaskView, all []fp.TaskView) bool {
	target := jointLead(t, all)
	if t.Joint != "" && !target.Lead {
		return false
	}
	return !target.Gone && !target.Stale && target.State != "queued"
}

// TaskRow is a task on its own, or the tasks of one joint group, lead first.
type TaskRow struct {
	Joint string
	Tasks []fp.TaskView
}

// GroupTasks is the item's tasks as rows.
func GroupTasks(tasks []fp.TaskView) []TaskRow {
	members := map[string][]fp.TaskView{}
	for _, t := range tasks {
		if t.Joint != "" {
			members[t.Joint] = append(members[t.Joint], t)
		}
	}
	var rows []TaskRow
	seen := map[string]bool{}
	for _, t := range tasks {
		all := members[t.Joint]
		if t.Joint == "" || len(all) < 2 {
			rows = append(rows, TaskRow{Tasks: []fp.TaskView{t}})
			continue
		}
		if seen[t.Joint] {
			continue
		}
		seen[t.Joint] = true
		var lead, rest []fp.TaskView
		for _, m := range all {
			if m.Lead {
				lead = append(lead, m)
			} else {
				rest = append(rest, m)
			}
		}
		rows = append(rows, TaskRow{Joint: t.Joint, Tasks: append(lead, rest...)})
	}
	return rows
}

// TaskRepo is "api", or "active folder".
func TaskRepo(t fp.TaskView) string {
	if t.Repo == "" {
		return "active folder"
	}
	return t.Repo
}

// JointHint is what a joint group's tasks have in common.
func JointHint(tasks []fp.TaskView) string {
	names := make([]string, len(tasks))
	for i, t := range tasks {
		names[i] = TaskRepo(t)
	}
	return fmt.Sprintf("One agent works in the worktrees of all %d tasks (%s). Its one chat is in the lead's worktree; Open on any of them shows it.", len(tasks), strings.Join(names, ", "))
}

// PickSelected is the project to show: the wanted one when known, else the
// first.
func PickSelected(infos []fp.ProjectInfo, wanted string) string {
	for _, i := range infos {
		if i.Path == wanted {
			return wanted
		}
	}
	if len(infos) > 0 {
		return infos[0].Path
	}
	return ""
}

// CanClose: Close Project applies to remembered projects only.
func CanClose(info *fp.ProjectInfo) bool { return info != nil && !info.Workspace }

// TouchesProject: a changed file is one the project reads.
func TouchesProject(folder string, paths []string) bool {
	if folder == "" {
		return false
	}
	base := strings.TrimRight(folder, "/")
	items := base + "/items"
	for _, p := range paths {
		if p == base+"/"+fp.ConfigFile || p == base+"/"+fp.OldConfigFile || p == items || strings.HasPrefix(p, items+"/") {
			return true
		}
	}
	return false
}

// BoardKind is the board tab's kind (BOARD_VIEW).
const BoardKind = "projects.board"

// BoardTabID is the board tab of a project folder.
func BoardTabID(folder string) string { return "contrib:" + BoardKind + ":" + folder }

// BoardTitle is the board tab's title.
func BoardTitle(name string) string { return "Project: " + name }

// BoardProblem is what a board shows instead of columns ("" when the
// project is known and readable; infos nil: not listed yet).
func BoardProblem(folder string, infos []fp.ProjectInfo, listed bool) string {
	if !listed {
		return ""
	}
	i := slices.IndexFunc(infos, func(p fp.ProjectInfo) bool { return p.Path == folder })
	if i < 0 {
		return "The project " + folder + " is not known any more: it was closed, or its folder left the workspace. Open it again with Open Project…."
	}
	if infos[i].Error != "" {
		return "The project cannot be read: " + infos[i].Error
	}
	return ""
}

// ProblemPrompt asks the agent to fix a problem file of the project.
func ProblemPrompt(name, path string, p fp.Problem) string {
	var what string
	switch p.File {
	case fp.OldConfigFile:
		what = fmt.Sprintf("The file is left over from the format of the Backlog preview: Flint reads %s and ignores it. Compare the two files; if %s has everything %s says, tell me that %s can be deleted (don't delete it yourself).", fp.ConfigFile, fp.ConfigFile, fp.OldConfigFile, fp.OldConfigFile)
	case fp.ContextFile:
		what = fmt.Sprintf("Fix the file so that Flint can give it to agents again: plain Markdown in UTF-8, at most %s characters, without control characters (other than tab and newline) or invisible ones, and not a link to a file outside the project's folder. Keep what it says.", thousands(fp.MaxContextChars))
	default:
		what = "Fix the file so that it follows the format of a project item (front matter with title, status, priority, agent and repos, then the text), and keep what it says."
	}
	return lines(fmt.Sprintf("Flint cannot use a file of the project %q (%s):", name, path), "", p.File+": "+p.Reason, "", what)
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// The old format (the Backlog preview).
var (
	RenameAction  = "Rename " + fp.OldConfigFile + " to " + fp.ConfigFile
	OldFormatNote = "This project is in the format of the Backlog preview (" + fp.OldConfigFile + "). Flint shows it read-only until the file is renamed: Delegate, New Item, status changes and the agent tools wait for that."
	OldFormatHint = "Read-only: rename " + fp.OldConfigFile + " to " + fp.ConfigFile + " first"
)

// ContextLine is what the Context line says and offers: Action "open",
// "add" or "".
type ContextLine struct {
	Text, Hint, Action string
	Problem            bool
}

// ContextLineOf is the context line of a project.
func ContextLineOf(c fp.ContextView, trusted bool) ContextLine {
	f := fp.ContextFile
	switch {
	case c.Exists && c.Problem != "":
		return ContextLine{f + " (not sent)", "Agents don't get " + f + " until it is fixed: " + c.Problem, "open", true}
	case c.Exists:
		return ContextLine{f, "Every agent Delegate starts gets " + f + " at the start of its first message, with where its item stands in the project", "open", false}
	case trusted:
		return ContextLine{"none", "Agents get their item and where it stands in the project. Add " + f + " to tell every one of them what the project is for, how its repositories fit together and when work is done", "add", false}
	}
	return ContextLine{"none", "This project has no " + f + ". Trust the project's folder to add one", "", false}
}

// TitlesOf is the titles of the items with these ids (ids for unknown ones).
func TitlesOf(ids []string, items []fp.ItemView) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id
		for _, it := range items {
			if it.ID == id {
				out[i] = it.Title
				break
			}
		}
	}
	return out
}

// JoinList is "a", "a and b", "a, b and c".
func JoinList(names []string) string {
	if len(names) <= 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// AreDone is "A is done" / "A and B are done".
func AreDone(names []string) string {
	if len(names) == 1 {
		return JoinList(names) + " is done"
	}
	return JoinList(names) + " are done"
}

// DependencyMarker is the marker of an item that cannot start (nil: none).
func DependencyMarker(item fp.ItemView, items []fp.ItemView) *Marker {
	if item.DependencyProblem != "" {
		return &Marker{"dependency problem", "error", item.DependencyProblem}
	}
	if item.Status == "done" {
		return nil
	}
	if item.Waiting != nil {
		return &Marker{"waiting to start", "warn", "Starts by itself when " + AreDone(TitlesOf(item.WaitingFor, items))}
	}
	if !item.Ready {
		return &Marker{"not ready", "warn", "Waits for " + JoinList(TitlesOf(item.WaitingFor, items)) + ": Delegate offers to start it when it is done"}
	}
	return nil
}

// TogetherMarker is the "one agent" marker (nil for other items).
func TogetherMarker(item fp.ItemView) *Marker {
	if !item.Together {
		return nil
	}
	return &Marker{"one agent", "muted", "Delegate starts one agent that works in all of " + strings.Join(item.Repos, ", ") + ", in one chat, instead of one agent per repository"}
}

// DependencyLines are the notes under an item, in order (tones: faint,
// warn, error as dependencyNotes maps them).
func DependencyLines(item fp.ItemView, items []fp.ItemView) []cards.Note {
	var out []cards.Note
	if item.DependencyProblem != "" {
		out = append(out, cards.Note{Text: item.DependencyProblem, Tone: "error"})
	}
	if len(item.After) > 0 && item.Status != "done" && item.DependencyProblem == "" {
		if len(item.WaitingFor) > 0 {
			out = append(out, cards.Note{Text: "waits for " + JoinList(TitlesOf(item.WaitingFor, items)), Tone: "warn"})
		} else {
			out = append(out, cards.Note{Text: "after " + JoinList(TitlesOf(item.After, items)) + " (done)", Tone: "faint"})
		}
	}
	if item.Waiting != nil {
		t := "ready: starts as soon as its checks pass"
		if len(item.WaitingFor) > 0 {
			t = "starts when " + AreDone(TitlesOf(item.WaitingFor, items))
		}
		out = append(out, cards.Note{Text: t, Tone: "faint"})
		if item.Waiting.Reason != "" {
			out = append(out, cards.Note{Text: "Last start failed: " + item.Waiting.Reason, Tone: "error"})
		}
	}
	return out
}

// NotReadyQuestion is Delegate's question for an item that is not ready.
func NotReadyQuestion(item fp.ItemView, waitingFor []string, items []fp.ItemView) string {
	parts := []string{fmt.Sprintf("Start %q when %s?", item.Title, AreDone(TitlesOf(waitingFor, items)))}
	if item.Together && len(item.Repos) > 1 {
		parts = append(parts, "", "It runs as one agent across the repositories "+strings.Join(item.Repos, ", ")+".")
	}
	parts = append(parts, "", "Nothing starts now. Flint then delegates it by itself, with every check Delegate makes at that time (the agent, the checkouts, trust). Cancel start takes it back.")
	return lines(parts...)
}

// WaitingToast is the toast after the user said yes to NotReadyQuestion.
func WaitingToast(title string, waitingFor []string, items []fp.ItemView) string {
	return fmt.Sprintf("%q starts when %s", title, AreDone(TitlesOf(waitingFor, items)))
}

// StartedText is "Started 2 agent tasks", or one agent across repositories.
func StartedText(item fp.ItemView, tasks int) string {
	if item.Together && tasks > 1 {
		return fmt.Sprintf("Started one agent across %d repositories", tasks)
	}
	return fmt.Sprintf("Started %d agent %s", tasks, plural(tasks, "task", "tasks"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

var endsSentence = regexp.MustCompile(`[.!?…]$`)

func sentence(s string) string {
	if endsSentence.MatchString(s) {
		return s
	}
	return s + "."
}

func autoTitle(a fp.AutoStart) string {
	if a.Title != "" {
		return a.Title
	}
	return a.ID
}

// AutoStartNotice is the desktop notification of an automatic start.
func AutoStartNotice(a fp.AutoStart) (title, body string) {
	t := autoTitle(a)
	if a.Error != "" {
		return fmt.Sprintf("Couldn't start %q", t), sentence(a.Error) + " It keeps waiting."
	}
	body = fmt.Sprintf("%d agent %s started", a.Tasks, plural(a.Tasks, "task", "tasks"))
	if a.Warning != "" {
		body += ", but " + a.Warning
	}
	return fmt.Sprintf("Started %q", t), body
}

// AutoStartToast is the toast of an automatic start; err for the error tone.
func AutoStartToast(a fp.AutoStart) (msg string, err bool) {
	t := autoTitle(a)
	if a.Error != "" {
		return fmt.Sprintf("Couldn't start %q: %s It keeps waiting.", t, sentence(a.Error)), true
	}
	base := fmt.Sprintf("Started %s (%d agent %s)", t, a.Tasks, plural(a.Tasks, "task", "tasks"))
	if a.Warning != "" {
		return base + ", but " + a.Warning, true
	}
	return base, false
}

// ReviewText is said when an item is ready for review.
func ReviewText(e fp.ItemEvent) string {
	t := e.Title
	if t == "" {
		t = e.ID
	}
	return fmt.Sprintf("%q is ready for review", t)
}

// CloneState is what the panel shows of a running clone.
type CloneState struct{ Repo, Destination, Progress string }

// CloneNotice is the notification of a clone that ended (ok false: none).
func CloneNotice(ev fp.CloneEvent) (title, body string, ok bool) {
	if !ev.Done || ev.Cancelled {
		return "", "", false
	}
	if ev.Error != "" {
		return "Couldn't clone " + ev.Repo, ev.Error, true
	}
	if ev.Destination != "" {
		return "Cloned " + ev.Repo, "Into " + ev.Destination, true
	}
	return "Cloned " + ev.Repo, "The clone finished", true
}

// ApplyCloneEvent is the clone after an event (nil: it ended).
func ApplyCloneEvent(cur *CloneState, ev fp.CloneEvent) *CloneState {
	if ev.Done {
		return nil
	}
	next := CloneState{Repo: ev.Repo, Destination: ev.Destination, Progress: ev.Progress}
	if next.Destination == "" && cur != nil {
		next.Destination = cur.Destination
	}
	if next.Progress == "" && cur != nil && cur.Repo == ev.Repo {
		next.Progress = cur.Progress
	}
	return &next
}

// CloneTitle is "Cloning api into /w/api".
func CloneTitle(c CloneState) string {
	if c.Destination != "" {
		return "Cloning " + c.Repo + " into " + c.Destination
	}
	return "Cloning " + c.Repo + "…"
}

// ClonedText is the toast after a clone.
func ClonedText(repo string, r fp.RepositoryView) string {
	if r.Trusted {
		return "Cloned " + repo + " into " + r.Folder + ": it is trusted, because it is inside a trusted folder"
	}
	return "Cloned " + repo + " into " + r.Folder + ": it is in Restricted Mode until you trust it"
}

var cancelledClone = regexp.MustCompile(`(?i)clone was cancelled`)

// CloneFailure is a rejected Clone call: cancelling is not an error.
func CloneFailure(repo, msg string) (string, bool) {
	if cancelledClone.MatchString(msg) {
		return "The clone of " + repo + " was cancelled", false
	}
	return msg, true
}

// MaxGoal is Go's MaxGoal (Plan with Agent).
const MaxGoal = 2000

// GoalProblem is why a goal can't be sent ("" when it can; goalProblem).
func GoalProblem(goal string) string {
	switch {
	case strings.TrimSpace(goal) == "":
		return "Say what the goal is."
	case utf8.RuneCountInString(goal) > MaxGoal:
		return fmt.Sprintf("At most %d characters.", MaxGoal)
	}
	return ""
}

// IsRestrictedError: Go refuses the plan of a project whose folder is in
// Restricted Mode; the dialog then offers Trust Folder… (isRestrictedError).
func IsRestrictedError(msg string) bool { return strings.Contains(msg, "Restricted Mode") }

// PlanToolOff is what to tell the user when the planning tool is off
// (PlanPrompt.ToolOn false; PLAN_TOOL_OFF).
const PlanToolOff = "The prompt is in the chat draft. The agent can only add items after you switch on Add project items in Settings ▸ Agent Context ▸ Actions (and Share Flint's context with agents)."

// NewItem's Workflow select.
const WorkflowHelp = "The item runs this workflow when you delegate it."

// TitleProblem is why a New Item title can't be used ("" when it can).
func TitleProblem(title string) string {
	if utf8.RuneCountInString(title) > 120 {
		return "At most 120 characters."
	}
	return ""
}

// ---- issues (issues.ts)

// IssueStates are the State select's options.
var IssueStates = [][2]string{{"open", "Open"}, {"closed", "Closed"}, {"all", "All"}}

// MaxLabels and the other bounds of the import filter.
const (
	MaxLabels = 10
	maxValue  = 100
	maxSearch = 256
)

// IssueFields are the dialog's filter as typed.
type IssueFields struct {
	Repo, State, Labels, Milestone, Assignee, Search string
}

var assigneeRe = regexp.MustCompile(`(?i)^(none|[A-Za-z0-9][A-Za-z0-9-]{0,38})$`)

// IssueQueryOf is the fields as Go's query, or why they can't be.
func IssueQueryOf(f IssueFields) (fp.IssueQuery, string) {
	labels := []string{}
	for _, l := range strings.Split(f.Labels, ",") {
		if l = strings.TrimSpace(l); l != "" {
			labels = append(labels, l)
		}
	}
	q := fp.IssueQuery{Repo: f.Repo, State: f.State, Labels: labels, Milestone: strings.TrimSpace(f.Milestone),
		Assignee: strings.TrimSpace(f.Assignee), Search: strings.TrimSpace(f.Search)}
	vals := append(slices.Clone(labels), q.Milestone)
	switch {
	case f.Repo == "":
		return q, "Choose a repository."
	case len(labels) > MaxLabels:
		return q, fmt.Sprintf("At most %d labels.", MaxLabels)
	case slices.ContainsFunc(vals, func(v string) bool { return len(v) > maxValue }):
		return q, fmt.Sprintf("A label or milestone has at most %d characters.", maxValue)
	case slices.ContainsFunc(vals, func(v string) bool { return strings.Contains(v, `"`) }):
		return q, "Labels and the milestone cannot contain a quote."
	case q.Assignee != "" && !assigneeRe.MatchString(q.Assignee):
		return q, "The assignee is a GitHub login, or none."
	case len(q.Search) > maxSearch:
		return q, fmt.Sprintf("The search has at most %d characters.", maxSearch)
	}
	return q, ""
}

// FirstSource is the first repository whose issues can be imported.
func FirstSource(sources []fp.Source) string {
	for _, s := range sources {
		if s.Problem == "" {
			return s.Repo
		}
	}
	return ""
}

// Selectable: an issue already in the project can't be ticked.
func Selectable(r fp.IssueRow) bool { return r.ImportedAs == "" }

// ToggleIssue ticks or unticks an issue; never an imported one, never more
// than max.
func ToggleIssue(selected []int, r fp.IssueRow, max int) []int {
	if i := slices.Index(selected, r.Number); i >= 0 {
		return slices.Delete(slices.Clone(selected), i, i+1)
	}
	if !Selectable(r) || len(selected) >= max {
		return slices.Clone(selected)
	}
	return append(slices.Clone(selected), r.Number)
}

// ToggleAll ticks every issue that can be (up to max), or none when they
// all are.
func ToggleAll(selected []int, rows []fp.IssueRow, max int) []int {
	var open []int
	for _, r := range rows {
		if Selectable(r) {
			open = append(open, r.Number)
		}
	}
	all := len(open) > 0
	for _, n := range open {
		if !slices.Contains(selected, n) {
			all = false
		}
	}
	if all {
		return []int{}
	}
	if len(open) > max {
		open = open[:max]
	}
	return open
}

// RowHint is an issue row's tooltip (plain text).
func RowHint(r fp.IssueRow) string {
	by := r.Author
	if by == "" {
		by = "unknown"
	}
	ls := []string{r.Ref + " by " + by}
	if len(r.Labels) > 0 {
		ls = append(ls, "labels: "+strings.Join(r.Labels, ", "))
	}
	if r.Excerpt != "" {
		ls = append(ls, "", r.Excerpt)
	}
	return lines(ls...)
}

// ImportSummary is the toast after an import; err for the error tone.
func ImportSummary(r fp.ImportResult) (string, bool) {
	n := len(r.Created)
	parts := []string{"No items created"}
	if n > 0 {
		parts[0] = fmt.Sprintf("Created %d item%s", n, plural(n, "", "s"))
	}
	for _, s := range r.Skipped {
		parts = append(parts, s.Ref+": "+s.Reason)
	}
	parts = append(parts, r.Notes...)
	return lines(parts...), n == 0 && len(r.Skipped) > 0
}

// RefreshSummary is the toast after a refresh and its details.
func RefreshSummary(r fp.RefreshResult) (string, []string) {
	if r.Checked == 0 && len(r.Errors) == 0 {
		return "No items are linked to issues.", nil
	}
	bits := []string{fmt.Sprintf("%d updated", len(r.Updated))}
	if n := len(r.Conflicts); n > 0 {
		bits = append(bits, fmt.Sprintf("%d conflict%s", n, plural(n, "", "s")))
	}
	if n := len(r.Notes); n > 0 {
		bits = append(bits, fmt.Sprintf("%d note%s", n, plural(n, "", "s")))
	}
	if n := len(r.Errors); n > 0 {
		bits = append(bits, fmt.Sprintf("%d skipped", n))
	}
	var d []string
	for _, u := range r.Updated {
		d = append(d, fmt.Sprintf("%s (%s): %s from the issue", u.ID, u.Ref, strings.Join(u.Changes, ", ")))
	}
	for _, c := range r.Conflicts {
		d = append(d, fmt.Sprintf("%s (%s): the issue's title is now %q; the item keeps its own", c.ID, c.Ref, c.IssueTitle))
	}
	d = append(d, r.Notes...)
	for _, e := range r.Errors {
		d = append(d, e.ID+": "+e.Reason)
	}
	return fmt.Sprintf("Checked %d linked item%s: %s.", r.Checked, plural(r.Checked, "", "s"), strings.Join(bits, ", ")), d
}

// IssueHint is the tooltip of an item's issue link.
func IssueHint(i fp.IssueView) string {
	if i.Problem != "" {
		return i.Ref + ": " + i.Problem
	}
	state := ""
	if i.State != "" {
		state = " (" + i.State + " at the last refresh)"
	}
	ls := []string{"Open " + i.Ref + " on " + i.Tracker + state + ". Its title and text came from the tracker."}
	if i.Conflict != "" {
		ls = append(ls, fmt.Sprintf("The issue's title is now %q: Use Issue Title takes it.", i.Conflict))
	}
	return lines(ls...)
}
