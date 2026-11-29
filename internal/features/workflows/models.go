package workflows

import (
	"cmp"
	"errors"
	"fmt"

	"flint/internal/agent"
	"flint/internal/feature"
)

// Which model a step's chat runs on (docs/design/workflows.md, "Models and
// cost"). The host decides (feature.Host.ChatModel: step over a defined
// agent's model over the engine's settings); this file asks it, and leaves the
// step's model out when workflows.useStepModels is off.

// stepModel is the model key a step's chat is started with: the step's own,
// or "" when it has none or per-step models are off.
func stepModel(s Step, on bool) string {
	if !on || s.Kind != KindAgent && s.Kind != KindReview {
		return ""
	}
	return s.Model
}

// useStepModels reads workflows.useStepModels.
func (e *engine) useStepModels() bool { return Section.Get(e.host.Settings()).UseStepModels }

// chooseModel is the model step m of r is asked to run on: only a step with
// its own model (and the setting on) asks for one. A zero choice leaves the
// model to the agent, as before the key existed. The step's agent pins the
// engine of a model name, also when the fallback agent takes the step.
func (e *engine) chooseModel(r Run, m int) feature.ModelChoice {
	model := stepModel(r.Steps[m], e.useStepModels())
	if model == "" {
		return feature.ModelChoice{}
	}
	c, err := e.host.ChatModel(r.memberAgent(m), r.Steps[m].Agent, model)
	if err != nil || c.From != agent.FromStep {
		return feature.ModelChoice{}
	}
	return c
}

// taskChatModel is the Instance.TaskChatModel hook: the model of the first
// step's chat, which Flint starts as the task's own.
func (e *engine) taskChatModel(st feature.TaskStart) feature.ModelChoice {
	r, ok := e.startingRun(st)
	if !ok || len(r.Steps) == 0 {
		return feature.ModelChoice{}
	}
	return e.chooseModel(r, 0)
}

// checkModels refuses a run whose step has a model name that its agent
// cannot take: the name belongs to one engine, so the step's agent (else the
// run's) must run on exactly one (a tier never refuses a start).
func (a *API) checkModels(steps []Step, runAgent string) error {
	if !Section.Get(a.host.Settings()).UseStepModels {
		return nil
	}
	for _, s := range steps {
		if m := stepModel(s, true); m != "" && !agent.IsTier(m) {
			if _, err := a.host.ChatModel(cmp.Or(s.Agent, runAgent), s.Agent, m); err != nil {
				return fmt.Errorf("step %s: %w", s.Title, err)
			}
		}
	}
	return nil
}

// StepModelView is the model a step would run on now (API.StepModels).
type StepModelView struct {
	Step string `json:"step"`
	// Agent is the agent that takes the step and Engine its engine ("" for a
	// custom agent).
	Agent  string `json:"agent"`
	Engine string `json:"engine"`
	// Model is the model it runs on ("" = the agent's own default), From the
	// layer that chose it (step, agent, settings, cli) and Note why a step
	// model did not apply.
	Model string `json:"model"`
	From  string `json:"from"`
	Note  string `json:"note"`
	// Off: per-step models are off (workflows.useStepModels), so the step's
	// own model is left out.
	Off bool `json:"off"`
}

// StepModels says, for each agent and review step of workflow in the
// workspace folder dir, the model it would run on now with the run's agent
// ("" = the default agent) and the current settings. It plans nothing.
func (a *API) StepModels(dir, workflow, runAgent string) ([]StepModelView, error) {
	root, _, err := a.workspaceDir(dir)
	if err != nil {
		return nil, err
	}
	_, steps, err := a.startable(root, workflow)
	if err != nil {
		return nil, err
	}
	return a.stepModels(steps, runAgent)
}

func (a *API) stepModels(steps []Step, runAgent string) ([]StepModelView, error) {
	if len(runAgent) > maxArg {
		return nil, errors.New("that agent is not available")
	}
	on := Section.Get(a.host.Settings()).UseStepModels
	out := []StepModelView{}
	for _, s := range steps {
		if s.Kind != KindAgent && s.Kind != KindReview {
			continue
		}
		c, err := a.host.ChatModel(cmp.Or(s.Agent, runAgent), s.Agent, stepModel(s, on))
		if err != nil {
			return nil, fmt.Errorf("step %s: %w", s.Title, err)
		}
		out = append(out, StepModelView{Step: s.ID, Agent: c.Agent, Engine: c.Engine, Model: c.Model, From: c.From, Note: c.Note, Off: !on && s.Model != ""})
	}
	return out, nil
}
