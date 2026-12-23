package completions

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"flint/internal/pathcmp"
	"flint/internal/redact"
)

// Next-edit predictions: the model gets the lines around the cursor and the
// user's recent edits and rewrites those lines. The one prompt format is that
// of Zeta 2, Zed's open-weights model (a fill-in-the-middle prompt of
// Seed-Coder: what follows the lines, what precedes them, then the lines
// between merge-conflict markers with the cursor marked).

// Tokens of the Zeta 2 prompt format.
const (
	fimSuffix     = "<[fim-suffix]>"
	fimPrefix     = "<[fim-prefix]>"
	fimMiddle     = "<[fim-middle]>"
	fileMarker    = "<filename>"
	cursorMarker  = "<|user_cursor|>"
	currentMarker = "<<<<<<< CURRENT"
	separator     = "======="
	updatedMarker = ">>>>>>> UPDATED"
)

// Bounds of a prediction. The prompt and the answer have to fit in the 4096
// tokens a local server gives a model by default; the format's own sizes are
// about 350 tokens of lines to rewrite and 150 around them.
const (
	MaxPredictBytes = 16 << 10 // the lines to rewrite with what is around them
	MaxEdits        = 6
	maxEditsBytes   = 6 << 10
	predictTokens   = 1024
)

// Edit is one recent edit: the unified diff (its hunks) of the file at Path.
type Edit struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

// PredictRequest is the code around the cursor in the file at Path: the lines
// the model may rewrite, split at the cursor (Head, Tail), what is before and
// after them, and the recent edits, oldest first.
type PredictRequest struct {
	Path   string `json:"path"`
	Before string `json:"before"`
	Head   string `json:"head"`
	Tail   string `json:"tail"`
	After  string `json:"after"`
	Edits  []Edit `json:"edits"`
	// Root is the workspace folder of Path ("" when it is in none): the model
	// sees paths relative to it, and no edit from outside it.
	Root string `json:"-"`
}

// Predict returns the model's version of the request's lines (Head+Tail), or
// "" when there is nothing to ask or nothing usable came back: a file that
// holds credentials, code that contains the format's own markers, an answer
// cut at the token limit. cfg.MaxTokens is not used: an answer is as long as
// the lines it rewrites.
func (c *Client) Predict(ctx context.Context, cfg Config, apiKey string, r PredictRequest) (string, error) {
	cfg.MaxTokens = predictTokens
	if err := cfg.check(); err != nil {
		return "", err
	}
	if redact.SecretFile(r.Path) {
		return "", nil
	}
	if len(r.Before)+len(r.Head)+len(r.Tail)+len(r.After) > MaxPredictBytes {
		return "", fmt.Errorf("the code around the cursor is larger than %d KB", MaxPredictBytes>>10)
	}
	remote := !IsLocal(cfg.Endpoint)
	if remote && secretInLines(r) {
		return "", nil
	}
	prompt := zetaPrompt(r, remote)
	if prompt == "" {
		return "", nil
	}
	payload := map[string]any{"model": cfg.Model, "prompt": prompt, "stream": false}
	stop := []string{updatedMarker}
	switch cfg.Provider {
	case Ollama:
		payload["raw"] = true // the prompt is complete: no chat template around it
		payload["options"] = map[string]any{"num_predict": cfg.MaxTokens, "temperature": temperature, "stop": stop}
	case OpenAI:
		payload["max_tokens"] = cfg.MaxTokens
		payload["temperature"] = temperature
		payload["stop"] = stop
	}
	a, err := c.post(ctx, cfg, apiKey, payload)
	if err != nil {
		return "", err
	}
	return zetaAnswer(a), nil
}

// secretInLines reports whether the lines to rewrite hold a credential, or part
// of one that starts before them or ends after them. They can't be redacted:
// the model would write the redaction into the file.
func secretInLines(r PredictRequest) bool {
	lines := r.Head + r.Tail
	return redact.Secrets(r.Before+lines+r.After) != redact.Secrets(r.Before)+lines+redact.Secrets(r.After)
}

// zetaPrompt is r in the Zeta 2 format; "" when r's code contains a marker of
// the format (the model could not tell it from the real one).
func zetaPrompt(r PredictRequest, redacted bool) string {
	path := shownPath(r.Root, r.Path)
	clean := func(s string) string { return s }
	if redacted {
		clean = redact.Secrets
	}
	path, before, after := clean(path), clean(r.Before), clean(r.After)
	if !plainPath(path) || hasMarker(before) || hasMarker(r.Head+r.Tail) || hasMarker(after) {
		return ""
	}
	var b strings.Builder
	b.WriteString(fimSuffix + withNewline(after) + fimPrefix)
	if edits := editHistory(r, clean); edits != "" {
		b.WriteString(fileMarker + "edit_history\n" + edits + "\n")
	}
	b.WriteString(fileMarker + path + "\n")
	b.WriteString(before)
	b.WriteString(currentMarker + "\n" + withNewline(r.Head+cursorMarker+r.Tail) + separator + "\n" + fimMiddle)
	return b.String()
}

// editHistory is the recent edits as the format wants them, oldest first,
// dropping the oldest beyond the bounds. Edits of files with credentials and
// of files outside the workspace folder are left out.
func editHistory(r PredictRequest, clean func(string) string) string {
	out, count := "", 0
	for i := len(r.Edits) - 1; i >= 0 && count < MaxEdits; i-- {
		e := r.Edits[i]
		if e.Diff == "" || redact.SecretFile(e.Path) || (e.Path != r.Path && (r.Root == "" || !pathcmp.Within(r.Root, e.Path))) {
			continue
		}
		path, diff := clean(shownPath(r.Root, e.Path)), clean(e.Diff)
		if !plainPath(path) || hasMarker(diff) {
			continue
		}
		event := "--- a/" + path + "\n+++ b/" + path + "\n" + withNewline(diff)
		if len(out)+len(event) > maxEditsBytes {
			break
		}
		out, count = event+out, count+1
	}
	return out
}

// zetaAnswer is the rewritten lines in the model's answer, without the final
// line break the format adds.
func zetaAnswer(a answer) string {
	text, _, ended := strings.Cut(a.text, updatedMarker) // a server that ignores "stop"
	if a.truncated && !ended {
		return ""
	}
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), cursorMarker, "")
	text = strings.TrimSuffix(text, "\n")
	if hasMarker(text) {
		return ""
	}
	return text
}

// Markers that are whole lines of merge conflicts count only at a line's
// start: "=======" under a heading is common in comments and Markdown, but on
// a line of its own it would end the lines to rewrite.
var lineMarker = regexp.MustCompile(`(?m)^[ +-]?(?:` + currentMarker + `|` + updatedMarker + `|` + separator + `$)`)

func hasMarker(s string) bool {
	for _, m := range []string{fimSuffix, fimPrefix, fimMiddle, fileMarker, cursorMarker} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return lineMarker.MatchString(s)
}

func plainPath(path string) bool {
	return path != "" && !hasMarker(path) && !strings.ContainsFunc(path, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// shownPath is path relative to root with "/", or its name outside of it: the
// folders above a project are the user's own.
func shownPath(root, path string) string {
	if rel, ok := pathcmp.Rel(root, path); root != "" && ok {
		return rel
	}
	return filepath.Base(path)
}

func withNewline(s string) string {
	if strings.HasSuffix(s, "\n") {
		return s
	}
	return s + "\n"
}
