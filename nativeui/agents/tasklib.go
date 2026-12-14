package agents

import (
	"fmt"
	"slices"
	"strings"
)

// Agent tasks (TaskAPI): an agent on its own branch in its own git worktree.
// The types mirror main's (api_tasks.go); the helpers are a port of
// lib/agentTasks.ts.

// TaskView mirrors main's TaskView.
type TaskView struct {
	ID, Title, Prompt, Agent string
	Branch, Base             string
	Worktree, Checkout       string
	CreatedAt                int64
	PullRequest              string
	State, Error             string
	Stale                    bool
	Ahead                    int
	Merged                   bool
	Group, Joint             string
	Lead, FlintStarts        bool
	Session, Engine          string
	Blocked                  string
	Tokens                   int64
	CostUSD                  float64
}

// NewTaskGroup mirrors main's NewTaskGroup (TaskAPI.CreateGroup).
type NewTaskGroup struct {
	Dir, Description, Base string
	Agents                 []string
}

// MergeResult mirrors main's MergeResult.
type MergeResult struct {
	Merged    bool
	Conflicts []string
	Into      string
}

// RemoveInfo mirrors main's RemoveInfo.
type RemoveInfo struct {
	Stale                bool
	Changes, Ignored     int
	Unmerged, JointTasks int
	StopsJointChat       bool
}

// RemoveOptions mirrors main's RemoveOptions.
type RemoveOptions struct{ DiscardChanges, DeleteBranch bool }

// RemoveResult mirrors main's RemoveResult.
type RemoveResult struct{ BranchKept bool }

var taskStates = map[string][2]string{
	"queued":   {"queued", "Waits for a working task to settle: its chat has not started and nothing was sent"},
	"idle":     {"idle", "No turn is running"},
	"working":  {"working", "The agent is working"},
	"waiting":  {"waiting for you", "The agent asks for your approval in its chat"},
	"finished": {"finished", "The agent finished its turn: review the changes"},
	"failed":   {"failed", "The agent stopped with an error"},
	"interrupted": {"interrupted",
		"The agent's turn was cut off before it ended (Flint quit or the chat closed): Open resumes the conversation"},
}

// TaskStateInfo is a task state's name, label and hint (stateInfo).
func TaskStateInfo(state string) (s, label, hint string) {
	if _, ok := taskStates[state]; !ok {
		state = "idle"
	}
	return state, taskStates[state][0], taskStates[state][1]
}

// FormatChanges: "3 files +12 −4"; "" while unknown (formatChanges).
func FormatChanges(count, added, deleted int, known bool) string {
	if !known {
		return ""
	}
	if count == 0 {
		return "no changes"
	}
	return fmt.Sprintf("%d %s +%d −%d", count, plural(count, "file", "files"), added, deleted)
}

// TaskActions are the row actions that make sense now (taskActions).
type TaskActions struct{ Open, Diff, Merge, PR, Remove, AskAgent, StartNow bool }

// ActionsOf a task.
func ActionsOf(t TaskView) TaskActions {
	live := !t.Stale
	busy := t.State == "working" || t.State == "waiting"
	queued := t.State == "queued"
	work := live && t.Ahead > 0 && !busy
	return TaskActions{
		Open: live && !queued, Diff: live && !queued, Merge: work, PR: work && t.PullRequest == "", Remove: true,
		AskAgent: live && (t.State == "failed" || t.State == "interrupted"), StartNow: live && queued,
	}
}

// FormatTaskUsage: "12k tokens · $0.42"; "" when nothing was used.
func FormatTaskUsage(t TaskView) string {
	if t.Tokens <= 0 && t.CostUSD <= 0 {
		return ""
	}
	s := FormatTokens(float64(t.Tokens)) + " tokens"
	if t.CostUSD > 0 {
		s += " · " + FormatCost(t.CostUSD)
	}
	return s
}

// MaxGroup is the most tasks one description starts (agenttask.MaxGroup).
const MaxGroup = 6

// PlanAgents: every chosen agent, attempts times each (planAgents).
func PlanAgents(chosen []string, attempts int) []string {
	var agents []string
	for _, a := range chosen {
		if a != "" && !slices.Contains(agents, a) {
			agents = append(agents, a)
		}
	}
	n := max(1, attempts)
	var out []string
	for range n {
		out = append(out, agents...)
	}
	return out
}

// PlanProblem is why a plan cannot start, "" when it can (planProblem).
func PlanProblem(plan []string) string {
	switch {
	case len(plan) == 0:
		return "Choose an agent."
	case len(plan) > MaxGroup:
		return fmt.Sprintf("One task starts at most %d agents: choose fewer agents or attempts.", MaxGroup)
	}
	return ""
}

// PlanNote says what Start will do (planNote).
func PlanNote(plan []string, maxParallel int) string {
	if len(plan) <= 1 {
		return ""
	}
	queued := ""
	if maxParallel > 0 && len(plan) > maxParallel {
		queued = fmt.Sprintf(" At most %d work at the same time; the rest wait in the queue.", maxParallel)
	}
	return fmt.Sprintf("Starts %d tasks from the same commit, each on its own branch and worktree, to compare.%s", len(plan), queued)
}

// TaskGroupRow is a row of the Tasks panel: a task on its own, a group's
// tasks, or a joint group's (one agent across repositories).
type TaskGroupRow struct {
	Group, Joint string
	Tasks        []TaskView
}

// GroupRows puts the tasks of a group together where the first of them
// stands (groupRows).
func GroupRows(tasks []TaskView) []TaskGroupRow {
	members, joints := map[string][]TaskView{}, map[string][]TaskView{}
	for _, t := range tasks {
		switch {
		case t.Joint != "":
			joints[t.Joint] = append(joints[t.Joint], t)
		case t.Group != "":
			members[t.Group] = append(members[t.Group], t)
		}
	}
	var rows []TaskGroupRow
	done := map[string]bool{}
	for _, t := range tasks {
		if t.Joint != "" && len(joints[t.Joint]) > 1 {
			if done["j:"+t.Joint] {
				continue
			}
			done["j:"+t.Joint] = true
			var lead, rest []TaskView
			for _, m := range joints[t.Joint] {
				if m.Lead {
					lead = append(lead, m)
				} else {
					rest = append(rest, m)
				}
			}
			rows = append(rows, TaskGroupRow{Joint: t.Joint, Tasks: append(lead, rest...)})
			continue
		}
		if t.Joint != "" || t.Group == "" || len(members[t.Group]) <= 1 {
			rows = append(rows, TaskGroupRow{Tasks: []TaskView{t}})
			continue
		}
		if done[t.Group] {
			continue
		}
		done[t.Group] = true
		g := slices.Clone(members[t.Group])
		slices.SortStableFunc(g, func(a, b TaskView) int { return int(a.CreatedAt - b.CreatedAt) })
		rows = append(rows, TaskGroupRow{Group: t.Group, Tasks: g})
	}
	return rows
}

// JointLead is the task whose worktree holds t's chat (jointLead).
func JointLead(t TaskView, all []TaskView) TaskView {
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

// AttemptLabels name a group's tasks by agent, numbered with several
// attempts (attemptLabels).
func AttemptLabels(tasks []TaskView) map[string]string {
	total, seen, out := map[string]int{}, map[string]int{}, map[string]string{}
	for _, t := range tasks {
		total[t.Agent]++
	}
	for _, t := range tasks {
		seen[t.Agent]++
		out[t.ID] = t.Agent
		if total[t.Agent] > 1 {
			out[t.ID] = fmt.Sprintf("%s #%d", t.Agent, seen[t.Agent])
		}
	}
	return out
}

// GroupSummary: "2 working · 1 queued · 1 finished" (groupSummary).
func GroupSummary(tasks []TaskView) string {
	order := []string{"working", "waiting", "queued", "finished", "failed", "interrupted", "idle", "stale"}
	counts := map[string]int{}
	for _, t := range tasks {
		k := "stale"
		if !t.Stale {
			k, _, _ = TaskStateInfo(t.State)
		}
		counts[k]++
	}
	var parts []string
	for _, k := range order {
		if n := counts[k]; n > 0 {
			name := k
			if k == "waiting" {
				name = "waiting for you"
			}
			parts = append(parts, fmt.Sprintf("%d %s", n, name))
		}
	}
	return strings.Join(parts, " · ")
}

// FailurePrompt is the message a failed task's chat gets in its draft
// (failurePrompt).
func FailurePrompt(t TaskView) string {
	if t.State == "interrupted" {
		return `You were working on this task: "` + t.Title + `". Your last turn was cut off before it ended (Flint quit or the chat closed). Check what is already done in the worktree, then continue the task.`
	}
	why := "It stopped with an error. "
	if t.Error != "" {
		why = "It stopped with this error:\n\n" + t.Error + "\n\n"
	}
	return `You were working on this task: "` + t.Title + `". ` + why + "Find out what went wrong, fix it if you can, and continue the task."
}

// RemoveJointNote is the remove confirmation's sentence about a joint group
// (removeJointNote).
func RemoveJointNote(info RemoveInfo) string {
	n := info.JointTasks
	if n <= 0 {
		return ""
	}
	others := fmt.Sprintf("%d other tasks", n)
	if n == 1 {
		others = "1 other task"
	}
	if info.StopsJointChat {
		return "It shares one agent chat with " + others + ": removing it stops that chat for all of them. The other tasks and their worktrees stay."
	}
	stay := fmt.Sprintf("other %d tasks stay", n)
	if n == 1 {
		stay = "other task stays"
	}
	return "It is one of a group of tasks that one agent works on together: the " + stay + "."
}

// RemoveQuestions are the extra questions removing a task needs; "" for none
// (removeQuestions).
func RemoveQuestions(info RemoveInfo) (discard, branch string) {
	var lost []string
	if info.Changes > 0 {
		lost = append(lost, fmt.Sprintf("%d uncommitted change(s) or new file(s)", info.Changes))
	}
	if info.Ignored > 0 {
		lost = append(lost, fmt.Sprintf("%d ignored file(s) or folder(s), such as .env or build output", info.Ignored))
	}
	if len(lost) > 0 {
		discard = "Its worktree has " + strings.Join(lost, " and ") + ". Delete them with it?"
	}
	switch {
	case info.Unmerged > 0:
		branch = fmt.Sprintf("The branch has %d commit(s) that are not in its base. Delete the branch too?", info.Unmerged)
	case info.Unmerged < 0:
		branch = "Flint could not tell whether the branch was merged (its base is gone). Delete the branch too?"
	}
	return discard, branch
}

// isWithin: path is root or inside it.
func isWithin(root, path string) bool {
	root = trimSlash(root)
	return path == root || strings.HasPrefix(path, root+"/")
}

// TasksTouchedBy are the ids of the tasks whose worktree holds one of paths.
func TasksTouchedBy(paths []string, tasks []TaskView) []string {
	var out []string
	for _, t := range tasks {
		if slices.ContainsFunc(paths, func(p string) bool { return isWithin(t.Worktree, p) }) {
			out = append(out, t.ID)
		}
	}
	return out
}
