package codenav

import (
	"context"
	"regexp"
	"strings"
	"sync"

	"flint/internal/lsp"
)

// Kinds of symbols in the protocol.
const (
	kindFile        = 1
	kindModule      = 2
	kindNamespace   = 3
	kindPackage     = 4
	kindClass       = 5
	kindMethod      = 6
	kindConstructor = 9
	kindInterface   = 11
	kindFunction    = 12
	kindEnum        = 10
	kindObject      = 19
	kindStruct      = 23
)

func callable(kind int) bool {
	return kind == kindFunction || kind == kindMethod || kind == kindConstructor
}

// holdsMembers reports whether a kind declares its members for others, unlike
// a function or a variable with something in its value.
func holdsMembers(kind int) bool {
	switch kind {
	case kindFile, kindModule, kindNamespace, kindPackage, kindClass, kindEnum, kindInterface, kindObject, kindStruct:
		return true
	}
	return false
}

// outline is a file's symbols, asked for once.
type outline struct {
	once sync.Once
	list []lsp.Symbol
	err  error
}

// symbols returns the outline of path.
func (n *Nav) symbols(ctx context.Context, path string) ([]lsp.Symbol, error) {
	n.mu.Lock()
	o := n.outlines[path]
	if o == nil {
		o = &outline{}
		n.outlines[path] = o
	}
	n.mu.Unlock()
	o.once.Do(func() { o.list, o.err = n.reader.Symbols(ctx, path) })
	return o.list, o.err
}

func contains(r lsp.Range, p lsp.Position) bool {
	return !after(r.Start, p) && !after(p, r.End)
}

func after(a, b lsp.Position) bool {
	return a.Line > b.Line || a.Line == b.Line && a.Character > b.Character
}

// parent is the index of the symbol that holds list[i], -1 for none.
func parent(list []lsp.Symbol, i int) int {
	for j := i - 1; j >= 0; j-- {
		if list[j].Depth < list[i].Depth {
			return j
		}
	}
	return -1
}

// declared is the index of the symbol whose name is at pos, -1 for none.
func declared(list []lsp.Symbol, pos lsp.Position) int {
	for i, s := range list {
		if s.Selection.Start == pos {
			return i
		}
	}
	return -1
}

// around is the index of the innermost function around pos, else of the
// innermost declaration, -1 at file level.
func around(list []lsp.Symbol, pos lsp.Position) int {
	fn, any := -1, -1
	for i, s := range list {
		if contains(s.Range, pos) {
			any = i
			if callable(s.Kind) {
				fn = i
			}
		}
	}
	if fn >= 0 {
		return fn
	}
	// const f = () => …: not the variable inside it.
	for any >= 0 {
		p := parent(list, any)
		if p < 0 || holdsMembers(list[p].Kind) {
			break
		}
		any = p
	}
	return any
}

// receiver is gopls's "(*Manager).Open".
var receiver = regexp.MustCompile(`^\(\*?([^)]*)\)\.`)

// qualified is a symbol's name with the type it belongs to: Manager.Open.
func qualified(list []lsp.Symbol, i int) string {
	name := strings.TrimSuffix(receiver.ReplaceAllString(list[i].Name, "$1."), "()")
	if p := parent(list, i); p >= 0 {
		return qualified(list, p) + "." + name
	}
	return name
}

// live is the graph of the language server's answers.
type live struct{ n *Nav }

func (l live) follow(fn lsp.Function) bool { return l.n.inside(fn.Definition.Path) }

func (l live) calls(ctx context.Context, fn lsp.Function, outgoing bool) ([]lsp.Function, error) {
	fns, _, err := l.n.reader.Calls(ctx, fn, outgoing)
	return fns, err
}

func (l live) implementations(ctx context.Context, fn lsp.Function) ([]lsp.Function, error) {
	path, pos := fn.Definition.Path, fn.Definition.Range.Start
	if !l.n.inside(path) {
		return nil, nil
	}
	list, err := l.n.symbols(ctx, path)
	if err != nil {
		return nil, ctx.Err() // no outline: the calls alone
	}
	// Only a call of an interface's or a class's method may run another one.
	// gopls answers for a concrete method with the interfaces' instead.
	i := declared(list, pos)
	if i < 0 || !callable(list[i].Kind) || list[i].Kind == kindConstructor {
		return nil, nil
	}
	p := parent(list, i)
	if p < 0 || list[p].Kind != kindInterface && list[p].Kind != kindClass {
		return nil, nil
	}
	locs, err := l.n.reader.Implementation(ctx, path, pos)
	if err != nil {
		return nil, ctx.Err() // the server offers none
	}
	var out []lsp.Function
	for _, loc := range locs {
		if len(out) == maxImplementations || idAt(loc.Path, loc.Range.Start) == id(fn) || !l.n.inside(loc.Path) {
			continue
		}
		// Another interface with the method: its types have both.
		if in, err := l.n.symbols(ctx, loc.Path); err == nil {
			if i := declared(in, loc.Range.Start); i >= 0 {
				if p := parent(in, i); p >= 0 && in[p].Kind == kindInterface {
					continue
				}
			}
		}
		fns, err := l.n.reader.FunctionsAt(ctx, loc.Path, loc.Range.Start)
		if err != nil && ctx.Err() != nil {
			return nil, err
		}
		for _, f := range fns {
			if id(f) != id(fn) {
				out = append(out, f)
			}
		}
	}
	return out, nil
}

func (l live) uses(ctx context.Context, fn lsp.Function, calls []lsp.Location) ([]use, error) {
	refs, err := l.n.reader.References(ctx, fn.Definition.Path, fn.Definition.Range.Start)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{id(fn): true}
	for _, c := range calls {
		// A server gives the whole callee (store.save) or only its name.
		known[idAt(c.Path, c.Range.Start)], known[idAt(c.Path, c.Range.End)] = true, true
	}
	var out []use
	for _, ref := range refs {
		if known[idAt(ref.Path, ref.Range.Start)] || known[idAt(ref.Path, ref.Range.End)] || !l.n.inside(ref.Path) || len(out) == 50 {
			continue
		}
		lines := l.n.reader.Lines(ref.Path)
		list, err := l.n.symbols(ctx, ref.Path)
		if err != nil || declared(list, ref.Range.Start) >= 0 || isImport(lines, ref.Range.Start.Line) {
			continue
		}
		ref.Preview = l.n.line(ref.Path, ref.Range.Start.Line)
		u := use{site: ref, called: calledAt(lines, ref.Range.End)}
		if i := around(list, ref.Range.Start); i >= 0 {
			u.in, u.inName = idAt(ref.Path, list[i].Selection.Start), qualified(list, i)
		}
		out = append(out, u)
	}
	return out, nil
}

// calledAt reports whether a call's parenthesis follows pos.
func calledAt(lines []string, pos lsp.Position) bool {
	if pos.Line >= len(lines) {
		return false
	}
	rest := strings.TrimLeft(from16(lines[pos.Line], pos.Character), " ")
	return strings.HasPrefix(rest, "(")
}

// importWord starts a statement that only brings names in or passes them on.
var importWord = regexp.MustCompile(`^\s*(import|from|use|export\s*\{)`)

// isImport reports whether line i belongs to such a statement, which may run
// over several lines.
func isImport(lines []string, i int) bool {
	for j := i; j >= 0 && j < len(lines) && i-j < 50; j-- {
		if importWord.MatchString(lines[j]) {
			open := strings.Count(lines[j], "{") + strings.Count(lines[j], "(") - strings.Count(lines[j], "}") - strings.Count(lines[j], ")")
			return j == i || open > 0
		}
		if j < i && strings.ContainsAny(lines[j], ";})=") {
			return false
		}
	}
	return false
}
