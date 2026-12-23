package codenav

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"flint/internal/lsp"
	"flint/internal/search"
)

// Bounds on finding a symbol by its name.
const (
	maxSymbolName  = 300
	maxNameMatches = 5000 // lines with the name
	maxNameFiles   = 40   // files whose symbols are looked at
	maxCandidates  = 20   // of an ambiguous name listed
)

// target is a symbol a question is about.
type target struct {
	name string // with its type: Manager.Open
	path string
	pos  lsp.Position // of its name
	kind int
}

// question is a symbol as a person or a model writes it.
type question struct {
	file  string // "" for anywhere
	line  int    // 1-based, 0 for none
	col   int    // 1-based, 0 for none
	names []string
}

var fileLine = regexp.MustCompile(`^(.+?):(\d{1,9})(?::(\d{1,9}))?$`)

// parse reads "Name", "Type.Name", "package.Name", "file.go:Name",
// "file.go:120" (and "file.go:120:7") and "file.go".
func parse(symbol, file string) (question, error) {
	s := strings.TrimSpace(symbol)
	q := question{file: strings.TrimSpace(file)}
	if s == "" && q.file != "" {
		return q, nil
	}
	if s == "" {
		return q, errors.New("name a symbol: Name, Type.Name, file.go:Name or file.go:120")
	}
	if len(s) > maxSymbolName || strings.ContainsFunc(s+q.file, unicode.IsControl) {
		return q, errors.New("that is not the name of a symbol")
	}
	if m := fileLine.FindStringSubmatch(s); m != nil {
		q.file = m[1]
		q.line, _ = strconv.Atoi(m[2])
		q.col, _ = strconv.Atoi(m[3])
		if q.line == 0 {
			return q, errors.New("lines count from 1")
		}
		return q, nil
	}
	name := s
	if i := strings.LastIndex(s, ":"); i > 0 && s[i-1] != ':' && lsp.Supported(s[:i]) {
		q.file, name = s[:i], s[i+1:]
	} else if strings.ContainsAny(s, `/\`) || q.file == "" && lsp.Supported(s) {
		q.file = s
		return q, nil
	}
	name = receiver.ReplaceAllString(strings.TrimSuffix(name, "()"), "$1.")
	q.names = strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == ':' || r == '#' })
	for _, part := range q.names {
		if strings.ContainsFunc(part, func(r rune) bool {
			return r != '_' && r != '$' && r != '~' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}) {
			q.names = nil
		}
	}
	if len(q.names) == 0 {
		return q, fmt.Errorf("%q is not the name of a symbol: write Name, Type.Name, file.go:Name or file.go:120", clip(s))
	}
	return q, nil
}

// Ambiguous is the answer to a name several symbols have.
type Ambiguous struct {
	Name       string  `json:"name"`
	Candidates []Place `json:"candidates"`
	Total      int     `json:"total"`
}

func (a *Ambiguous) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d symbols are called %s. Ask again with Type.Name or file:line of the one you mean:", a.Total, a.Name)
	for _, c := range a.Candidates {
		b.WriteString("\n" + c.String())
	}
	if n := a.Total - len(a.Candidates); n > 0 {
		fmt.Fprintf(&b, "\n… %d more", n)
	}
	return b.String()
}

// resolve finds the one symbol a question means; functions says that it asks
// for something that can be called.
func (n *Nav) resolve(ctx context.Context, q question, functions bool) (target, error) {
	list, err := n.find(ctx, q)
	if err != nil {
		return target{}, err
	}
	if functions {
		if fns := slices.DeleteFunc(slices.Clone(list), func(t target) bool { return !callable(t.kind) }); len(fns) > 0 {
			list = fns
		}
	}
	if len(list) > 1 {
		return target{}, n.ambiguous(strings.Join(q.names, "."), list)
	}
	return list[0], nil
}

func (n *Nav) ambiguous(name string, list []target) *Ambiguous {
	a := &Ambiguous{Name: name, Total: len(list)}
	for _, t := range list[:min(len(list), maxCandidates)] {
		a.Candidates = append(a.Candidates, n.placeOf(t))
	}
	return a
}

// find returns the symbols a question can mean, at least one.
func (n *Nav) find(ctx context.Context, q question) ([]target, error) {
	if q.file == "" {
		return n.findName(ctx, q.names)
	}
	path, err := n.file(q.file)
	if err != nil {
		return nil, err
	}
	if err := n.reader.CanAnswer(path); err != nil {
		return nil, err
	}
	list, err := n.symbols(ctx, path)
	if err != nil {
		return nil, err
	}
	switch {
	case q.line > 0:
		return n.atLine(path, list, q)
	case len(q.names) == 0:
		return nil, fmt.Errorf("%s is a file: name a symbol in it, as %[1]s:Name or %[1]s:120", q.file)
	}
	if out := named(path, list, q.names); len(out) > 0 {
		return out, nil
	}
	return nil, fmt.Errorf("%s declares no %s", q.file, strings.Join(q.names, "."))
}

// atLine is what is declared on a line, else the function around it.
func (n *Nav) atLine(path string, list []lsp.Symbol, q question) ([]target, error) {
	lines := n.reader.Lines(path)
	if q.line > len(lines) {
		return nil, fmt.Errorf("%s has no line %d", q.file, q.line)
	}
	at := q.line - 1
	if q.col > 0 {
		pos := lsp.Position{Line: at, Character: q.col - 1}
		t := target{name: word(lines[at], q.col-1), path: path, pos: pos}
		if i := declared(list, pos); i >= 0 {
			t.name, t.kind = qualified(list, i), list[i].Kind
		}
		if t.name == "" {
			return nil, fmt.Errorf("%s:%d:%d names nothing", q.file, q.line, q.col)
		}
		return []target{t}, nil
	}
	i := slices.IndexFunc(list, func(s lsp.Symbol) bool { return s.Selection.Start.Line == at })
	if i < 0 {
		first := len(lines[at]) - len(strings.TrimLeft(lines[at], " \t"))
		i = around(list, lsp.Position{Line: at, Character: first})
	}
	if i < 0 {
		return nil, fmt.Errorf("%s:%d is in no function: name a line inside one, or the symbol", q.file, q.line)
	}
	return []target{{qualified(list, i), path, list[i].Selection.Start, list[i].Kind}}, nil
}

func identifier(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// word is the identifier at or right before a UTF-16 offset.
func word(line string, col int) string {
	at := len(line) - len(from16(line, col))
	start := strings.LastIndexFunc(line[:at], func(r rune) bool { return !identifier(r) }) + 1
	rest := line[at:]
	if end := strings.IndexFunc(rest, func(r rune) bool { return !identifier(r) }); end >= 0 {
		rest = rest[:end]
	}
	return line[start:at] + rest
}

// named are the symbols of a file a name means. Those inside functions only
// count when there is no other.
func named(path string, list []lsp.Symbol, names []string) []target {
	var out, locals []target
	for i, s := range list {
		full := qualified(list, i)
		if !matches(full, path, names) {
			continue
		}
		t := target{full, path, s.Selection.Start, s.Kind}
		if p := parent(list, i); p >= 0 && !holdsMembers(list[p].Kind) {
			locals = append(locals, t)
		} else {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return locals
	}
	return out
}

// matches compares a name with a symbol's from its end; what the symbol's
// types don't have may be its package (the folder) or module (the file).
func matches(full, path string, names []string) bool {
	parts := strings.Split(full, ".")
	for i := len(names) - 1; i >= 0; i-- {
		if len(parts) == 0 {
			base := filepath.Base(path)
			return i == 0 && (names[0] == filepath.Base(filepath.Dir(path)) || names[0] == strings.TrimSuffix(base, filepath.Ext(base)))
		}
		if parts[len(parts)-1] != names[i] {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	return true
}

// filesWith returns the folder's files with a text that a server can be asked
// about; those with a line that looks like its declaration come first. When
// there are none, err says why.
func (n *Nav) filesWith(ctx context.Context, text string, whole bool) (files []string, err error) {
	declares := regexp.MustCompile(`(?i)(\b(func|function|fn|def|class|interface|type|struct|enum|trait|const|let|var|export|static|async)\b.*|^\s*)` +
		regexp.QuoteMeta(text) + `\w*\s*[(<=:{\w]`)
	likely := map[string]bool{}
	_, err = search.Run(ctx, search.Options{
		Root: n.folder.Root, Query: text, WholeWord: whole, CaseSensitive: whole, MaxResults: maxNameMatches, NoLinks: true,
	}, func(batch []search.Match) {
		for _, m := range batch {
			path := filepath.Join(n.folder.Root, filepath.FromSlash(m.Path))
			if _, known := likely[path]; !known {
				if !lsp.Supported(path) {
					continue
				}
				files = append(files, path)
				likely[path] = false
			}
			if declares.MatchString(m.Text) {
				likely[path] = true
			}
		}
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no file of a language with a language server in this folder contains %s", text)
	}
	slices.SortFunc(files, func(a, b string) int {
		if likely[a] != likely[b] {
			if likely[a] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})
	answers := map[string]error{} // by language
	var refused error
	files = slices.DeleteFunc(files, func(path string) bool {
		language, _, _ := lsp.LanguageOf(path)
		why, asked := answers[language]
		if !asked {
			why = n.reader.CanAnswer(path)
			answers[language] = why
		}
		if why != nil && refused == nil {
			refused = why
		}
		return why != nil || !n.inside(path)
	})
	if len(files) == 0 && refused != nil {
		return nil, refused
	}
	return files, nil
}

// findName looks for the declarations of a name in the files that contain it.
func (n *Nav) findName(ctx context.Context, names []string) ([]target, error) {
	last := names[len(names)-1]
	files, err := n.filesWith(ctx, last, true)
	if err != nil {
		return nil, err
	}
	var out []target
	var firstErr error
	for _, path := range files[:min(len(files), maxNameFiles)] {
		list, err := n.symbols(ctx, path)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		out = append(out, named(path, list, names)...)
	}
	if len(files) > maxNameFiles { // the servers' index knows the rest
		found, _ := n.reader.FindSymbols(ctx, last)
		for _, s := range found {
			if !n.inside(s.Path) || !strings.HasSuffix(strings.TrimSuffix(s.Name, "()"), last) {
				continue
			}
			list, err := n.symbols(ctx, s.Path)
			if err != nil {
				continue
			}
			for _, t := range named(s.Path, list, names) {
				if !slices.Contains(out, t) {
					out = append(out, t)
				}
			}
		}
	}
	name := strings.Join(names, ".")
	switch {
	case len(out) > 0:
		return out, nil
	case firstErr != nil:
		return nil, firstErr
	case len(files) > maxNameFiles:
		return nil, fmt.Errorf("no declaration of %s found in the %d likeliest of the %d files that contain it: name the file too", name, maxNameFiles, len(files))
	}
	return nil, fmt.Errorf("no declaration of %s found in this folder; %d files contain %s", name, len(files), last)
}
