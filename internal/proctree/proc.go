package proctree

// Proc is what Parent tells about a process.
type Proc struct {
	PID, PPID int
	// UID is the process's real user id.
	UID uint32
	// SID is its session's id (the pid of the session's leader, a
	// terminal's shell for a command typed there); 0 when unknown.
	SID int
	// TTY: the process has a controlling terminal.
	TTY bool
}

// UIDs on Windows, which has no numeric user ids: SameUser is a process whose
// token user is ours, OtherUser every other one (and one that cannot be
// opened).
const (
	SameUser  uint32 = 0
	OtherUser uint32 = ^uint32(0)
)

// parentOf is the parent pid to report for a process that started at
// childStart (100 ns ticks since 1601; 0 when unknown) whose recorded parent
// started at parentStart. Windows does not re-parent orphans, so a parent pid
// may name a process that was created later with a recycled number: a parent
// younger than its child is no parent, and the child is reported at the top
// of the tree (0).
func parentOf(childStart, parentStart uint64, ppid int) int {
	if childStart != 0 && parentStart != 0 && parentStart > childStart {
		return 0
	}
	return ppid
}
