package settings

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"flint/internal/agent"
	"flint/internal/lsp"
)

// CustomLanguageServer is a language server the user adds without code
// ("customLanguageServers"): a language Flint has no server for, or an
// extension's language with another server. It starts only in trusted
// folders. Flint's own languages are changed in "languageServers" instead.
type CustomLanguageServer struct {
	// Language is the id ("elixir"): the status bar and the process use it.
	Language string `json:"language"`
	// Label is how messages name it ("Elixir"); empty uses the id capitalized.
	Label string `json:"label"`
	// LanguageID is the LSP languageId; empty uses Language.
	LanguageID string `json:"languageId"`
	// Extensions are file types with the dot (".ex"); Filenames are exact names.
	Extensions []string `json:"extensions"`
	Filenames  []string `json:"filenames"`
	// Command is a bare name looked up on the login PATH or an absolute path,
	// never a relative one (it would run a file of the project).
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

// Limits for custom language servers.
const (
	MaxCustomLanguageServers = 16
	maxCustomLanguageID      = 32
	maxCustomLanguageLabel   = 64
	maxCustomFileTypes       = 32
)

var (
	customLanguagePattern   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	customLanguageIDPattern = regexp.MustCompile(`^[a-z][a-z0-9.+-]*$`)
	customExtensionPattern  = regexp.MustCompile(`^\.[A-Za-z0-9][A-Za-z0-9_+-]{0,15}$`)
	customFilenamePattern   = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,64}$`)
)

// CheckCustomLanguageServer reports why one entry would be refused. The list
// rules (count, repeated ids and file types) are checked by
// validateCustomLanguageServers.
func CheckCustomLanguageServer(c CustomLanguageServer) error {
	switch {
	case c.Language == "":
		return errors.New("language is empty")
	case len(c.Language) > maxCustomLanguageID || !customLanguagePattern.MatchString(c.Language):
		return fmt.Errorf("language %q: use lowercase letters, digits and dashes, starting with a letter (at most %d)", c.Language, maxCustomLanguageID)
	case len(c.Label) > maxCustomLanguageLabel:
		return fmt.Errorf("name longer than %d characters", maxCustomLanguageLabel)
	case c.Label != strings.TrimSpace(c.Label) || strings.ContainsFunc(c.Label, unicode.IsControl):
		return fmt.Errorf("invalid name %q", c.Label)
	case c.LanguageID != "" && (len(c.LanguageID) > maxCustomLanguageID || !customLanguageIDPattern.MatchString(c.LanguageID)):
		return fmt.Errorf("languageId %q: use lowercase letters, digits and . + - (at most %d)", c.LanguageID, maxCustomLanguageID)
	case len(c.Extensions)+len(c.Filenames) == 0:
		return errors.New("add at least one file extension or file name")
	case len(c.Extensions)+len(c.Filenames) > maxCustomFileTypes:
		return fmt.Errorf("too many file types (max %d)", maxCustomFileTypes)
	}
	for _, e := range c.Extensions {
		if !customExtensionPattern.MatchString(e) {
			return fmt.Errorf("extension %q: write it with the dot and no slash (.ex, at most 16 characters)", e)
		}
	}
	for _, f := range c.Filenames {
		if !customFilenamePattern.MatchString(f) || f == "." || f == ".." {
			return fmt.Errorf("file name %q: use a plain name without a slash (Gemfile, at most 64 characters)", f)
		}
	}
	if c.Command == "" {
		return errors.New("command is empty")
	}
	if err := agent.CheckPath(c.Command); err != nil {
		return fmt.Errorf("command: %w", err)
	}
	if err := lsp.CheckArgs(c.Args); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

// CustomLanguageCheck is the verdict on one entry for Settings: an Error
// refuses the save, a Note says the entry is partly or wholly not used.
type CustomLanguageCheck struct {
	Error string `json:"error"`
	Note  string `json:"note"`
}

// CheckCustomLanguageServers checks every entry, in list order, as Save
// would. A list-level error (the limit, a repeated id or file type) is given
// on the entry that causes it. Nothing runs and no PATH is searched.
func CheckCustomLanguageServers(list []CustomLanguageServer) []CustomLanguageCheck {
	out := make([]CustomLanguageCheck, len(list))
	ids := map[string]bool{}
	types := map[string]bool{}
	for i, c := range list {
		switch err := CheckCustomLanguageServer(c); {
		case i >= MaxCustomLanguageServers:
			out[i].Error = fmt.Sprintf("too many custom language servers (max %d)", MaxCustomLanguageServers)
		case err != nil:
			out[i].Error = err.Error()
		case ids[c.Language]:
			out[i].Error = fmt.Sprintf("language %q is used twice", c.Language)
		default:
			if dup := repeatedFileType(c, types); dup != "" {
				out[i].Error = fmt.Sprintf("%s is used by two entries", dup)
			}
		}
		if out[i].Error == "" {
			ids[c.Language] = true
		}
	}
	notes := lsp.CustomNotes(customLanguages(list))
	for i := range out {
		if out[i].Error == "" {
			out[i].Note = notes[i]
		}
	}
	return out
}

// repeatedFileType records c's file types in seen and returns the first one
// an earlier entry already has ("" when none). A type listed twice in c
// itself is not a repeat.
func repeatedFileType(c CustomLanguageServer, seen map[string]bool) string {
	dup := ""
	own := map[string]bool{}
	mark := func(k, shown string) {
		if own[k] {
			return
		}
		own[k] = true
		if seen[k] && dup == "" {
			dup = shown
		}
		seen[k] = true
	}
	for _, e := range c.Extensions {
		mark("e:"+strings.ToLower(e), e)
	}
	for _, f := range c.Filenames {
		mark("f:"+f, f)
	}
	return dup
}

func validateCustomLanguageServers(list []CustomLanguageServer) error {
	for i, c := range CheckCustomLanguageServers(list) {
		if c.Error != "" {
			if i >= MaxCustomLanguageServers {
				return errors.New(c.Error)
			}
			return fmt.Errorf("customLanguageServers: %s", c.Error)
		}
	}
	return nil
}

// normalizeCustomLanguageServers keeps the valid entries (a broken one is
// dropped whole: half an entry could start the wrong command), without a
// later entry that repeats an id or file type, up to the limit.
func normalizeCustomLanguageServers(list []CustomLanguageServer) []CustomLanguageServer {
	out := []CustomLanguageServer{}
	ids := map[string]bool{}
	types := map[string]bool{}
	for _, c := range list {
		if len(out) >= MaxCustomLanguageServers {
			break
		}
		c = cloneCustomLanguageServer(c)
		if CheckCustomLanguageServer(c) != nil || ids[c.Language] {
			continue
		}
		trial := maps.Clone(types)
		if repeatedFileType(c, trial) != "" {
			continue
		}
		types = trial
		ids[c.Language] = true
		out = append(out, c)
	}
	return out
}

func cloneCustomLanguageServer(c CustomLanguageServer) CustomLanguageServer {
	c.Extensions = cloneArgs(c.Extensions)
	c.Filenames = cloneArgs(c.Filenames)
	c.Args = cloneArgs(c.Args)
	return c
}

func cloneCustomLanguageServers(list []CustomLanguageServer) []CustomLanguageServer {
	out := make([]CustomLanguageServer, len(list))
	for i, c := range list {
		out[i] = cloneCustomLanguageServer(c)
	}
	return out
}

// CustomLanguages converts the entries for lsp.SetCustomLanguages, filling
// in the default languageId and label and lower-casing the extensions.
func (s Settings) CustomLanguages() []lsp.CustomLanguage {
	return customLanguages(s.CustomLanguageServers)
}

func customLanguages(list []CustomLanguageServer) []lsp.CustomLanguage {
	out := make([]lsp.CustomLanguage, len(list))
	for i, c := range list {
		l := lsp.CustomLanguage{
			Language: c.Language, LanguageID: c.LanguageID, Label: c.Label,
			Extensions: make([]string, len(c.Extensions)), Filenames: slices.Clone(c.Filenames),
			Command: append([]string{c.Command}, c.Args...),
		}
		for j, e := range c.Extensions {
			l.Extensions[j] = strings.ToLower(e)
		}
		if l.LanguageID == "" {
			l.LanguageID = c.Language
		}
		if l.Label == "" && c.Language != "" { // an empty id is an error reported elsewhere
			l.Label = strings.ToUpper(c.Language[:1]) + c.Language[1:]
		}
		out[i] = l
	}
	return out
}
