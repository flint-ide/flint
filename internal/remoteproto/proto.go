// Package remoteproto is the remote workspaces' protocol between Flint's
// desktop app and a headless daemon on another machine
// (docs/design/remote-workspaces.md): the version, the method names, the
// messages, the limits and the validation that both sides use. It is pure:
// no process, no socket, nothing of package main.
//
// Messages are JSON-RPC 2.0, one per line (internal/jsonrpc). Within a
// protocol version changes are additive only (new methods, new optional
// fields); anything else bumps Protocol.
package remoteproto

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Protocol is the version of this protocol. Both sides compare it in hello.
const Protocol = 1

// Flag is the command line argument that starts the bridge on the remote.
const Flag = "--remote-stdio"

// ExitNoDaemon is the bridge's exit status when no daemon runs.
const ExitNoDaemon = 3

// The methods.
const (
	// MethodOpen is the bridge's one notification: the first line on the
	// daemon's socket, {token}, which makes the connection a remote session.
	MethodOpen = "remote.open"
	// MethodHello is the desktop's first request.
	MethodHello = "remote.hello"
	// MethodCLI runs one command line of the allowlist in a folder.
	MethodCLI = "remote.cli"
	// MethodConfirm is the daemon's question to the desktop's user.
	MethodConfirm = "ui.confirm"
	// NotifyChanged tells the desktop which lists changed.
	NotifyChanged = "remote.changed"
	// NotifyRefused tells the desktop why the session was refused; the
	// daemon closes the connection right after.
	NotifyRefused = "remote.refused"
)

// Limits. They protect each side from the other.
const (
	// MaxMessage is the biggest message either way (cli.MaxMessage).
	MaxMessage = 1 << 20
	// MaxInFlight bounds the desktop's requests in flight in one session.
	MaxInFlight = 4
	// MaxSessions bounds the remote sessions of one daemon.
	MaxSessions = 4
	// HelloWait is how long a session has to send hello.
	HelloWait = 10 * time.Second
	// ConfirmWait is how long a ui.confirm waits; then it is a no.
	ConfirmWait = 5 * time.Minute
	// ChangedEvery is the least time between two remote.changed.
	ChangedEvery = 200 * time.Millisecond
	// MaxChatSeqs bounds chatSeqs of remote.changed; with more, Chats is set.
	MaxChatSeqs = 64
	// MaxTitle, MaxMessageText and MaxOK bound a ui.confirm's texts, in bytes.
	MaxTitle       = 200
	MaxMessageText = 4000
	MaxOK          = 40
	// MaxField bounds every string decoded from a reply, in bytes.
	MaxField = 64 << 10
	// MaxFolders bounds the folders of a hello reply.
	MaxFolders = 16
	// MaxItems bounds the entries of any list decoded from a reply.
	MaxItems = 2000
)

// Open is the parameters of MethodOpen.
type Open struct {
	Token string `json:"token"`
}

// HelloParams is the desktop's hello.
type HelloParams struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
}

// Folder is a folder the daemon serves.
type Folder struct {
	Path    string `json:"path"`
	Trusted bool   `json:"trusted"`
}

// HelloResult is the daemon's answer.
type HelloResult struct {
	Protocol int      `json:"protocol"`
	Version  string   `json:"version"`
	Folders  []Folder `json:"folders"`
	// Console: the daemon has a terminal to ask on.
	Console bool `json:"console"`
	// Commands are the command paths the daemon serves to remote sessions.
	Commands []string `json:"commands"`
	// Methods are the stage (b) methods (Methods) the daemon serves; an
	// older daemon omits it.
	Methods []string `json:"methods,omitempty"`
}

// CLIParams is one command line for a folder.
type CLIParams struct {
	Folder string            `json:"folder"`
	Args   []string          `json:"args"`
	Files  map[string]string `json:"files,omitempty"`
}

// CLIResult is what the command printed (a cli.Response).
type CLIResult struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	Exit   int    `json:"exit"`
}

// ConfirmParams is the daemon's question for a human decision.
type ConfirmParams struct {
	Title   string `json:"title"`
	Message string `json:"message"`
	OK      string `json:"ok"`
}

// ConfirmResult is the answer.
type ConfirmResult struct {
	Yes bool `json:"yes"`
}

// Changed says which lists changed.
type Changed struct {
	Runs      bool              `json:"runs,omitempty"`
	Tasks     bool              `json:"tasks,omitempty"`
	Chats     bool              `json:"chats,omitempty"`
	Questions bool              `json:"questions,omitempty"`
	ChatSeqs  map[string]uint64 `json:"chatSeqs,omitempty"`
}

// Empty reports that nothing changed.
func (c Changed) Empty() bool {
	return !c.Runs && !c.Tasks && !c.Chats && !c.Questions && len(c.ChatSeqs) == 0
}

// Merge combines two Changed: the topics are or-ed, a chat's number is the
// newest, and with more than MaxChatSeqs chats the numbers are dropped and
// Chats set, so the desktop reads the list.
func Merge(a, b Changed) Changed {
	out := Changed{
		Runs: a.Runs || b.Runs, Tasks: a.Tasks || b.Tasks, Chats: a.Chats || b.Chats, Questions: a.Questions || b.Questions,
	}
	if len(a.ChatSeqs)+len(b.ChatSeqs) > 0 {
		out.ChatSeqs = map[string]uint64{}
		for _, m := range []map[string]uint64{a.ChatSeqs, b.ChatSeqs} {
			for id, seq := range m {
				if seq > out.ChatSeqs[id] {
					out.ChatSeqs[id] = seq
				}
			}
		}
		if len(out.ChatSeqs) > MaxChatSeqs {
			out.ChatSeqs, out.Chats = nil, true
		}
	}
	return out
}

// Refused is the parameters of NotifyRefused.
type Refused struct {
	Reason string `json:"reason"`
}

// ClipConfirm bounds a ui.confirm's texts, at valid UTF-8 boundaries.
func ClipConfirm(p ConfirmParams) ConfirmParams {
	return ConfirmParams{Title: Cut(p.Title, MaxTitle), Message: Cut(p.Message, MaxMessageText), OK: Cut(p.OK, MaxOK)}
}

// Cut shortens s to at most n bytes without breaking a character.
func Cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// idPattern is what an id of a run, task, chat or request looks like: the
// ids Flint makes are hex or UUID-like, but agents choose their own request
// ids ("toolu_01…").
var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

// ValidID reports whether id is a possible id of a run, task, chat or
// request.
func ValidID(id string) bool { return idPattern.MatchString(id) }

// namePattern is a workflow's or an agent's name.
var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidName reports whether name can be a workflow's or an agent's name.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// MismatchText is the sentence for a protocol that is not ours, naming both
// versions and the side to update; the install hint goes with it.
func MismatchText(desktop, daemon int) string {
	if daemon < desktop {
		return fmt.Sprintf("this Flint speaks remote protocol %d and Flint on the machine speaks %d: update Flint on the machine", desktop, daemon)
	}
	return fmt.Sprintf("this Flint speaks remote protocol %d and Flint on the machine speaks %d: update this Flint", desktop, daemon)
}

// CheckHello is what both sides check of the other's protocol number.
func CheckHello(desktop, daemon int) error {
	if desktop == daemon {
		return nil
	}
	return fmt.Errorf("%s", MismatchText(desktop, daemon))
}

// Missing lists the commands (paths) of need that the daemon does not serve.
func (h HelloResult) Missing(need ...string) []string {
	var out []string
	for _, n := range need {
		found := false
		for _, c := range h.Commands {
			if c == n {
				found = true
				break
			}
		}
		if !found {
			out = append(out, n)
		}
	}
	return out
}

// CheckResult validates a hello reply: the protocol, the folders.
func (h HelloResult) Check() error {
	if err := CheckHello(Protocol, h.Protocol); err != nil {
		return err
	}
	if len(h.Folders) == 0 || len(h.Folders) > MaxFolders {
		return fmt.Errorf("the daemon offered %d folders", len(h.Folders))
	}
	for _, f := range h.Folders {
		if f.Path == "" || len(f.Path) > 4096 {
			return fmt.Errorf("the daemon offered an invalid folder")
		}
	}
	if len(h.Commands) > 256 {
		return fmt.Errorf("the daemon listed too many commands")
	}
	return checkMethods(h)
}
