package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"flint/internal/cli"
)

// chatRegistry is the chat commands of a, dispatched as the socket would.
func chatRegistry(t *testing.T, a *App) *cli.Registry {
	t.Helper()
	reg, err := cli.NewRegistry((&AgentChatAPI{app: a}).cliCommands())
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func TestCLIChatQuestions(t *testing.T) {
	a, _, chat := askingApp(t)
	reg := chatRegistry(t, a)
	person := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1, Program: "zsh"} }}
	res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "questions"}}, person)
	if res.Exit != 0 || !strings.HasPrefix(res.Stdout, "CHAT") || !strings.Contains(res.Stdout, "7c1e0a92  fake") ||
		!strings.Contains(res.Stdout, "toolu_01") || !strings.Contains(res.Stdout, "Run: npm install left-pad") {
		t.Fatalf("chat questions = %+v", res)
	}
	res = cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "questions", "--json"}}, person)
	var lines []questionLine
	if err := json.Unmarshal([]byte(res.Stdout), &lines); err != nil || len(lines) != 1 {
		t.Fatalf("--json = %v %q", err, res.Stdout)
	}
	l := lines[0]
	if l.Chat != chat || l.Request != "toolu_0123456789abcdef" || l.Kind != "execute" || len(l.Options) != 3 ||
		strings.Contains(l.Input, "ghp_") || !strings.Contains(l.Input, "npm install") {
		t.Errorf("--json line %+v", l)
	}
	if strings.Contains(res.Stdout, "ghp_") {
		t.Error("a token reached the command line")
	}
}

// Every caller but a person is refused the list of questions: an agent
// (Flint's own included, outside Flint too) would read every chat's open
// questions, their folders and inputs.
func TestCLIChatQuestionsAreAPersons(t *testing.T) {
	a, _, _ := askingApp(t)
	reg := chatRegistry(t, a)
	for _, who := range []cli.Caller{
		{Agent: true, What: "claude", InFlint: true},
		{Agent: true, What: "claude"},
		{Detached: true, What: "it has no terminal"},
		{Unknown: true, What: "?"},
	} {
		env := cli.Env{
			Who: func() cli.Caller { return who },
			ConfirmAgent: func(context.Context, cli.AgentRequest) error {
				t.Errorf("asked about an agent %+v", who)
				return nil
			},
		}
		for _, args := range [][]string{{"chat", "questions"}, {"chat", "questions", "--json"}} {
			res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: args}, env)
			if res.Exit != cli.ExitFailed || strings.Contains(res.Stdout, "toolu_01") || strings.Contains(res.Stdout, "npm install") {
				t.Errorf("%v for %+v = %+v", args, who, res)
			}
		}
	}
	// Nobody said who calls: refused too.
	if res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "questions"}}, cli.Env{}); res.Exit != cli.ExitFailed {
		t.Errorf("unclassified caller = %+v", res)
	}
}

// Every caller but a person is refused deny and allow before anything
// happens; allow is asked in Flint and never a dialog for them.
func TestCLIChatAnswersAreAPersons(t *testing.T) {
	a, d, chat := askingApp(t)
	reg := chatRegistry(t, a)
	for _, who := range []cli.Caller{
		{Agent: true, What: "claude", InFlint: true},
		{Agent: true, What: "claude"},
		{Detached: true, What: "it has no terminal"},
		{Unknown: true, What: "?"},
	} {
		for _, verb := range []string{"allow", "deny"} {
			env := cli.Env{
				Who: func() cli.Caller { return who },
				Confirm: func(context.Context, cli.Question) bool {
					t.Errorf("%s asked for %+v", verb, who)
					return true
				},
				ConfirmAgent: func(context.Context, cli.AgentRequest) error {
					t.Errorf("%s asked about an agent %+v", verb, who)
					return nil
				},
			}
			res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", verb, chat[:8], "toolu_01"}}, env)
			if res.Exit != cli.ExitFailed {
				t.Errorf("chat %s for %+v = %+v", verb, who, res)
			}
		}
	}
	select {
	case got := <-d.answered:
		t.Fatalf("answered %s for a caller that is not a person", got)
	default:
	}
	if len(a.agentMgr.Questions()) != 1 {
		t.Fatal("the question went")
	}
}

func TestCLIChatDeny(t *testing.T) {
	a, d, chat := askingApp(t)
	reg := chatRegistry(t, a)
	person := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1, Program: "zsh"} }}
	res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "deny", chat[:8], "toolu_01"}}, person)
	if res.Exit != 0 || res.Stdout != "Denied.\n" {
		t.Fatalf("deny = %+v", res)
	}
	if got := <-d.answered; got != "toolu_0123456789abcdef/reject" {
		t.Errorf("answered %s", got)
	}
	res = cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "deny", chat[:8], "toolu_01"}}, person)
	if res.Exit != cli.ExitFailed || !strings.Contains(res.Stderr, "answered meanwhile") {
		t.Errorf("deny again = %+v", res)
	}
}

func TestCLIChatAllow(t *testing.T) {
	t.Run("asked, declined", func(t *testing.T) {
		a, d, chat := askingApp(t)
		var asked []cli.Question
		env := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1, Program: "zsh"} }, Confirm: func(_ context.Context, q cli.Question) bool {
			asked = append(asked, q)
			return false
		}}
		res := cli.DispatchWith(t.Context(), chatRegistry(t, a), cli.Request{Args: []string{"chat", "allow", chat, "toolu_0123456789abcdef"}}, env)
		if res.Exit != cli.ExitFailed || !strings.Contains(res.Stderr, cli.NotApproved) {
			t.Fatalf("declined = %+v", res)
		}
		if len(asked) != 1 || asked[0].Title != "Allow fake to Run: npm install left-pad?" || !strings.Contains(asked[0].Message, "Kind: execute") ||
			strings.Contains(asked[0].Message, "ghp_") || !strings.Contains(asked[0].Message, "pid 1, zsh") {
			t.Fatalf("asked %+v", asked)
		}
		select {
		case got := <-d.answered:
			t.Fatalf("answered %s after a no", got)
		default:
		}
	})
	t.Run("asked, allowed once", func(t *testing.T) {
		a, d, chat := askingApp(t)
		env := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1} }, Confirm: func(context.Context, cli.Question) bool { return true }}
		res := cli.DispatchWith(t.Context(), chatRegistry(t, a), cli.Request{Args: []string{"chat", "allow", chat[:8], "toolu_01"}}, env)
		if res.Exit != 0 || res.Stdout != "Allowed once.\n" {
			t.Fatalf("allow = %+v", res)
		}
		if got := <-d.answered; got != "toolu_0123456789abcdef/allow" {
			t.Errorf("answered %s, want the one-time allow", got)
		}
	})
	t.Run("answered meanwhile", func(t *testing.T) {
		a, d, chat := askingApp(t)
		withdrawn := false
		env := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1} }, Confirm: func(ctx context.Context, _ cli.Question) bool {
			// The question is answered in the chat while the dialog is up.
			if err := a.agentMgr.Respond(chat, "toolu_0123456789abcdef", "reject"); err != nil {
				t.Error(err)
			}
			select {
			case <-ctx.Done():
				withdrawn = true
			case <-time.After(3 * time.Second):
			}
			return true // a late yes
		}}
		res := cli.DispatchWith(t.Context(), chatRegistry(t, a), cli.Request{Args: []string{"chat", "allow", chat[:8], "toolu_01"}}, env)
		if res.Exit != cli.ExitFailed || !withdrawn {
			t.Fatalf("allow after an answer elsewhere = %+v (withdrawn %v)", res, withdrawn)
		}
		if got := <-d.answered; got != "toolu_0123456789abcdef/reject" {
			t.Errorf("answered %s", got)
		}
		select {
		case got := <-d.answered:
			t.Fatalf("answered again: %s", got)
		default:
		}
	})
}
