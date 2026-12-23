package rewind

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"flint/internal/cli"
	"flint/internal/filehistory"
)

const (
	// minPrefix is how much of a chat's or a point's id names it.
	minPrefix = 8
	// maxAsked bounds the files a question names.
	maxAsked = 12
)

// limitsText is what going back never does, in every place that offers it.
const limitsText = "What commands did in databases, on the network or outside the chat's folder is not undone."

// commands are the file half of Go Back to Here… as `flint chat …`, through
// the functions of the bound API. A chat's messages are not an agent's to
// read, so all of them act (cli_chat_view.go).
func (a *API) commands() []cli.Command {
	chat := cli.Arg{Name: "chat", Max: 128}
	point := cli.Arg{Name: "point", Max: 64}
	all := cli.Flag{Name: "all", Usage: "also the files that someone else may have changed"}
	return []cli.Command{
		{
			Path: "chat points", Summary: "List the messages of a chat you can go back to", Kind: cli.Acts, Args: []cli.Arg{chat},
			Help: "The newest is last. POINT is what chat changes and chat back take.",
			Run:  a.cliPoints,
		},
		{
			Path: "chat changes", Summary: "Show what going back to a message would change in the files", Kind: cli.Acts, Args: []cli.Arg{chat, point},
			Run: a.cliChanges,
		},
		{
			Path: "chat back", Summary: "Bring the files back to what they were before a message", Kind: cli.Acts, Human: true, Args: []cli.Arg{chat, point},
			Flags: []cli.Flag{all},
			Help: "Flint asks you first in its own dialog. Files that someone else may have changed too stay as they are without --all.\n" +
				"Commits and branches stay. " + limitsText + "\n" +
				"The conversation stays as it is: going back in it is done in Flint's window. flint chat undo takes it back.",
			Ask: a.askBack, Run: a.cliBack,
		},
		{
			Path: "chat undo", Summary: "Undo the last chat back", Kind: cli.Acts, Human: true, Args: []cli.Arg{chat},
			Help: "Flint asks you first in its own dialog. Files that changed since stay as they are.",
			Ask:  a.askUndo, Run: a.cliUndo,
		},
	}
}

// find reads the record of the chat a full id or its beginning names.
func (a *API) find(arg string) (*Record, error) {
	paths, err := a.t.store.records()
	if err != nil {
		return nil, err
	}
	var found *Record
	for _, p := range paths {
		r, err := readRecord(p)
		if err != nil || r.Chat != arg && (len(arg) < minPrefix || !strings.HasPrefix(r.Chat, arg)) {
			continue
		}
		if r.Chat == arg {
			return r, nil
		}
		if found != nil {
			return nil, fmt.Errorf("%s names several chats: %s, %s", arg, found.Chat, r.Chat)
		}
		found = r
	}
	if found == nil {
		return nil, fmt.Errorf("Flint has kept no files of a chat %s (flint chat list)", arg)
	}
	return found, nil
}

// turn is the turn the beginning of its id names.
func (r *Record) turn(arg string) (Step, error) {
	i := slices.IndexFunc(r.Steps, func(s Step) bool {
		return s.Kind == stepTurn && (s.ID == arg || len(arg) >= minPrefix && strings.HasPrefix(s.ID, arg))
	})
	if i < 0 {
		return Step{}, fmt.Errorf("the chat has no point %s (flint chat points)", arg)
	}
	return r.Steps[i], nil
}

// pointLine is a message as chat points --json shows it.
type pointLine struct {
	Point string `json:"point"`
	Time  int64  `json:"time"`
	Files int    `json:"files"`
	Text  string `json:"text"`
	Note  string `json:"note,omitempty"`
}

func (a *API) cliPoints(_ context.Context, c *cli.Call) (cli.Result, error) {
	r, err := a.find(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	lines, rows := []pointLine{}, [][]string{}
	for _, s := range r.Steps {
		if s.Kind != stepTurn {
			continue
		}
		files := fmt.Sprint(len(s.Changes))
		if s.Note != "" || s.Open {
			files = "?"
		}
		lines = append(lines, pointLine{Point: s.ID, Time: s.Time, Files: len(s.Changes), Text: s.Text, Note: s.Note})
		rows = append(rows, []string{s.ID, time.UnixMilli(s.Time).Format("2006-01-02 15:04"), files, cli.Cut(s.Text, 60)})
	}
	return cli.Result{Text: cli.Table([]string{"POINT", "SENT", "FILES", "MESSAGE"}, rows), JSON: lines}, nil
}

// preview is the preview of the call's chat and point.
func (a *API) preview(ctx context.Context, c *cli.Call) (string, Preview, error) {
	r, err := a.find(c.Arg(0))
	if err != nil {
		return "", Preview{}, err
	}
	s, err := r.turn(c.Arg(1))
	if err != nil {
		return "", Preview{}, err
	}
	p, err := a.Preview(ctx, r.Chat, s.ID)
	if err == nil && p.Note != "" {
		err = errors.New("nothing can be brought back: " + p.Note)
	}
	return r.Chat, p, err
}

func (a *API) cliChanges(ctx context.Context, c *cli.Call) (cli.Result, error) {
	_, p, err := a.preview(ctx, c)
	if err != nil {
		return cli.Result{}, err
	}
	if len(p.Files)+len(p.Kept) == 0 {
		return cli.Result{Text: "No file would change.", JSON: p}, nil
	}
	var rows [][]string
	for _, f := range p.Files {
		rows = append(rows, []string{changeWords[f.Change], f.Path, whyWords[f.Why]})
	}
	for _, f := range p.Kept {
		rows = append(rows, []string{"no copy", f.Path, keptWords[f.Reason]})
	}
	res := cli.Result{Text: cli.Table([]string{"FILE WOULD", "PATH", "NOTE"}, rows), JSON: p, Note: limitsText}
	if s := sinceText(p); s != "" {
		res.Note = s + "\n" + res.Note
	}
	return res, nil
}

// picked are the files chat back brings back.
func picked(p Preview, all bool) []Pick {
	var out []Pick
	for _, f := range p.Files {
		if f.Why == "" || all {
			out = append(out, Pick{Path: f.Path, Now: f.Now})
		}
	}
	return out
}

func (a *API) askBack(ctx context.Context, c *cli.Call) (cli.Question, error) {
	chat, p, err := a.preview(ctx, c)
	if err != nil {
		return cli.Question{}, err
	}
	picks := picked(p, c.Bool("all"))
	if len(picks) == 0 {
		return cli.Question{}, errors.New("no file would change (flint chat changes shows what is left alone)")
	}
	var b, key strings.Builder
	fmt.Fprintf(&b, "Before: %s\n\n", cli.Cut(p.Text, 80))
	for i, pick := range picks {
		if i < maxAsked {
			fmt.Fprintln(&b, pick.Path)
		}
		fmt.Fprintf(&key, "%s\x00%s\x00", pick.Path, pick.Now)
	}
	if n := len(picks) - maxAsked; n > 0 {
		fmt.Fprintf(&b, "and %d more\n", n)
	}
	if n := len(p.Files) - len(picks); n > 0 {
		fmt.Fprintf(&b, "\nLeft alone, because someone else may have changed them: %d.\n", n)
	}
	if s := sinceText(p); s != "" {
		b.WriteString("\n" + s + "\n")
	}
	b.WriteString("\n" + limitsText)
	return cli.Question{
		Title: "Bring back " + files(len(picks)) + "?", Message: b.String(), OK: "Bring Back",
		Key: chat + " " + p.Turn + " " + filehistory.Hash([]byte(key.String())),
	}, nil
}

func (a *API) cliBack(ctx context.Context, c *cli.Call) (cli.Result, error) {
	chat, p, err := a.preview(ctx, c)
	if err != nil {
		return cli.Result{}, err
	}
	res, err := a.Restore(ctx, chat, p.Turn, picked(p, c.Bool("all")))
	return resultText("Brought back", res), err
}

// lastBack is the newest time the user went back, if nothing undid it.
func (r *Record) lastBack() (Step, error) {
	for _, s := range slices.Backward(r.Steps) {
		switch s.Kind {
		case stepBack:
			return s, nil
		case stepUndo:
			return Step{}, errors.New("the last chat back is undone already")
		}
	}
	return Step{}, errors.New("nobody went back in this chat")
}

func (a *API) askUndo(_ context.Context, c *cli.Call) (cli.Question, error) {
	r, err := a.find(c.Arg(0))
	if err != nil {
		return cli.Question{}, err
	}
	s, err := r.lastBack()
	if err != nil {
		return cli.Question{}, err
	}
	return cli.Question{
		Title:   "Undo going back?",
		Message: files(len(s.Changes)) + " return to what they were before you went back. Those that changed since stay as they are.",
		OK:      "Undo", Key: r.Chat + " " + s.ID,
	}, nil
}

func (a *API) cliUndo(ctx context.Context, c *cli.Call) (cli.Result, error) {
	r, err := a.find(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	s, err := r.lastBack()
	if err != nil {
		return cli.Result{}, err
	}
	res, err := a.Undo(ctx, r.Chat, s.ID)
	return resultText("Undone in", res), err
}

func resultText(did string, res Result) cli.Result {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s.\n", did, files(len(res.Restored)))
	for _, l := range res.Left {
		fmt.Fprintf(&b, "Left alone: %s (%s)\n", l.Path, l.Reason)
	}
	return cli.Result{Text: b.String(), JSON: res}
}

func files(n int) string {
	if n == 1 {
		return "1 file"
	}
	return fmt.Sprintf("%d files", n)
}

// sinceText says what the repository did since, which going back leaves.
func sinceText(p Preview) string {
	switch {
	case p.Moved:
		return "The folder is on another branch now, or its history was rewritten. That stays; files brought back show up as changes."
	case p.Commits == 1:
		return "1 commit was made since. It stays; files brought back show up as changes."
	case p.Commits > 1:
		return fmt.Sprintf("%d commits were made since. They stay; files brought back show up as changes.", p.Commits)
	}
	return ""
}

// The window's words are in frontend/src/features/rewind/rewind.ts.
var changeWords = map[string]string{
	changeText: "go back", changeCreate: "return", changeDelete: "be deleted", changeMode: "change mode",
}

var whyWords = map[string]string{
	whyYou: "you changed it in Flint meanwhile", whyOther: "another chat was at work", whyUnknown: "no call of the agent explains the change",
	whyRestart: "Flint was closed before the turn ended", whyEdited: "changed since the agent's edit",
}

var keptWords = map[string]string{
	skipSecret: "may hold credentials", skipLarge: "too large", skipLimit: "too many changed files", skipLink: "not a plain file",
	skipFilter: "stored by a git filter", skipRead: "could not be read", skipIgnored: "was ignored by git, or older than the message",
}
