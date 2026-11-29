package remoteproto

import (
	"errors"
	"slices"
	"strings"
)

// Commands are the command paths the daemon serves to a remote session: what
// stage (a) needs and nothing else. `help`, `project …`, `run continue`
// (continuing past a failure is a human decision that deserves its own
// review) and every other command are refused before parsing. A later stage
// adds methods of its own beside this list.
var Commands = []string{
	"workflow list", "workflow show", "workflow run",
	"run list", "run show", "run log", "run retry", "run send-back", "run approve", "run stop",
	"task list", "task show", "task new", "task stop",
	"chat list", "chat show", "chat send", "chat stop", "chat questions", "chat allow", "chat deny",
}

// ErrNotAvailable is the refusal of a command that is not on the list.
var ErrNotAvailable = errors.New("not available to a remote workspace")

// Allowed checks the command words of args: the first two must be a path of
// Commands. Options and values after them are the command's own to parse.
func Allowed(args []string) error {
	if len(args) < 2 || !slices.Contains(Commands, args[0]+" "+args[1]) {
		return ErrNotAvailable
	}
	return nil
}

// Interactive reports whether the command can wait on a human decision in the
// desktop's native dialog (a ui.confirm), possibly for minutes.
func Interactive(args []string) bool {
	switch Path(args) {
	case "run approve", "chat allow":
		return true
	}
	return false
}

// Path is the command path of args ("run list"), "" when it has none.
func Path(args []string) string {
	if len(args) < 2 {
		return ""
	}
	return strings.Join(args[:2], " ")
}
