package codenav

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"flint/internal/lsp"
)

// Questions a Nav answers about one symbol (Symbols: about a file or a name).
const (
	Definition      = "definition"
	Usages          = "usages"
	Implementations = "implementations"
	Callers         = "callers"
	Calls           = "calls"
	Symbols         = "symbols"
)

// Queries lists the questions.
var Queries = []string{Definition, Usages, Implementations, Callers, Calls, Symbols}

// Bounds of an answer.
const (
	DefaultPlaces = 40
	MaxPlaces     = 200
)

// Place is a line of code in an answer.
type Place struct {
	Path string `json:"path"` // relative to the folder, with "/"
	Line int    `json:"line"` // 1-based
	// Name is the function around the line; of a declaration its own name and
	// of a call the function called.
	Name string `json:"name,omitempty"`
	Text string `json:"text,omitempty"`
	// Declared is where a called function is: path:line.
	Declared string `json:"declared,omitempty"`
	// More are further calls by the same function.
	More int `json:"more,omitempty"`
}

func (p Place) String() string {
	s := fmt.Sprintf("%s:%d", p.Path, p.Line)
	if p.Name != "" {
		s += "  " + p.Name
	}
	if p.Declared != "" {
		s += " (" + p.Declared + ")"
	}
	if p.Text != "" {
		s += "  " + p.Text
	}
	if p.More > 0 {
		s += fmt.Sprintf("  (+%d more)", p.More)
	}
	return s
}

// Answer is the answer to one question.
type Answer struct {
	Query string `json:"query"`
	// Symbol is what the question was about, as it was found.
	Symbol *Place  `json:"symbol,omitempty"`
	Places []Place `json:"places"`
	// Total counts what was found in the folder; more than Places when cut.
	Total int `json:"total"`
	// Outside counts what was found outside the folder, which is not shown.
	Outside int `json:"outside,omitempty"`
	// Partial: there may be more than Total.
	Partial bool `json:"partial,omitempty"`
}

// String is the answer as text, a line for each place.
func (a Answer) String() string {
	var b strings.Builder
	if a.Symbol != nil {
		b.WriteString(a.Symbol.String() + "\n")
	}
	switch {
	case a.Total == 0 && a.Outside > 0:
		fmt.Fprintf(&b, "%s: none in this folder, %d outside it (not shown)", a.Query, a.Outside)
	case a.Total == 0:
		fmt.Fprintf(&b, "%s: the language server knows none", a.Query)
	default:
		fmt.Fprintf(&b, "%s: %d", a.Query, a.Total)
		if a.Partial {
			b.WriteString(" or more")
		}
		if a.Outside > 0 {
			fmt.Fprintf(&b, ", and %d outside this folder (not shown)", a.Outside)
		}
	}
	for _, p := range a.Places {
		b.WriteString("\n" + p.String())
	}
	if n := a.Total - len(a.Places); n > 0 {
		fmt.Fprintf(&b, "\n… cut: %d more", n)
	}
	return b.String()
}

// Ask answers a question about a symbol, given as parse reads it; file
// narrows a name to a file. limit bounds the places (0: DefaultPlaces).
func (n *Nav) Ask(ctx context.Context, query, symbol, file string, limit int) (Answer, error) {
	a := Answer{Query: query, Places: []Place{}}
	if !slices.Contains(Queries, query) {
		return a, fmt.Errorf("query is one of %s", strings.Join(Queries, ", "))
	}
	if limit < 0 || limit > MaxPlaces {
		return a, fmt.Errorf("limit is between 1 and %d", MaxPlaces)
	}
	if limit == 0 {
		limit = DefaultPlaces
	}
	q, err := parse(symbol, file)
	if err != nil {
		return a, err
	}
	if q.file == "" && len(q.names) > 1 {
		if _, err := n.file(symbol); err == nil {
			q = question{file: symbol} // a file without a language server
		}
	}
	if query == Symbols {
		return n.askSymbols(ctx, a, q, symbol, limit)
	}
	if query == Definition && q.col == 0 {
		list, err := n.find(ctx, q)
		if err != nil {
			return a, err
		}
		a.Total = len(list)
		for _, t := range list[:min(len(list), limit)] {
			a.Places = append(a.Places, n.placeOf(t))
		}
		return a, nil
	}
	t, err := n.resolve(ctx, q, query == Callers || query == Calls)
	if err != nil {
		return a, err
	}
	at := n.placeOf(t)
	a.Symbol = &at
	if query == Callers || query == Calls {
		return n.askCalls(ctx, a, t, query == Calls, limit)
	}
	ask := map[string]func(context.Context, string, lsp.Position) ([]lsp.Location, error){
		Definition: n.reader.Definition, Usages: n.reader.References, Implementations: n.reader.Implementation,
	}[query]
	locs, err := ask(ctx, t.path, t.pos)
	if err != nil {
		return a, err
	}
	locs = slices.DeleteFunc(locs, func(l lsp.Location) bool {
		outside := !n.inside(l.Path)
		if outside {
			a.Outside++
		}
		return outside
	})
	sortLocations(locs)
	locs = slices.CompactFunc(locs, func(x, y lsp.Location) bool { // one line of the answer each
		return x.Path == y.Path && x.Range.Start.Line == y.Range.Start.Line
	})
	a.Total = len(locs)
	for _, l := range locs[:min(len(locs), limit)] {
		a.Places = append(a.Places, n.placeAt(ctx, l))
	}
	return a, ctx.Err()
}

func sortLocations(locs []lsp.Location) {
	slices.SortStableFunc(locs, func(x, y lsp.Location) int {
		if d := strings.Compare(x.Path, y.Path); d != 0 {
			return d
		}
		return x.Range.Start.Line - y.Range.Start.Line
	})
}

func (n *Nav) askCalls(ctx context.Context, a Answer, t target, outgoing bool, limit int) (Answer, error) {
	fns, err := n.functions(ctx, t)
	if err != nil {
		return a, err
	}
	seen := map[string]bool{}
	for _, fn := range fns {
		calls, total, err := n.reader.Calls(ctx, fn, outgoing)
		if err != nil {
			return a, err
		}
		a.Partial = a.Partial || total > len(calls)
		for _, c := range calls {
			if seen[id(c)] {
				continue
			}
			seen[id(c)] = true
			if !n.inside(c.Definition.Path) {
				a.Outside++
				continue
			}
			a.Total++
			if len(a.Places) >= limit {
				continue
			}
			step := n.step(ctx, c)
			p := Place{Path: step.Path, Line: step.Line, Name: step.Name}
			if len(c.Sites) > 0 && n.inside(c.Sites[0].Path) {
				site := c.Sites[0]
				p.Path, _ = n.rel(site.Path)
				p.Line = site.Range.Start.Line + 1
				p.Text = n.line(site.Path, p.Line-1)
				p.More = len(c.Sites) - 1
				if outgoing {
					p.Declared = fmt.Sprintf("%s:%d", step.Path, step.Line)
				}
			}
			a.Places = append(a.Places, p)
		}
	}
	return a, nil
}

// functions are what the call hierarchy says is at a symbol.
func (n *Nav) functions(ctx context.Context, t target) ([]lsp.Function, error) {
	fns, err := n.reader.FunctionsAt(ctx, t.path, t.pos)
	if err != nil {
		return nil, err
	}
	if len(fns) == 0 {
		return nil, fmt.Errorf("%s is not a function", t.name)
	}
	return fns, nil
}

// askSymbols lists a file's symbols, or the folder's with a name like the
// one asked for.
func (n *Nav) askSymbols(ctx context.Context, a Answer, q question, symbol string, limit int) (Answer, error) {
	if q.file != "" {
		path, err := n.file(q.file)
		if err != nil {
			return a, err
		}
		if err := n.reader.CanAnswer(path); err != nil {
			return a, err
		}
		list, err := n.symbols(ctx, path)
		if err != nil {
			return a, err
		}
		for i, s := range list {
			if p := parent(list, i); p >= 0 && !holdsMembers(list[p].Kind) {
				continue // a local variable
			}
			name := qualified(list, i)
			if len(q.names) > 0 && !strings.Contains(strings.ToLower(name), strings.ToLower(strings.Join(q.names, "."))) {
				continue
			}
			if a.Total++; len(a.Places) < limit {
				a.Places = append(a.Places, n.placeOf(target{name, path, s.Selection.Start, s.Kind}))
			}
		}
		return a, nil
	}
	name := q.names[len(q.names)-1]
	files, err := n.filesWith(ctx, name, false)
	if err != nil {
		return a, err
	}
	asked := map[string]bool{} // languages whose server runs now
	for _, path := range files {
		if language, _, _ := lsp.LanguageOf(path); !asked[language] {
			asked[language] = true
			if err := n.reader.Start(ctx, path); err != nil {
				return a, err
			}
		}
	}
	found, err := n.reader.FindSymbols(ctx, name)
	if err != nil {
		return a, err
	}
	for _, s := range found {
		if !strings.Contains(strings.ToLower(s.Name), strings.ToLower(name)) {
			continue // the servers also guess
		}
		rel, err := n.rel(s.Path)
		if err != nil {
			a.Outside++
			continue
		}
		a.Total++
		if len(a.Places) < limit {
			line := s.Range.Start.Line
			a.Places = append(a.Places, Place{Path: rel, Line: line + 1, Name: strings.TrimSuffix(s.Name, "()"), Text: n.line(s.Path, line)})
		}
	}
	a.Partial = len(found) >= 100 // the servers stop there
	return a, nil
}

// placeOf is the declaration of a symbol.
func (n *Nav) placeOf(t target) Place {
	rel, _ := n.rel(t.path)
	return Place{Path: rel, Line: t.pos.Line + 1, Name: t.name, Text: n.line(t.path, t.pos.Line)}
}

// placeAt is a line with the function around it. The location is inside the
// folder.
func (n *Nav) placeAt(ctx context.Context, l lsp.Location) Place {
	rel, _ := n.rel(l.Path)
	p := Place{Path: rel, Line: l.Range.Start.Line + 1, Text: n.line(l.Path, l.Range.Start.Line)}
	if list, err := n.symbols(ctx, l.Path); err == nil {
		if i := around(list, l.Range.Start); i >= 0 {
			p.Name = qualified(list, i)
		}
	}
	return p
}

// Explain is an error as the user or a model should read it.
func Explain(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "the language server didn't answer in time: it may still be loading the folder, try again in a minute"
	}
	return err.Error()
}
