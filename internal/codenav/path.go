package codenav

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"flint/internal/lsp"
)

// trailTime bounds the look for functions used as values after a search that
// found no chain.
const trailTime = 15 * time.Second

// Step is a function in a chain of calls.
type Step struct {
	Name string `json:"name"` // with its type: Manager.Open
	Kind int    `json:"kind"`
	Path string `json:"path"` // of the declaration, relative to the folder with "/"
	Line int    `json:"line"` // 1-based
	// EndLine is the last line of the function, Line when it isn't known.
	EndLine int `json:"endLine"`
	// Definition is the name in the declaration, for the editor.
	Definition lsp.Location `json:"definition"`
	// Site is where the step before calls it (nil for the first one, and
	// after an interface's method, which calls nothing).
	Site *lsp.Location `json:"site"`
	// More are further calls by the step before.
	More int `json:"more"`
	// MayCall: the step before is an interface's method or one that is
	// overridden; which code runs is decided when the program runs.
	MayCall bool `json:"mayCall"`
}

// Trail is a place where the calls end: a function that leads to the target
// is used as a value there, so nobody can say from the code who calls it.
type Trail struct {
	Function Step `json:"function"`
	// In is the function around Site, "" at file level.
	In     string       `json:"in"`
	Path   string       `json:"path"` // of Site, relative
	Site   lsp.Location `json:"site"`
	Called bool         `json:"called"` // called there, by code outside a function
	// Chain leads from the start to In, nil when the calls don't get there.
	Chain []Step `json:"chain"`
}

// Path is the answer to "how does From reach To?".
type Path struct {
	From   Step     `json:"from"`
	To     Step     `json:"to"`
	Chains [][]Step `json:"chains"` // shortest first; none when none was found
	Trails []Trail  `json:"trails"` // only without a chain
	// Ends are the functions from which To is known to be reached and which
	// nothing in the folder is known to call; only without a chain.
	Ends []Step `json:"ends"`
	// Notes say what the answer doesn't cover, in sentences.
	Notes     []string `json:"notes"`
	Functions int      `json:"functions"` // asked about
	Requests  int      `json:"requests"`
}

// End is one end of a call path: a symbol as Ask takes it, or a position of
// the editor.
type End struct {
	Symbol string
	File   string // narrows Symbol, or the file of Pos
	// Pos is in the function's name or, for the one called Symbol, where its
	// declaration starts: servers tell either in a symbol search.
	Pos *lsp.Position
}

func (n *Nav) end(ctx context.Context, e End) (target, error) {
	if e.Pos != nil {
		if err := n.reader.CanAnswer(e.File); err != nil {
			return target{}, err
		}
		if _, err := n.rel(e.File); err != nil {
			return target{}, err
		}
		t := target{name: "This", path: e.File, pos: *e.Pos}
		if e.Symbol != "" {
			list, err := n.symbols(ctx, e.File)
			if err != nil {
				return target{}, err
			}
			for i, s := range list {
				name := qualified(list, i)
				if s.Range.Start.Line <= t.pos.Line && !after(t.pos, s.Selection.Start) && (name == e.Symbol || strings.HasSuffix(name, "."+e.Symbol)) {
					t.pos = s.Selection.Start
					break
				}
			}
		}
		return t, nil
	}
	q, err := parse(e.Symbol, e.File)
	if err != nil {
		return target{}, err
	}
	return n.resolve(ctx, q, true)
}

// FindPath looks for the chains of calls from one function to another.
// report hears how many functions were asked about; it may be nil and is
// called from several goroutines.
func (n *Nav) FindPath(ctx context.Context, from, to End, limits Limits, report func(functions, requests int)) (Path, error) {
	out := Path{Chains: [][]Step{}, Trails: []Trail{}, Ends: []Step{}, Notes: []string{}}
	ends := [2][]lsp.Function{}
	for i, e := range []End{from, to} {
		t, err := n.end(ctx, e)
		if err == nil {
			ends[i], err = n.functions(ctx, t)
		}
		if err != nil {
			var many *Ambiguous
			if errors.As(err, &many) {
				return out, err
			}
			return out, fmt.Errorf("%s: %w", [2]string{"start", "target"}[i], err)
		}
	}
	out.From, out.To = n.step(ctx, ends[0][0]), n.step(ctx, ends[1][0])
	if id(ends[0][0]) == id(ends[1][0]) {
		return out, fmt.Errorf("both ends are %s", out.From.Name)
	}
	if a, b := language(ends[0][0]), language(ends[1][0]); a != b {
		return out, fmt.Errorf("%s and %s are in different languages: no language server follows calls from one into the other", out.From.Name, out.To.Name)
	}
	s := newFinder(live{n}, limits, report)
	chains, err := s.run(ctx, ends[0], ends[1])
	if err != nil {
		return out, err
	}
	for _, c := range chains {
		out.Chains = append(out.Chains, n.steps(ctx, s, c))
	}
	if len(chains) == 0 {
		looking, cancel := context.WithTimeout(ctx, trailTime)
		for _, t := range s.trails(looking) {
			trail := Trail{Function: n.step(ctx, s.nodes[t.of].fn), In: t.use.inName, Site: t.use.site, Called: t.use.called}
			trail.Path, _ = n.rel(t.use.site.Path)
			if t.chain != nil {
				trail.Chain = n.steps(ctx, s, t.chain)
			}
			out.Trails = append(out.Trails, trail)
		}
		cancel()
		for _, at := range s.ends() {
			out.Ends = append(out.Ends, n.step(ctx, s.nodes[at].fn))
		}
	}
	out.Functions, out.Requests = s.functions, int(s.requests.Load())
	out.Notes = notes(out, s, ends[1])
	return out, ctx.Err()
}

func language(fn lsp.Function) string {
	l, _, _ := lsp.LanguageOf(fn.Definition.Path)
	return l
}

// notes say why a search found nothing, or what else an answer leaves out.
func notes(p Path, s *finder, targets []lsp.Function) []string {
	out := []string{}
	add := func(format string, args ...any) { out = append(out, fmt.Sprintf(format, args...)) }
	switch s.stopped {
	case StoppedFunctions:
		add("The search stopped at its limit of %d functions.", s.limits.Functions)
	case StoppedRequests:
		add("The search stopped at its limit of %d requests to the language server.", s.limits.Requests)
	case StoppedTime:
		add("The search stopped after %d seconds.", int(s.limits.Time.Seconds()))
	}
	if s.failed > 0 {
		add("The language server gave no answer about %d functions.", s.failed)
	}
	if len(p.Chains) > 0 {
		return out
	}
	callers := false
	for _, n := range s.nodes {
		for _, t := range targets {
			callers = callers || n.link(id(t)) != nil
		}
	}
	if !callers && s.stopped == "" {
		add("The language server knows no call of %s in this folder.", p.To.Name)
	}
	add("This doesn't mean there is no way: calls of function values, by reflection, through generated code or through code outside the folder can't be followed.")
	return out
}

func (n *Nav) steps(ctx context.Context, s *finder, c chain) []Step {
	var out []Step
	for i, at := range c {
		step := n.step(ctx, s.nodes[at].fn)
		if i > 0 {
			l := s.nodes[c[i-1]].link(at)
			step.MayCall = l.may
			if len(l.sites) > 0 && n.inside(l.sites[0].Path) {
				site := l.sites[0]
				site.Preview = n.line(site.Path, site.Range.Start.Line)
				step.Site, step.More = &site, len(l.sites)-1
			}
		}
		out = append(out, step)
	}
	return out
}

// step describes a function; of one outside the folder only what the server
// calls it.
func (n *Nav) step(ctx context.Context, fn lsp.Function) Step {
	def := fn.Definition
	s := Step{Name: strings.TrimSuffix(receiver.ReplaceAllString(fn.Name, "$1."), "()"), Kind: fn.Kind, Path: filepath.Base(def.Path), Line: def.Range.Start.Line + 1, EndLine: def.Range.Start.Line + 1, Definition: def}
	rel, err := n.rel(def.Path)
	if err != nil {
		return s
	}
	s.Path = rel
	s.Definition.Preview = n.line(def.Path, def.Range.Start.Line)
	if list, err := n.symbols(ctx, def.Path); err == nil {
		if i := declared(list, def.Range.Start); i >= 0 {
			s.Name, s.EndLine = qualified(list, i), list[i].Range.End.Line+1
		}
	}
	return s
}

// String is the path as text.
func (p Path) String() string {
	var b strings.Builder
	// Steps a chain shares with the one before are not repeated.
	write := func(before, steps []Step) {
		same := 0
		for same < len(before) && same < len(steps) && before[same].Definition == steps[same].Definition {
			same++
		}
		for i, s := range steps {
			if i < same {
				continue
			}
			b.WriteString("\n" + strings.Repeat("  ", i))
			if same > 0 && i == same {
				b.WriteString("or ")
			}
			switch {
			case i == 0:
				fmt.Fprintf(&b, "%s  %s:%d", s.Name, s.Path, s.Line)
			case s.MayCall:
				fmt.Fprintf(&b, "→ may call %s  %s:%d", s.Name, s.Path, s.Line)
			default:
				fmt.Fprintf(&b, "→ %s (%s:%d)", s.Name, s.Path, s.Line)
			}
			if s.Site != nil {
				fmt.Fprintf(&b, "  called at %s:%d  %s", steps[i-1].Path, s.Site.Range.Start.Line+1, s.Site.Preview)
			}
		}
	}
	if len(p.Chains) == 0 {
		fmt.Fprintf(&b, "No chain of calls found from %s to %s (%d functions looked at).", p.From.Name, p.To.Name, p.Functions)
	} else {
		fmt.Fprintf(&b, "%s reaches %s:", p.From.Name, p.To.Name)
	}
	for i, c := range p.Chains {
		var before []Step
		if i > 0 {
			before = p.Chains[i-1]
		}
		write(before, c)
	}
	for _, t := range p.Trails {
		fmt.Fprintf(&b, "\n%s:%d  %s", t.Path, t.Site.Range.Start.Line+1, t.Sentence())
		fmt.Fprintf(&b, "\n  %s", t.Site.Preview)
		if t.Chain != nil {
			fmt.Fprintf(&b, "\nThe calls from %s get as far as %s:", p.From.Name, t.In)
			write(nil, t.Chain)
		}
	}
	if len(p.Ends) > 0 {
		fmt.Fprintf(&b, "\n%s is known to be reached from these, which nothing in the folder is known to call:", p.To.Name)
		for _, s := range p.Ends {
			fmt.Fprintf(&b, "\n  %s  %s:%d", s.Name, s.Path, s.Line)
		}
	}
	for _, note := range p.Notes {
		b.WriteString("\n" + note)
	}
	return b.String()
}

// Sentence says what a trail is.
func (t Trail) Sentence() string {
	in := t.In
	if in == "" {
		in = "file-level code"
	}
	if t.Called {
		return fmt.Sprintf("%s is called in %s, which no call leads to.", t.Function.Name, in)
	}
	return fmt.Sprintf("%s is used as a value in %s; who calls it from there can't be told.", t.Function.Name, in)
}
