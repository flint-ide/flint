package cards

// What the Projects and Workflows areas share about a workflow run
// (lib/workflowRuns.ts): the words and colours of its state, the run tab's
// kind and the request that opens it.

// RunView is the run tab's kind (RUN_VIEW).
const RunView = "workflow-run"

// OpenRunRequest opens the tab of a workflow run; the workflows area serves
// it (nobody does while the Workflows feature is off: Publish is false).
type OpenRunRequest struct{ ID string }

// RunStateText is a run state in the user's words; queued is a running run
// that waits for a free slot.
func RunStateText(state string, queued bool) string {
	if queued && state == "running" {
		return "Queued"
	}
	switch state {
	case "running":
		return "Running"
	case "waiting":
		return "Waiting for you"
	case "failed":
		return "Failed"
	case "paused":
		return "Paused"
	case "done":
		return "Done"
	case "stopped":
		return "Stopped"
	case "":
		return "Unknown"
	}
	return state
}

// RunStateTone is the badge colour of a run state.
func RunStateTone(state string, queued bool) Tone {
	if queued && state == "running" {
		return "yellow"
	}
	switch state {
	case "running":
		return "blue"
	case "waiting":
		return "indigo"
	case "failed":
		return "red"
	case "paused":
		return "yellow"
	case "done":
		return "green"
	}
	return "grey"
}

// TaskState is an agent task's state in words (lib/agentTasks.ts stateInfo).
func TaskState(state string) (key, label, hint string) {
	switch state {
	case "queued":
		return state, "queued", "Waits for a working task to settle: its chat has not started and nothing was sent"
	case "working":
		return state, "working", "The agent is working"
	case "waiting":
		return state, "waiting for you", "The agent asks for your approval in its chat"
	case "finished":
		return state, "finished", "The agent finished its turn: review the changes"
	case "failed":
		return state, "failed", "The agent stopped with an error"
	case "interrupted":
		return state, "interrupted", "The agent's turn was cut off before it ended (Flint quit or the chat closed): Open resumes the conversation"
	}
	return "idle", "idle", "No turn is running"
}

// TaskTone is the badge colour of a task state (TaskStateBadge).
func TaskTone(state string) Tone {
	switch state {
	case "queued", "interrupted":
		return "yellow"
	case "working":
		return "blue"
	case "waiting":
		return "indigo"
	case "finished":
		return "green"
	case "failed", "stale":
		return "red"
	}
	return "grey"
}
