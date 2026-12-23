package codenav

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/lsp"
)

// fakeGraph is a graph by function name; a name's position is its index.
type fakeGraph struct {
	out     map[string][]string // caller → callees
	impl    map[string][]string // interface's method → methods
	through map[string]string   // "caller>method" the server reports although the call is of this interface's method
	values  map[string]string   // function → where it is used as a value
	outside []string
	fails   []string
	delay   time.Duration

	mu    sync.Mutex
	asked map[string]int
}

func fake(name string) lsp.Function {
	return lsp.Function{CallItem: lsp.CallItem{Name: name, Definition: lsp.Location{Path: name}}}
}

func siteOf(callee string) lsp.Location {
	return lsp.Location{Path: "f", Range: lsp.Range{Start: lsp.Position{Line: len(callee), Character: int(callee[0])}}}
}

func (g *fakeGraph) ask(ctx context.Context, key, name string) error {
	g.mu.Lock()
	if g.asked == nil {
		g.asked = map[string]int{}
	}
	g.asked[key+name]++
	g.mu.Unlock()
	if slices.Contains(g.fails, name) {
		return errors.New("no answer")
	}
	select {
	case <-ctx.Done():
	case <-time.After(g.delay):
	}
	return ctx.Err()
}

func (g *fakeGraph) calls(ctx context.Context, fn lsp.Function, outgoing bool) ([]lsp.Function, error) {
	if err := g.ask(ctx, fmt.Sprint("calls ", outgoing, " "), fn.Name); err != nil {
		return nil, err
	}
	var out []lsp.Function
	add := func(name string, site lsp.Location) {
		f := fake(name)
		f.Sites = []lsp.Location{site}
		out = append(out, f)
	}
	if outgoing {
		for _, to := range g.out[fn.Name] {
			add(to, siteOf(to))
		}
		return out, nil
	}
	for from, list := range g.out {
		for _, to := range list {
			if to == fn.Name || g.through[from+">"+fn.Name] == to {
				add(from, siteOf(to))
			}
		}
	}
	slices.SortFunc(out, func(a, b lsp.Function) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

func (g *fakeGraph) implementations(_ context.Context, fn lsp.Function) ([]lsp.Function, error) {
	var out []lsp.Function
	for _, name := range g.impl[fn.Name] {
		out = append(out, fake(name))
	}
	return out, nil
}

func (g *fakeGraph) uses(_ context.Context, fn lsp.Function, _ []lsp.Location) ([]use, error) {
	if in, ok := g.values[fn.Name]; ok {
		return []use{{in: id(fake(in)), inName: in}}, nil
	}
	return nil, nil
}

func (g *fakeGraph) follow(fn lsp.Function) bool { return !slices.Contains(g.outside, fn.Name) }

func render(s *finder, chains []chain) []string {
	out := []string{}
	for _, c := range chains {
		text := ""
		for i, at := range c {
			if i > 0 {
				text += " > "
				if s.nodes[c[i-1]].link(at).may {
					text += "?"
				}
			}
			text += s.nodes[at].fn.Name
		}
		out = append(out, text)
	}
	return out
}

func TestFinder(t *testing.T) {
	small := Limits{Functions: 100, Requests: 200, Time: time.Minute, Chains: 3}
	wide := map[string][]string{"a": {"hub"}, "z1": {"z"}, "last": {"z1"}}
	for i := range 90 {
		wide["hub"] = append(wide["hub"], fmt.Sprint("leaf", i))
	}
	wide["leaf50"] = []string{"last"}
	for _, tt := range []struct {
		name     string
		g        *fakeGraph
		from, to string
		limits   Limits
		want     []string
		stopped  string
	}{
		{name: "direct", g: &fakeGraph{out: map[string][]string{"a": {"b"}}}, from: "a", to: "b", want: []string{"a > b"}},
		{name: "shortest first", g: &fakeGraph{out: map[string][]string{"a": {"b", "c"}, "b": {"z"}, "c": {"b", "d"}, "d": {"z"}}}, from: "a", to: "z",
			want: []string{"a > b > z", "a > c > b > z", "a > c > d > z"}},
		{name: "at most three", g: &fakeGraph{out: map[string][]string{"a": {"b", "c", "d", "e"}, "b": {"z"}, "c": {"z"}, "d": {"z"}, "e": {"z"}}}, from: "a", to: "z",
			want: []string{"a > b > z", "a > c > z", "a > d > z"}},
		{name: "a loop", g: &fakeGraph{out: map[string][]string{"a": {"b", "a"}, "b": {"a", "c"}, "c": {"b", "z"}}}, from: "a", to: "z", want: []string{"a > b > c > z"}},
		{name: "the other direction is no path", g: &fakeGraph{out: map[string][]string{"a": {"b"}}}, from: "b", to: "a", want: []string{}},
		{name: "through an interface", g: &fakeGraph{out: map[string][]string{"a": {"I.m"}, "T.m": {"z"}, "U.m": {"y"}}, impl: map[string][]string{"I.m": {"T.m", "U.m"}}}, from: "a", to: "z",
			want: []string{"a > I.m > ?T.m > z"}},
		{name: "a caller through an interface", g: &fakeGraph{out: map[string][]string{"a": {"b"}, "b": {"c"}, "c": {"I.m"}}, impl: map[string][]string{"I.m": {"T.m"}}, through: map[string]string{"c>T.m": "I.m"}},
			from: "a", to: "T.m", want: []string{"a > b > c > I.m > ?T.m"}},
		{name: "from the narrow end", g: &fakeGraph{out: wide}, from: "a", to: "z", limits: Limits{Functions: 12, Requests: 50, Time: time.Minute, Chains: 3},
			want: []string{"a > hub > leaf50 > last > z1 > z"}},
		{name: "not through other code", g: &fakeGraph{out: map[string][]string{"a": {"lib"}, "lib": {"b"}, "b": {"z"}}, outside: []string{"lib"}}, from: "a", to: "z", want: []string{}},
		{name: "a function without an answer, known by its callers", g: &fakeGraph{out: map[string][]string{"a": {"b", "c"}, "b": {"d"}, "c": {"d"}, "d": {"e"}, "e": {"z"}}, fails: []string{"b"}}, from: "a", to: "z",
			want: []string{"a > b > d > e > z", "a > c > d > e > z"}},
		{name: "function limit", g: &fakeGraph{out: map[string][]string{"a": {"b"}, "b": {"c"}, "c": {"d"}, "d": {"e"}, "e": {"f"}, "f": {"g"}, "g": {"z"}}}, from: "a", to: "z",
			limits: Limits{Functions: 3, Requests: 50, Time: time.Minute, Chains: 1}, want: []string{}, stopped: StoppedFunctions},
		{name: "request limit", g: &fakeGraph{out: map[string][]string{"a": {"b"}, "b": {"c"}, "c": {"d"}, "d": {"e"}, "e": {"f"}, "f": {"g"}, "g": {"z"}}}, from: "a", to: "z",
			limits: Limits{Functions: 50, Requests: 3, Time: time.Minute, Chains: 1}, want: []string{}, stopped: StoppedRequests},
		{name: "time limit", g: &fakeGraph{out: map[string][]string{"a": {"b"}, "b": {"c"}, "c": {"z"}}, delay: time.Hour}, from: "a", to: "z",
			limits: Limits{Functions: 50, Requests: 50, Time: 20 * time.Millisecond, Chains: 1}, want: []string{}, stopped: StoppedTime},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.limits == (Limits{}) {
				tt.limits = small
			}
			s := newFinder(tt.g, tt.limits, nil)
			chains, err := s.run(t.Context(), []lsp.Function{fake(tt.from)}, []lsp.Function{fake(tt.to)})
			if err != nil {
				t.Fatal(err)
			}
			if got := render(s, chains); !slices.Equal(got, tt.want) {
				t.Errorf("chains\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
			if s.stopped != tt.stopped {
				t.Errorf("stopped = %q, want %q", s.stopped, tt.stopped)
			}
			for key, n := range tt.g.asked {
				if n > 1 {
					t.Errorf("asked %d times: %s", n, key)
				}
			}
		})
	}
}

func TestFinderIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	g := &fakeGraph{out: map[string][]string{"a": {"b"}, "b": {"c"}, "c": {"z"}}, delay: time.Hour}
	s := newFinder(g, DefaultLimits, nil)
	time.AfterFunc(10*time.Millisecond, cancel)
	if _, err := s.run(ctx, []lsp.Function{fake("a")}, []lsp.Function{fake("z")}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// Without a chain the finder says where the calls end.
func TestFinderTrails(t *testing.T) {
	g := &fakeGraph{
		out:    map[string][]string{"a": {"setup"}, "handler": {"z"}, "a_test": {"handler"}, "other": {"z"}},
		values: map[string]string{"handler": "setup", "z": "table"},
	}
	s := newFinder(g, DefaultLimits, nil)
	chains, err := s.run(t.Context(), []lsp.Function{fake("a")}, []lsp.Function{fake("z")})
	if err != nil || len(chains) != 0 {
		t.Fatalf("chains = %v, %v", chains, err)
	}
	trails := s.trails(t.Context())
	if len(trails) != 2 || trails[0].use.inName != "setup" || trails[1].use.inName != "table" || trails[1].chain != nil {
		t.Fatalf("trails = %+v", trails)
	}
	if got := render(s, []chain{trails[0].chain}); got[0] != "a > setup" {
		t.Errorf("trail = %v", got)
	}
	var ends []string
	for _, e := range s.ends() {
		ends = append(ends, s.nodes[e].fn.Name)
	}
	if !slices.Equal(ends, []string{"a_test", "other"}) {
		t.Errorf("ends = %v", ends)
	}
}
