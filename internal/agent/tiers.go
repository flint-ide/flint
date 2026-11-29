package agent

import (
	"fmt"
	"maps"
	"slices"
)

// Model tiers name a kind of model instead of a model, so that an agent
// definition can ask for one on whichever engine it runs on
// (docs/design/agent-definitions.md): settings map each tier to a model per
// engine ("agents" → "claude" → "tiers"), with built-in defaults where an
// engine has stable aliases.
const (
	TierFast     = "fast"
	TierBalanced = "balanced"
	TierStrong   = "strong"
)

// Tiers lists the tier names, from the cheapest to the most capable.
func Tiers() []string { return []string{TierFast, TierBalanced, TierStrong} }

// IsTier reports whether model is a tier name rather than a model name.
func IsTier(model string) bool { return slices.Contains(Tiers(), model) }

// DefaultTiers is the built-in model of each tier on engine k: Claude Code's
// own stable aliases. Codex has none, because its model names change; an
// unmapped tier runs on the engine's configured model.
func DefaultTiers(k Kind) map[string]string {
	if k == Claude {
		return map[string]string{TierFast: "haiku", TierBalanced: "sonnet", TierStrong: "opus"}
	}
	return map[string]string{}
}

// CheckTiers validates a tier map from settings: known tier names only, each
// a valid model or "" (no model for that tier, not even the default).
func CheckTiers(tiers map[string]string) error {
	for _, tier := range slices.Sorted(maps.Keys(tiers)) {
		if !IsTier(tier) {
			return fmt.Errorf("unknown model tier %q: use fast, balanced or strong", tier)
		}
		if err := CheckModel(tiers[tier]); err != nil {
			return fmt.Errorf("tier %s: %w", tier, err)
		}
	}
	return nil
}

// TierModels is the model each tier runs on for engine k: settings (a tier
// set to "" has none) over the built-in defaults. A tier missing from the
// result has no model of its own.
func TierModels(k Kind, settings map[string]string) map[string]string {
	out := DefaultTiers(k)
	for tier, model := range settings {
		if IsTier(tier) {
			out[tier] = model
		}
	}
	maps.DeleteFunc(out, func(_, model string) bool { return model == "" })
	return out
}

// The layers ChooseModel decides between (ModelChoice.From).
const (
	// FromStep: the workflow step's own model.
	FromStep = "step"
	// FromAgent: the defined agent's model.
	FromAgent = "agent"
	// FromSettings: the engine's model from Settings ▸ Agents.
	FromSettings = "settings"
	// FromCLI: none set; the CLI's own default.
	FromCLI = "cli"
)

// ModelChoice is the model a chat runs on and the layer that chose it.
type ModelChoice struct {
	// Model is the model to pass; "" leaves it to the CLI.
	Model string
	From  string
}

// ChooseModel decides the model of a chat on engine k with settings c.
// Precedence, first that applies: step (a tier mapped on k, or a model name
// when the step's agent pins engine stepEngine == k), defined (the same for a
// defined agent's model, definedEngine its pinned engine), then c.Model, then
// the CLI's own. A tier without a model on k does not apply.
func ChooseModel(k Kind, c Config, step string, stepEngine Kind, defined string, definedEngine Kind) ModelChoice {
	if m := layerModel(k, c, step, stepEngine); m != "" {
		return ModelChoice{Model: m, From: FromStep}
	}
	if m := layerModel(k, c, defined, definedEngine); m != "" {
		return ModelChoice{Model: m, From: FromAgent}
	}
	if c.Model != "" {
		return ModelChoice{Model: c.Model, From: FromSettings}
	}
	return ModelChoice{From: FromCLI}
}

// layerModel is the model a layer's value names on engine k ("" = none).
func layerModel(k Kind, c Config, value string, pinned Kind) string {
	switch {
	case IsTier(value):
		return c.Tiers[value]
	case value != "" && pinned == k:
		return value
	}
	return ""
}
