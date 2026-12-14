package agents

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"flint/internal/fuzzy"
	"flint/internal/prompts"
	"flint/nativeui/editor"
)

// The pure parts of the prompt library (lib/prompts.ts) and of the @
// mentions of the chat input (lib/fileMentions.ts, ui/src/chat/mention.ts).

// PromptLibrary mirrors what the area uses of main's PromptLibrary
// (PromptsAPI.List).
type PromptLibrary struct {
	Prompts  []prompts.Prompt
	Problems []string
	// PersonalDir holds the user's own prompts.
	PersonalDir string
}

// PromptInput mirrors main's PromptInput (PromptsAPI.Expand): the editor
// context a prompt's placeholders can use.
type PromptInput struct {
	Selection, File, Problems string
	Args                      map[string]string
}

// SlashQuery is the "/" picker's query when the draft is a single "/word"
// (possibly just "/"); ok false otherwise. Anything after a space or a
// newline closes the picker, so "/compact focus on tests" goes to the
// agent as typed.
func SlashQuery(draft string) (string, bool) {
	q, ok := strings.CutPrefix(draft, "/")
	if !ok || strings.IndexFunc(q, unicode.IsSpace) >= 0 {
		return "", false
	}
	return q, true
}

// ForAgent is whether a prompt is offered in a chat with agent ("" = any
// chat); a prompt limited to an engine also applies to a defined agent
// running on it.
func ForAgent(p prompts.Prompt, agent, engine string) bool {
	return p.Agent == "" || agent == "" || p.Agent == agent || p.Agent == engine
}

// MatchPrompts are the prompts matching query, best first: the exact name,
// names starting with it, names containing it, then descriptions containing
// it. Case-insensitive.
func MatchPrompts(list []prompts.Prompt, query, agent, engine string) []prompts.Prompt {
	q := strings.ToLower(query)
	rank := func(p prompts.Prompt) int {
		name := strings.ToLower(p.Name)
		switch {
		case name == q:
			return 0
		case strings.HasPrefix(name, q):
			return 1
		case strings.Contains(name, q):
			return 2
		case strings.Contains(strings.ToLower(p.Description), q):
			return 3
		}
		return -1
	}
	type ranked struct {
		p prompts.Prompt
		r int
	}
	var out []ranked
	for _, p := range list {
		if !ForAgent(p, agent, engine) {
			continue
		}
		if r := rank(p); r >= 0 {
			out = append(out, ranked{p, r})
		}
	}
	slices.SortStableFunc(out, func(a, b ranked) int {
		if a.r != b.r {
			return a.r - b.r
		}
		return strings.Compare(a.p.Name, b.p.Name)
	})
	res := make([]prompts.Prompt, len(out))
	for i, x := range out {
		res[i] = x.p
	}
	return res
}

// SourceLabel is where a prompt comes from, as the picker shows it.
func SourceLabel(p prompts.Prompt) string {
	if p.Untrusted {
		return "untrusted repo"
	}
	switch p.Source {
	case prompts.SourceProject:
		return "repo"
	case prompts.SourcePersonal:
		return "personal"
	}
	return "built-in"
}

var validPromptName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// ValidPromptName is Go's prompts.ValidName.
func ValidPromptName(name string) bool { return len(name) <= 64 && validPromptName.MatchString(name) }

// severityName is CodeMirror's name of a diagnostic's severity.
func severityName(s editor.Severity) string {
	switch s {
	case editor.SeverityError:
		return "error"
	case editor.SeverityWarning:
		return "warning"
	case editor.SeverityHint:
		return "hint"
	}
	return "info"
}

// ProblemsText is a file's diagnostics, one "- line:col severity (source):
// message" per line, for {{problems}} (lib/lspAgent.ts problemsText,
// lib/agentPrompt.ts problemLine). Columns count UTF-16 units from 1, as
// the web UI's do.
func ProblemsText(text string, ds []editor.Diagnostic) string {
	lines := strings.Split(text, "\n")
	var out []string
	for _, d := range ds {
		col := d.From.Col
		if d.From.Line < len(lines) && col <= len(lines[d.From.Line]) {
			col = len(utf16.Encode([]rune(lines[d.From.Line][:col])))
		}
		source := ""
		if d.Source != "" {
			source = " (" + d.Source + ")"
		}
		msg := strings.ReplaceAll(strings.TrimSpace(d.Message), "\n", "\n  ")
		out = append(out, fmt.Sprintf("- %d:%d %s%s: %s", d.From.Line+1, col+1, severityName(d.Severity), source, msg))
	}
	return strings.Join(out, "\n")
}

// --- @ mentions ---

// MentionToken is the mention being typed: Start is the trigger's offset,
// End the end of the whole token (it may run past the caret), Query the
// text between the trigger and the caret. Offsets count runes.
type MentionToken struct {
	Start, End int
	Query      string
}

func isQueryRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.Is(unicode.M, r) || unicode.IsNumber(r) || strings.ContainsRune("/._:-", r)
}

func isMentionBoundary(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("([{<\"'`", r) }

// MentionQueryAt is the mention token under the caret (a rune offset), or
// ok false. "@" counts only at the start of the text or after whitespace or
// an opening bracket or quote (so an e-mail address never opens the
// picker); the query may hold letters, digits and / . - _ : (mentionQueryAt).
func MentionQueryAt(text []rune, caret int) (MentionToken, bool) {
	if caret < 0 || caret > len(text) {
		return MentionToken{}, false
	}
	i := caret - 1
	for i >= 0 && text[i] != '@' && !unicode.IsSpace(text[i]) {
		i--
	}
	if i < 0 || text[i] != '@' || (i > 0 && !isMentionBoundary(text[i-1])) {
		return MentionToken{}, false
	}
	q := text[i+1 : caret]
	for _, r := range q {
		if !isQueryRune(r) {
			return MentionToken{}, false
		}
	}
	end := caret
	for end < len(text) && isQueryRune(text[end]) {
		end++
	}
	return MentionToken{Start: i, End: end, Query: string(q)}, true
}

// RemoveMention takes a token out of the text, and one of two spaces it
// would leave (applyMention with an empty insert); it returns the text and
// the caret.
func RemoveMention(text []rune, t MentionToken) ([]rune, int) {
	before, after := text[:t.Start], text[t.End:]
	if len(after) > 0 && after[0] == ' ' && (len(before) == 0 || unicode.IsSpace(before[len(before)-1])) {
		after = after[1:]
	}
	return append(slices.Clone(before), after...), t.Start
}

// FileMention is a row of the @ picker: ID is the file's absolute path,
// what gets attached.
type FileMention struct {
	ID, Label, Detail string
}

// MentionLimit is how many files one query asks for (FILE_MENTION_LIMIT);
// MentionRows how many the picker shows (useMentionPicker's limitPerGroup).
const (
	MentionLimit = 20
	MentionRows  = 8
)

// FileMentionItems are fuzzy file matches as picker rows, in the backend's
// order, each file once (fileMentionItems).
func FileMentionItems(matches []fuzzy.Match, root string) []FileMention {
	seen := map[string]bool{}
	var out []FileMention
	for _, m := range matches {
		rel := m.Path
		if m.Offset > 0 {
			r := []rune(m.Path)
			if m.Offset <= len(r) {
				rel = string(r[m.Offset:])
			}
		}
		base := m.Root
		if base == "" {
			base = root
		}
		id := base + "/" + rel
		if seen[id] {
			continue
		}
		seen[id] = true
		cut := strings.LastIndex(rel, "/")
		it := FileMention{ID: id, Label: rel[cut+1:]}
		if cut > 0 {
			it.Detail = rel[:cut]
		}
		out = append(out, it)
	}
	return out
}
