package remoteproto

import (
	"errors"
	"fmt"
	"regexp"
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

// ErrNotAvailable is the refusal of a command, an option or a word that is
// not on the list.
var ErrNotAvailable = errors.New("not available to a remote workspace")

// Kinds of a word: what a positional argument or an option's value must be.
type word int

const (
	wordNone   word = iota // an option without a value
	wordID                 // ValidID
	wordName               // ValidName (a workflow, an agent)
	wordStep               // ValidStep
	wordNumber             // decimal digits
)

// shape is what the desktop sends of one command: its positional words, its
// options (with the kind of their values) and the names of its files
// (CLIParams.Files). Owner names what the first positional word is the id of
// ("run", "task", "chat"), which must be one of the folder's.
type shape struct {
	args  []word
	flags map[string]word
	files []string
	owner string
}

var jsonOnly = map[string]word{"json": wordNone}

// shapes are the command lines of Commands as the desktop builds them
// (api_remote_workspace.go), and nothing more: no --folder, --all, --repos,
// --base, --agent of workflow show, and no text as a word. A remote
// session's command is refused when it is not of its command's shape.
var shapes = map[string]shape{
	"workflow list":  {flags: jsonOnly},
	"workflow show":  {args: []word{wordName}, flags: jsonOnly},
	"workflow run":   {args: []word{wordName}, flags: map[string]word{"json": wordNone, "agent": wordName}, files: []string{"task"}},
	"run list":       {flags: jsonOnly},
	"run show":       {args: []word{wordID}, flags: jsonOnly, owner: "run"},
	"run log":        {args: []word{wordID, wordStep}, flags: map[string]word{"json": wordNone, "attempt": wordNumber}, owner: "run"},
	"run retry":      {args: []word{wordID}, flags: jsonOnly, owner: "run"},
	"run send-back":  {args: []word{wordID}, flags: map[string]word{"json": wordNone, "step": wordStep}, files: []string{"note"}, owner: "run"},
	"run approve":    {args: []word{wordID}, flags: jsonOnly, owner: "run"},
	"run stop":       {args: []word{wordID}, flags: jsonOnly, owner: "run"},
	"task list":      {flags: jsonOnly},
	"task show":      {args: []word{wordID}, flags: jsonOnly, owner: "task"},
	"task new":       {flags: map[string]word{"json": wordNone, "agent": wordName}, files: []string{"description"}},
	"task stop":      {args: []word{wordID}, flags: jsonOnly, owner: "task"},
	"chat list":      {flags: jsonOnly},
	"chat show":      {args: []word{wordID}, flags: map[string]word{"json": wordNone, "after": wordNumber}, owner: "chat"},
	"chat send":      {args: []word{wordID}, flags: jsonOnly, files: []string{"text"}, owner: "chat"},
	"chat stop":      {args: []word{wordID}, flags: jsonOnly, owner: "chat"},
	"chat questions": {flags: jsonOnly},
	"chat allow":     {args: []word{wordID, wordID}, flags: jsonOnly, owner: "chat"},
	"chat deny":      {args: []word{wordID, wordID}, flags: jsonOnly, owner: "chat"},
}

var (
	stepPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,255}$`)
	numberPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
)

// ValidStep reports whether s can be a workflow step's id.
func ValidStep(s string) bool { return stepPattern.MatchString(s) }

func (w word) valid(s string) bool {
	switch w {
	case wordID:
		return ValidID(s)
	case wordName:
		return ValidName(s)
	case wordStep:
		return ValidStep(s)
	case wordNumber:
		return numberPattern.MatchString(s)
	}
	return false
}

func refused(what string) error {
	return fmt.Errorf("%w: %s", ErrNotAvailable, Cut(CleanText(what), 60))
}

// positional checks the words after the command path against the shape and
// returns the positional ones.
func (sh shape) positional(rest []string) ([]string, error) {
	var pos []string
	seen := map[string]bool{}
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		kind, ok := sh.flags[name]
		if !strings.HasPrefix(a, "--") || !ok || seen[name] {
			return nil, refused(a)
		}
		seen[name] = true
		switch {
		case kind == wordNone && hasValue:
			return nil, refused(a)
		case kind == wordNone:
		case !hasValue && i+1 >= len(rest):
			return nil, refused(a)
		case !hasValue:
			i++
			value = rest[i]
			fallthrough
		default:
			if !kind.valid(value) {
				return nil, refused("the value of --" + name)
			}
		}
	}
	if len(pos) != len(sh.args) {
		return nil, refused(fmt.Sprintf("%d arguments", len(pos)))
	}
	for i, w := range sh.args {
		if !w.valid(pos[i]) {
			return nil, refused(fmt.Sprintf("argument %d", i+1))
		}
	}
	return pos, nil
}

// Allowed checks a command line of a remote session: its first two words
// must be a path of Commands, and the rest of the shape the desktop sends
// for it: the same positional words, each of its kind, and only the options
// the desktop gives that command.
func Allowed(args []string) error {
	if len(args) < 2 {
		return ErrNotAvailable
	}
	sh, ok := shapes[Path(args)]
	if !ok {
		return ErrNotAvailable
	}
	_, err := sh.positional(args[2:])
	return err
}

// AllowedFiles checks the names of a command's files (CLIParams.Files)
// against the ones the desktop sends for it. args must pass Allowed.
func AllowedFiles(args []string, files map[string]string) error {
	sh := shapes[Path(args)]
	for name := range files {
		if !slices.Contains(sh.files, name) {
			return refused("the file " + name)
		}
	}
	return nil
}

// Owner says what the command's first positional word is the id of ("run",
// "task" or "chat") and returns that id; "" for a command that takes none.
// The daemon checks that the id is one of the session's folder's before it
// runs the command. args must pass Allowed.
func Owner(args []string) (kind, id string) {
	if len(args) < 2 {
		return "", ""
	}
	sh, ok := shapes[Path(args)]
	if !ok || sh.owner == "" {
		return "", ""
	}
	pos, err := sh.positional(args[2:])
	if err != nil || len(pos) == 0 {
		return "", ""
	}
	return sh.owner, pos[0]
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
