package lsp

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// ExtensionLanguage is a language an installed, enabled extension adds
// (manifest contributes.languages), or a custom server from settings.json
// (see CustomLanguage). Precedence: Flint's own languages win over a custom
// server, and a custom server wins over an extension's, for the same
// language id and for the same file type or name.
type ExtensionLanguage struct {
	// Language names it ("ruby"); LanguageID is the LSP languageId.
	Language   string
	LanguageID string
	// Label is the language's name for people ("Ruby").
	Label string
	// Extensions are lower-case, with the dot; Filenames are exact names.
	Extensions []string
	Filenames  []string
	// Candidates are the server command lines, programs already resolved
	// (a name for PATH, or an absolute path inside the extension). None: the
	// language has no server.
	Candidates [][]string
	Install    string
	// Source names the extension, for messages ("settings" for a custom server).
	Source string
	// custom: the user's server from settings.json, held to its own trust
	// rule and messages.
	custom bool
}

// CustomLanguage is a language server the user added in settings.json
// ("customLanguageServers"). Command is already validated (internal/settings).
type CustomLanguage struct {
	Language, LanguageID, Label string
	Extensions, Filenames       []string
	Command                     []string // program, then arguments
}

// customSource is the Source of a custom server.
const customSource = "settings"

// extensionTrustReason: an extension's server is a program Flint doesn't
// know, so it starts only in trusted folders.
const extensionTrustReason = "a language server from an extension may run the folder's code"

// registry holds the custom and extension languages; reads are frequent
// (every file opened), writes happen when settings or the installed
// extensions change.
var registry struct {
	sync.RWMutex
	custom     []CustomLanguage
	extensions []ExtensionLanguage
	// langs, byExt and byFilename are the effective table built from both.
	langs      map[string]ExtensionLanguage
	byExt      map[string]string
	byFilename map[string]string
	// onChange are the managers to restart servers of changed languages.
	onChange []func(languages []string)
}

// SetExtensionLanguages replaces the extensions' languages and restarts the
// servers of languages that changed or went away. A language Flint knows
// itself, a custom one, or a file type already served is skipped; between
// extensions the first one listed wins.
func SetExtensionLanguages(list []ExtensionLanguage) {
	registry.Lock()
	registry.extensions = slices.Clone(list)
	changed, hooks := rebuildLocked()
	registry.Unlock()
	notify(changed, hooks)
}

// SetCustomLanguages replaces the user's custom servers (settings.json) and
// restarts the servers of languages that changed, including an extension's
// language a custom entry shadows or stops shadowing. An entry whose program
// is a relative path is dropped: settings refuse it already, and a caller
// that skipped validation must not run a file of the project.
func SetCustomLanguages(list []CustomLanguage) {
	kept := make([]CustomLanguage, 0, len(list))
	for _, c := range list {
		if len(c.Command) == 0 || c.Command[0] == "" || (strings.ContainsRune(c.Command[0], '/') && !filepath.IsAbs(c.Command[0])) {
			continue
		}
		kept = append(kept, c)
	}
	registry.Lock()
	registry.custom = kept
	changed, hooks := rebuildLocked()
	registry.Unlock()
	notify(changed, hooks)
}

func notify(changed []string, hooks []func([]string)) {
	if len(changed) > 0 {
		for _, h := range hooks {
			h(changed)
		}
	}
}

// rebuildLocked applies the tier rules: custom entries first, then
// extensions, each skipping what an earlier tier or Flint itself claims.
func rebuildLocked() (changed []string, hooks []func([]string)) {
	langs := map[string]ExtensionLanguage{}
	byExt := map[string]string{}
	byFilename := map[string]string{}
	add := func(l ExtensionLanguage) {
		if _, builtin := builtinSpec(l.Language); builtin || langs[l.Language].Language != "" {
			return
		}
		langs[l.Language] = l
		for _, e := range l.Extensions {
			e = strings.ToLower(e)
			if _, builtin := builtinByExt[e]; !builtin && byExt[e] == "" {
				byExt[e] = l.Language
			}
		}
		for _, f := range l.Filenames {
			if _, builtin := builtinByFilename[f]; !builtin && byFilename[f] == "" {
				byFilename[f] = l.Language
			}
		}
	}
	for _, c := range registry.custom {
		add(c.language())
	}
	for _, l := range registry.extensions {
		add(l)
	}
	changed = changedLanguages(registry.langs, langs)
	registry.langs, registry.byExt, registry.byFilename = langs, byExt, byFilename
	return changed, slices.Clone(registry.onChange)
}

func (c CustomLanguage) language() ExtensionLanguage {
	exts := make([]string, len(c.Extensions))
	for i, e := range c.Extensions {
		exts[i] = strings.ToLower(e)
	}
	id := c.LanguageID
	if id == "" {
		id = c.Language
	}
	return ExtensionLanguage{
		Language: c.Language, LanguageID: id, Label: c.Label, Extensions: exts, Filenames: slices.Clone(c.Filenames),
		Candidates: [][]string{slices.Clone(c.Command)}, Source: customSource, custom: true,
	}
}

// CustomNotes returns, per entry of list, a note for Settings ("" when the
// entry is used as written): which of its language id or file types Flint's
// own languages take, and which extension language it replaces. Validation
// is internal/settings's job; this only reads the tables.
func CustomNotes(list []CustomLanguage) []string {
	registry.RLock()
	exts := slices.Clone(registry.extensions)
	registry.RUnlock()
	out := make([]string, len(list))
	for i, c := range list {
		var notes []string
		if s, ok := builtinSpec(c.Language); ok {
			notes = append(notes, fmt.Sprintf("%s is served by Flint's own %s server; set that server in %s above", c.Language, s.Label, s.Label))
		}
		taken := func(name string, k fileKind) {
			if s, _ := builtinSpec(k.language); k.language != c.Language {
				notes = append(notes, fmt.Sprintf("%s is served by Flint's own %s server; set that server in %s above", name, s.Label, s.Label))
			}
		}
		for _, e := range c.Extensions {
			if k, ok := builtinByExt[strings.ToLower(e)]; ok {
				taken(e, k)
			}
		}
		for _, f := range c.Filenames {
			if k, ok := builtinByFilename[f]; ok {
				taken(f, k)
			}
		}
		if _, builtin := builtinSpec(c.Language); !builtin {
			for _, x := range exts {
				if len(x.Candidates) > 0 && x.Language == c.Language {
					notes = append(notes, fmt.Sprintf("Replaces the %s language from the extension %s", cmp.Or(x.Label, x.Language), x.Source))
				}
			}
		}
		out[i] = strings.Join(notes, "; ")
	}
	return out
}

func changedLanguages(prev, next map[string]ExtensionLanguage) []string {
	var out []string
	for name, p := range prev {
		if n, ok := next[name]; !ok || !sameLanguage(p, n) {
			out = append(out, name)
		}
	}
	for name := range next {
		if _, ok := prev[name]; !ok {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func sameLanguage(a, b ExtensionLanguage) bool {
	return a.LanguageID == b.LanguageID && a.custom == b.custom && a.Label == b.Label && a.Install == b.Install && a.Source == b.Source &&
		slices.Equal(a.Extensions, b.Extensions) && slices.Equal(a.Filenames, b.Filenames) &&
		slices.EqualFunc(a.Candidates, b.Candidates, slices.Equal[[]string])
}

// onExtensionLanguagesChanged registers a manager's restart hook.
func onExtensionLanguagesChanged(h func(languages []string)) {
	registry.Lock()
	defer registry.Unlock()
	registry.onChange = append(registry.onChange, h)
}

// extensionLanguageFor finds an extension's language for path.
func extensionLanguageFor(path string) (ExtensionLanguage, bool) {
	registry.RLock()
	defer registry.RUnlock()
	name := registry.byFilename[filepath.Base(path)]
	if name == "" {
		name = registry.byExt[strings.ToLower(filepath.Ext(path))]
	}
	l, ok := registry.langs[name]
	return l, ok && name != ""
}

func extensionLanguage(name string) (ExtensionLanguage, bool) {
	registry.RLock()
	defer registry.RUnlock()
	l, ok := registry.langs[name]
	return l, ok
}

// LanguageOf names the language of path: Flint's own ("go", "ruby", …)
// first, else a custom or extension language, with or without a server.
// label is its name for messages ("Ruby"). For C and shell files the id is
// the LSP languageId ("c", "cpp", "shellscript"), which an extension's
// debugger, test runner and decorations refer to; use languageFor for the
// server's language.
func LanguageOf(path string) (language, label string, ok bool) {
	if k, ok := builtinFor(path); ok {
		return k.toolLanguage(), displayName(k.language), true
	}
	if l, ok := extensionLanguageFor(path); ok {
		if l.Label == "" {
			l.Label = l.Language
		}
		return l.Language, l.Label, true
	}
	return "", "", false
}

// ExtensionLanguages lists the extensions' languages in effect, for Settings
// and the status bar.
func ExtensionLanguages() []ExtensionLanguage {
	registry.RLock()
	defer registry.RUnlock()
	out := make([]ExtensionLanguage, 0, len(registry.langs))
	for _, l := range registry.langs {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b ExtensionLanguage) int { return strings.Compare(a.Language, b.Language) })
	return out
}
