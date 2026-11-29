package lsp

import (
	"maps"
	"slices"
	"strings"
)

// FileType is one language's file types in effect, for the editor: it
// attaches the language client to a file whose language has a server, and
// names the language in the status bar.
type FileType struct {
	Language string `json:"language"`
	Label    string `json:"label"`
	// Extensions are lower-case with the dot; Filenames are exact names.
	// Only what the language really serves: a type Flint's own languages
	// claim is not listed under a custom or extension language.
	Extensions []string `json:"extensions"`
	Filenames  []string `json:"filenames"`
	// Server: a language server exists for the language (an extension's
	// language may have none).
	Server bool `json:"server"`
	// Builtin: one of Flint's own languages, which win over the others.
	Builtin bool `json:"builtin"`
	// ToolLanguages maps an extension or file name to the id extension tools
	// know it by, where that is not Language ("c" for .c in "cpp").
	ToolLanguages map[string]string `json:"toolLanguages,omitempty"`
}

// FileTypes lists the effective file types: Flint's own languages first,
// then the user's custom servers, then the extensions' languages, so the
// first match of a lookup is the language Flint uses.
func FileTypes() []FileType {
	out := make([]FileType, 0, len(specs))
	for _, s := range specs {
		ft := FileType{
			Language: s.Language, Label: s.Label, Server: true, Builtin: true,
			Extensions: slices.Sorted(maps.Keys(s.Extensions)), Filenames: slices.Sorted(maps.Keys(s.Filenames)),
		}
		if s.ToolByID {
			ft.ToolLanguages = map[string]string{}
			for _, m := range []map[string]string{s.Extensions, s.Filenames} {
				for k, id := range m {
					if id != s.Language {
						ft.ToolLanguages[k] = id
					}
				}
			}
		}
		out = append(out, ft)
	}
	registry.RLock()
	defer registry.RUnlock()
	var custom, ext []FileType
	for name, l := range registry.langs {
		ft := FileType{Language: name, Label: l.Label, Server: len(l.Candidates) > 0, Extensions: []string{}, Filenames: []string{}}
		if ft.Label == "" {
			ft.Label = strings.ToUpper(name[:1]) + name[1:]
		}
		for _, e := range l.Extensions {
			if e = strings.ToLower(e); registry.byExt[e] == name && !slices.Contains(ft.Extensions, e) {
				ft.Extensions = append(ft.Extensions, e)
			}
		}
		for _, f := range l.Filenames {
			if registry.byFilename[f] == name && !slices.Contains(ft.Filenames, f) {
				ft.Filenames = append(ft.Filenames, f)
			}
		}
		if l.custom {
			custom = append(custom, ft)
		} else {
			ext = append(ext, ft)
		}
	}
	byName := func(a, b FileType) int { return strings.Compare(a.Language, b.Language) }
	slices.SortFunc(custom, byName)
	slices.SortFunc(ext, byName)
	return append(append(out, custom...), ext...)
}
