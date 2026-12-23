package settings

import (
	"fmt"

	"flint/internal/completions"
)

// Completions configures inline suggestions from a code model ("completions").
// The API key, when the endpoint needs one, is in the Keychain, never here.
type Completions struct {
	// Enabled turns suggestions on (off by default: they send code to Endpoint).
	Enabled bool `json:"enabled"`
	// Provider is "ollama" (/api/generate) or "openai" (an OpenAI-compatible
	// /v1/completions).
	Provider string `json:"provider"`
	// Endpoint is the server's base URL; http only for localhost.
	Endpoint string `json:"endpoint"`
	// Model is a fill-in-the-middle capable code model.
	Model string `json:"model"`
	// DebounceMs is the typing pause before a suggestion is asked for.
	DebounceMs int `json:"debounceMs"`
	// MaxTokens bounds the length of a suggestion.
	MaxTokens int `json:"maxTokens"`
	// ContextLines is how many lines before and after the cursor are sent.
	ContextLines int `json:"contextLines"`
}

// Predictions configures next-edit predictions ("predictions"): what the model
// expects you to change next around the cursor, from your recent edits.
type Predictions struct {
	// Enabled turns predictions on (off by default: they send code to Endpoint).
	Enabled bool `json:"enabled"`
	// Provider and Endpoint are as in Completions.
	Provider string `json:"provider"`
	Endpoint string `json:"endpoint"`
	// Model is a model trained on the Zeta 2 prompt format.
	Model string `json:"model"`
	// DebounceMs is the pause after an edit before a prediction is asked for.
	DebounceMs int `json:"debounceMs"`
}

// InlineEdit configures "Edit with Agent" on the selection.
type InlineEdit struct {
	// ContextLines is how many lines before and after the selection the agent sees.
	ContextLines int `json:"contextLines"`
}

// Bounds of the completion and inline edit settings.
const (
	MinCompletionDebounceMs   = 50
	MaxCompletionDebounceMs   = 5000
	MinCompletionTokens       = 1
	MaxCompletionTokens       = 512
	MinCompletionContextLines = 1
	MaxCompletionContextLines = 1000
	MaxInlineEditContextLines = 500
)

func defaultCompletions() Completions {
	return Completions{
		Provider:     completions.Ollama,
		Endpoint:     "http://localhost:11434",
		Model:        "qwen2.5-coder:1.5b-base",
		DebounceMs:   300,
		MaxTokens:    64,
		ContextLines: 100,
	}
}

func defaultPredictions() Predictions {
	return Predictions{
		Provider:   completions.Ollama,
		Endpoint:   "http://localhost:11434",
		Model:      "zeta2",
		DebounceMs: 300,
	}
}

func defaultInlineEdit() InlineEdit { return InlineEdit{ContextLines: 60} }

// CompletionConfig is the completions package's view of the settings.
func (s Settings) CompletionConfig() completions.Config {
	c := s.Completions
	return completions.Config{Provider: c.Provider, Endpoint: c.Endpoint, Model: c.Model, MaxTokens: c.MaxTokens}
}

// PredictionConfig is the completions package's view of the settings.
func (s Settings) PredictionConfig() completions.Config {
	p := s.Predictions
	return completions.Config{Provider: p.Provider, Endpoint: p.Endpoint, Model: p.Model}
}

func validateCompletions(c Completions) error {
	if err := validateServer("completions", c.Provider, c.Endpoint, c.Model); err != nil {
		return err
	}
	for _, r := range []struct {
		name        string
		v, min, max int
	}{
		{"debounceMs", c.DebounceMs, MinCompletionDebounceMs, MaxCompletionDebounceMs},
		{"maxTokens", c.MaxTokens, MinCompletionTokens, MaxCompletionTokens},
		{"contextLines", c.ContextLines, MinCompletionContextLines, MaxCompletionContextLines},
	} {
		if r.v < r.min || r.v > r.max {
			return fmt.Errorf("completions.%s %d out of range %d–%d", r.name, r.v, r.min, r.max)
		}
	}
	return nil
}

func validatePredictions(p Predictions) error {
	if err := validateServer("predictions", p.Provider, p.Endpoint, p.Model); err != nil {
		return err
	}
	if p.DebounceMs < MinCompletionDebounceMs || p.DebounceMs > MaxCompletionDebounceMs {
		return fmt.Errorf("predictions.debounceMs %d out of range %d–%d", p.DebounceMs, MinCompletionDebounceMs, MaxCompletionDebounceMs)
	}
	return nil
}

func validateServer(key, provider, endpoint, model string) error {
	if !completions.ValidProvider(provider) {
		return fmt.Errorf("%s: unsupported provider %q", key, provider)
	}
	if err := completions.CheckEndpoint(endpoint); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	if err := completions.CheckModel(model); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

func validateInlineEdit(e InlineEdit) error {
	if e.ContextLines < 0 || e.ContextLines > MaxInlineEditContextLines {
		return fmt.Errorf("inlineEdit.contextLines %d out of range 0–%d", e.ContextLines, MaxInlineEditContextLines)
	}
	return nil
}

// normalizeCompletions keeps Enabled and replaces each invalid value by its
// default; numbers are clamped (0 or missing is the default).
func normalizeCompletions(c Completions) Completions {
	def := defaultCompletions()
	out := c
	out.Provider, out.Endpoint, out.Model = normalizeServer(c.Provider, c.Endpoint, c.Model, def.Provider, def.Endpoint, def.Model)
	out.DebounceMs = clampOr(c.DebounceMs, MinCompletionDebounceMs, MaxCompletionDebounceMs, def.DebounceMs)
	out.MaxTokens = clampOr(c.MaxTokens, MinCompletionTokens, MaxCompletionTokens, def.MaxTokens)
	out.ContextLines = clampOr(c.ContextLines, MinCompletionContextLines, MaxCompletionContextLines, def.ContextLines)
	return out
}

func normalizePredictions(p Predictions) Predictions {
	def := defaultPredictions()
	out := p
	out.Provider, out.Endpoint, out.Model = normalizeServer(p.Provider, p.Endpoint, p.Model, def.Provider, def.Endpoint, def.Model)
	out.DebounceMs = clampOr(p.DebounceMs, MinCompletionDebounceMs, MaxCompletionDebounceMs, def.DebounceMs)
	return out
}

func normalizeServer(provider, endpoint, model, defProvider, defEndpoint, defModel string) (string, string, string) {
	if !completions.ValidProvider(provider) {
		provider = defProvider
	}
	if completions.CheckEndpoint(endpoint) != nil {
		endpoint = defEndpoint
	}
	if completions.CheckModel(model) != nil {
		model = defModel
	}
	return provider, endpoint, model
}

// clampOr is v within lo–hi, or d for 0 (missing).
func clampOr(v, lo, hi, d int) int {
	if v == 0 {
		return d
	}
	return max(lo, min(hi, v))
}

func normalizeInlineEdit(e InlineEdit) InlineEdit {
	return InlineEdit{ContextLines: max(0, min(MaxInlineEditContextLines, e.ContextLines))}
}
