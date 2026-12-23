package rewind

import (
	"strings"
	"testing"

	"flint/internal/cli"
)

func (f *fixture) lookUp(path string, args []string, flags map[string]string) (cli.Command, *cli.Call) {
	f.t.Helper()
	for _, c := range f.api.commands() {
		if c.Path == path {
			if c.Kind != cli.Acts || c.Agents != cli.AgentRefused {
				f.t.Errorf("%s: an agent may run it", path)
			}
			return c, cli.NewCall(f.root, args, flags)
		}
	}
	f.t.Fatalf("no command %s", path)
	return cli.Command{}, nil
}

// run runs a command as a person would, after a yes to its question.
func (f *fixture) run(path string, args []string, flags map[string]string) (cli.Result, cli.Question, error) {
	f.t.Helper()
	c, call := f.lookUp(path, args, flags)
	var q cli.Question
	if c.Human {
		var err error
		if q, err = c.Ask(f.t.Context(), call); err != nil {
			return cli.Result{}, q, err
		}
	}
	res, err := c.Run(f.t.Context(), call)
	return res, q, err
}

func TestCommands(t *testing.T) {
	f := newFixture(t, true)
	f.old("a.txt", "0\n")
	f.old("b.txt", "0\n")
	f.commit()
	id := f.turn(func() {
		f.edit("a.txt", "1\n")
		f.write("b.txt", "editor\n")
	})
	chat, point := []string{chatID[:8]}, []string{chatID[:8], id}

	res, _, err := f.run("chat points", chat, nil)
	if err != nil || !strings.Contains(res.Text, id) || !strings.Contains(res.Text, "message 1") {
		t.Errorf("points = %q, %v", res.Text, err)
	}
	res, _, err = f.run("chat changes", point, nil)
	if err != nil || !strings.Contains(res.Text, f.path("a.txt")) || !strings.Contains(res.Text, "no call of the agent") || !strings.Contains(res.Note, "databases") {
		t.Errorf("changes = %+v, %v", res, err)
	}
	res, q, err := f.run("chat back", point, nil)
	if err != nil || !strings.Contains(q.Message, f.path("a.txt")) || !strings.Contains(q.Message, "Left alone") || !strings.Contains(q.Message, "databases") {
		t.Errorf("back asks %+v, %v", q, err)
	}
	if !strings.Contains(res.Text, "Brought back 1 file") {
		t.Errorf("back = %q", res.Text)
	}
	f.texts(map[string]string{"a.txt": "0\n", "b.txt": "editor\n"})
	if _, _, err = f.run("chat undo", chat, nil); err != nil {
		t.Error(err)
	}
	f.texts(map[string]string{"a.txt": "1\n"})
	if _, _, err = f.run("chat undo", chat, nil); err == nil {
		t.Error("undone twice")
	}
	if _, _, err = f.run("chat back", point, map[string]string{"all": ""}); err != nil {
		t.Error(err)
	}
	f.texts(map[string]string{"a.txt": "0\n", "b.txt": "0\n"})
	if _, _, err = f.run("chat back", point, nil); err == nil {
		t.Error("asked about nothing")
	}
	for _, args := range [][]string{{"chat-9999", id}, {"chat", id}, {chatID, "nothing!"}, {chatID, ""}} {
		if _, _, err := f.run("chat changes", args, nil); err == nil {
			t.Errorf("took %q", args)
		}
	}
}
