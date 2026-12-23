package agenttask

// The states of a CI repair loop (CIRepair.State).
const (
	RepairWatching = "watching" // reads the pull request's checks
	RepairWorking  = "working"  // the agent is on a turn Flint started for a failure
	RepairPush     = "push"     // a checked commit waits for the user's yes to push it
	RepairStopped  = "stopped"  // ended; Reason says why
)

// CIRepair is the loop that repairs CI of a task's pull request while the
// user has it switched on (docs/design/ci-repair.md). It is all of the
// loop's state, kept in state.json, and comparable: a change is made only to
// the value it was decided on. Set only by the user's yes and by Go.
type CIRepair struct {
	State string `json:"state"`
	// Reason says why it stopped, or in RepairPush what the user should know
	// before the push ("" for nothing special). Green: it stopped because
	// every check passed.
	Reason string `json:"reason,omitempty"`
	Green  bool   `json:"green,omitempty"`
	// Limit is how often the agent may try, Tries how often it did.
	Limit int `json:"limit"`
	Tries int `json:"tries"`
	// AutoPush: the user allowed Flint to push the agent's commits to this
	// pull request without asking each time.
	AutoPush bool `json:"autoPush,omitempty"`
	// Head is the pull request's head commit as Flint left it, and Previous
	// the one before Flint's last push (GitHub may still answer with it for
	// a moment). Any other head is someone else's push.
	Head     string `json:"head"`
	Previous string `json:"previous,omitempty"`
	// Since is when Head became the head (unix seconds).
	Since int64 `json:"since"`
	// Failure identifies the failure the agent was last given.
	Failure string `json:"failure,omitempty"`
	// Commit is the checked commit that waits for its push (RepairPush).
	Commit string `json:"commit,omitempty"`
	// Chat is the chat of the running try (RepairWorking).
	Chat string `json:"chat,omitempty"`
}

// On reports a loop that has not stopped; false for nil.
func (r *CIRepair) On() bool { return r != nil && r.State != RepairStopped }

// Stopped is the loop ended for reason.
func (r CIRepair) Stopped(reason string) CIRepair {
	r.State, r.Reason, r.Commit, r.Chat = RepairStopped, reason, "", ""
	return r
}
