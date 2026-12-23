package main

import (
	"context"
	"errors"
	"fmt"

	"flint/internal/agenttask"
	"flint/internal/cli"
)

// `flint task repair` and `task repair-push`: the user's two decisions about
// Keep CI green (tasks_ci_repair.go), asked in Flint's dialog.

func (t *TaskAPI) cliRepairQuestion(_ context.Context, c *cli.Call) (cli.Question, error) {
	o, err := t.ciRepairOffer(c.Arg(0))
	if err != nil {
		return cli.Question{}, err
	}
	auto, terms := c.Bool("push-without-asking"), "Flint asks you before each push."
	if auto {
		if o.pushProblem != "" {
			return cli.Question{}, errors.New(o.pushProblem)
		}
		terms = o.pushTerms()
	}
	return cli.Question{
		Title: o.title, OK: "Keep CI Green", Message: o.message + "\n\n" + terms,
		Key: fmt.Sprintf("%s/%s/%d/%v/%s", o.task.ID, o.head, o.limit, auto, o.pushProblem),
	}, nil
}

func (t *TaskAPI) cliRepair(_ context.Context, c *cli.Call) (cli.Result, error) {
	o, err := t.ciRepairOffer(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	if err := t.startCIRepair(o, c.Bool("push-without-asking")); err != nil {
		return cli.Result{}, err
	}
	return t.cliRepairState(c.Arg(0)), nil
}

func (t *TaskAPI) cliRepairPushQuestion(_ context.Context, c *cli.Call) (cli.Question, error) {
	o, err := t.ciPushOffer(c.Arg(0))
	if err != nil {
		return cli.Question{}, err
	}
	return cli.Question{Title: ciPushTitle, OK: "Push", Message: o.message, Key: o.task.ID + "/" + o.task.CIRepair.Commit}, nil
}

func (t *TaskAPI) cliRepairPush(_ context.Context, c *cli.Call) (cli.Result, error) {
	o, err := t.ciPushOffer(c.Arg(0))
	if err != nil {
		return cli.Result{}, err
	}
	if err := t.pushCIRepair(o); err != nil {
		return cli.Result{}, err
	}
	return t.cliRepairState(c.Arg(0)), nil
}

func (t *TaskAPI) cliRepairState(id string) cli.Result {
	_, l := t.app.ciRepair(id)
	if l == nil {
		return cli.Result{Text: "Stopped.", JSON: map[string]any{"ciRepair": nil}}
	}
	v := ciRepairView(l)
	return cli.Result{Text: ciRepairText(*v, id), JSON: map[string]any{"ciRepair": v}}
}

// ciRepairText is a loop in one line, as the task's row says it.
func ciRepairText(v CIRepairView, id string) string {
	try, after := fmt.Sprintf("try %d of %d", v.Tries, v.Limit), ""
	if v.Tries > 0 {
		after = " after " + try
	}
	switch v.State {
	case agenttask.RepairWatching:
		if v.Tries == 0 {
			return fmt.Sprintf("Flint keeps it green, at most %d tries", v.Limit)
		}
		return "Flint keeps it green, the fix of " + try + " is pushed"
	case agenttask.RepairWorking:
		return "the agent repairs it, " + try
	case agenttask.RepairPush:
		s := "a fix is ready (" + try + "): flint task repair-push " + id
		if v.Reason != "" {
			s += "\n          " + v.Reason
		}
		return s
	}
	if v.Green {
		return "green" + after
	}
	return "Flint stopped repairing it" + after + ": " + v.Reason
}
