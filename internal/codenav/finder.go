package codenav

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"flint/internal/lsp"
)

// Limits bound one search for a call path.
type Limits struct {
	Functions int           // whose calls or callers are asked for
	Requests  int           // to the language server
	Time      time.Duration // of the whole search
	Chains    int           // in the answer
}

// DefaultLimits keep a search of a large project under a minute, with
// answers of the first levels long before.
var DefaultLimits = Limits{Functions: 2000, Requests: 5000, Time: 45 * time.Second, Chains: 3}

const (
	searchWorkers = 4 // requests at a time
	// maxImplementations of one method are followed.
	maxImplementations = 50
	// maxChainWork bounds the partial chains looked at to list the shortest.
	maxChainWork = 20000
	// Bounds on the search for functions used as values (finder.trails).
	maxTrailFunctions = 25
	maxTrails         = 5
	maxEnds           = 6
	// maxLastLevel functions are asked about after a chain is known.
	maxLastLevel = 50
)

// Why a search ended early.
const (
	StoppedFunctions = "functions"
	StoppedRequests  = "requests"
	StoppedTime      = "time"
)

// graph is what the search asks; the language server's answers in live.go.
type graph interface {
	// calls are the functions fn calls (outgoing) or that call it.
	calls(ctx context.Context, fn lsp.Function, outgoing bool) ([]lsp.Function, error)
	// implementations are the methods a call of fn may run instead of it: what
	// implements an interface's method or overrides a class's.
	implementations(ctx context.Context, fn lsp.Function) ([]lsp.Function, error)
	// uses are the places that name fn without calling it.
	uses(ctx context.Context, fn lsp.Function, calls []lsp.Location) ([]use, error)
	// follow reports whether a chain may go through a function: not through
	// the standard library and dependencies.
	follow(fn lsp.Function) bool
}

// use is a place a function is named at without a call the server knows.
type use struct {
	in     string // id of the function around it, "" at file level
	inName string
	site   lsp.Location
	called bool // it reads like a call (at file level, where nothing calls)
}

// link is a known call: from the node that has it to the node to.
type link struct {
	to    string
	sites []lsp.Location
	may   bool // through an interface or an override
	seen  bool // the caller's own calls list it: it is the very function called
}

type node struct {
	fn     lsp.Function
	links  []link
	from   int // calls from the start, -1 when not reached
	before int // calls to the target, -1 when it is not known to reach it
	asked  bool
}

func (n *node) link(to string) *link {
	for i := range n.links {
		if n.links[i].to == to {
			return &n.links[i]
		}
	}
	return nil
}

func id(fn lsp.Function) string { return idAt(fn.Definition.Path, fn.Definition.Range.Start) }

func idAt(path string, pos lsp.Position) string {
	return fmt.Sprintf("%s:%d:%d", path, pos.Line, pos.Character)
}

// finder looks for chains of calls from the start functions to the target
// functions, from both ends, a level at a time. The end with fewer functions
// to ask about goes next, so a target nobody but two functions call is found
// although the start reaches thousands.
type finder struct {
	g      graph
	limits Limits
	report func(functions, requests int)

	mu        sync.Mutex
	nodes     map[string]*node
	starts    []string
	targets   []string
	functions int
	failed    int
	stopped   string
	requests  atomic.Int64
}

func newFinder(g graph, limits Limits, report func(functions, requests int)) *finder {
	if report == nil {
		report = func(int, int) {}
	}
	return &finder{g: g, limits: limits, report: report, nodes: map[string]*node{}}
}

func (s *finder) node(fn lsp.Function) *node {
	n := s.nodes[id(fn)]
	if n == nil {
		n = &node{fn: fn, from: -1, before: -1}
		s.nodes[id(fn)] = n
	}
	return n
}

// chain is a path through the nodes, by id.
type chain []string

// run returns the shortest chains, none when it found none; s.stopped says
// whether it looked everywhere. An error is the context's or that of the ends
// themselves.
func (s *finder) run(ctx context.Context, starts, targets []lsp.Function) ([]chain, error) {
	for _, fn := range starts {
		s.node(fn).from = 0
		s.starts = append(s.starts, id(fn))
	}
	for _, fn := range targets {
		s.node(fn).before = 0
		s.targets = append(s.targets, id(fn))
	}
	searching, cancel := context.WithTimeout(ctx, s.limits.Time)
	defer cancel()
	forward, backward := s.starts, s.targets
	for more := true; more && (len(forward) > 0 || len(backward) > 0) && s.stopped == ""; {
		outgoing := len(backward) == 0 || len(forward) > 0 && len(forward) < len(backward)
		next := &backward
		if outgoing {
			next = &forward
		}
		if s.met() {
			// One more level shows other ways, when that is cheap.
			if len(*next) > maxLastLevel || len(s.shortest(s.starts, s.targets, s.limits.Chains)) == s.limits.Chains {
				break
			}
			more = false
		}
		found, err := s.level(searching, *next, outgoing)
		if err != nil {
			return nil, err
		}
		*next = found
	}
	if !s.met() {
		return nil, nil
	}
	chains := s.shortest(s.starts, s.targets, 4*s.limits.Chains)
	for i := range chains {
		chains[i] = s.exact(ctx, chains[i])
	}
	slices.SortStableFunc(chains, func(a, b chain) int { return len(a) - len(b) })
	var out []chain
	for _, c := range chains {
		same := func(o chain) bool { return slices.Equal(o, c) }
		if !slices.ContainsFunc(out, same) && len(out) < s.limits.Chains {
			out = append(out, c)
		}
	}
	return out, nil
}

func (s *finder) met() bool {
	for _, n := range s.nodes {
		if n.from >= 0 && n.before >= 0 {
			return true
		}
	}
	return false
}

// spend counts a request; false when none is left.
func (s *finder) spend() bool { return s.requests.Add(1) <= int64(s.limits.Requests) }

type answer struct {
	calls, impls []lsp.Function
	done         bool
	err          error
	skipped      string // the limit that was reached before it was asked
}

// level asks about the functions of one distance and returns the ones it
// found for the first time.
func (s *finder) level(ctx context.Context, ids []string, outgoing bool) ([]string, error) {
	answers := make([]answer, len(ids))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(searchWorkers, len(ids)) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(ids) || ctx.Err() != nil {
					return
				}
				answers[i] = s.ask(ctx, s.nodes[ids[i]].fn, outgoing)
			}
		})
	}
	wg.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		s.stopped = StoppedTime // what came back in time still counts
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var found []string
	for i, a := range answers {
		n := s.nodes[ids[i]]
		switch {
		case !a.done || a.err != nil && ctx.Err() != nil:
			continue // the time was up
		case a.skipped != "":
			s.stopped = a.skipped
			continue
		case a.err != nil:
			first := n.from == 0 || n.before == 0
			if first && len(ids) == 1 && s.stopped == "" {
				return nil, a.err
			}
			s.failed++
			continue
		}
		if outgoing {
			n.asked = true
			for _, fn := range a.calls {
				found = s.reach(found, n, fn, link{sites: fn.Sites, seen: true})
			}
			for _, fn := range a.impls {
				found = s.reach(found, n, fn, link{may: true, seen: true})
			}
			continue
		}
		for _, fn := range a.calls {
			if !s.g.follow(fn) {
				continue
			}
			caller := s.node(fn)
			if caller.link(ids[i]) == nil {
				caller.links = append(caller.links, link{to: ids[i], sites: fn.Sites})
			}
			if caller.before < 0 {
				caller.before = n.before + 1
				found = append(found, id(fn))
			}
		}
	}
	return found, nil
}

// reach records that n calls fn.
func (s *finder) reach(found []string, n *node, fn lsp.Function, l link) []string {
	if !s.g.follow(fn) {
		return found
	}
	callee := s.node(fn)
	l.to = id(fn)
	if known := n.link(l.to); known != nil {
		*known = l
	} else {
		n.links = append(n.links, l)
	}
	if callee.from < 0 && n.from >= 0 {
		callee.from = n.from + 1
		found = append(found, l.to)
	}
	return found
}

func (s *finder) ask(ctx context.Context, fn lsp.Function, outgoing bool) answer {
	s.mu.Lock()
	if s.functions >= s.limits.Functions {
		s.mu.Unlock()
		return answer{done: true, skipped: StoppedFunctions}
	}
	s.functions++
	n := s.functions
	s.mu.Unlock()
	if !s.spend() {
		return answer{done: true, skipped: StoppedRequests}
	}
	a := answer{done: true}
	if a.calls, a.err = s.g.calls(ctx, fn, outgoing); a.err == nil && outgoing {
		a.impls, a.err = s.g.implementations(ctx, fn)
	}
	s.report(n, int(s.requests.Load()))
	return a
}

// exact makes a chain say what the code says. A caller found from the target
// may call it through an interface, which the server doesn't tell: the
// caller's own calls then name the interface's method at that place, and the
// chain goes through it.
func (s *finder) exact(ctx context.Context, c chain) chain {
	out := chain{c[0]}
	for i := 1; i < len(c); i++ {
		caller := s.nodes[c[i-1]]
		l := caller.link(c[i])
		if !l.seen && !caller.asked && s.spend() {
			if fns, err := s.g.calls(ctx, caller.fn, true); err == nil {
				caller.asked = true
				for _, fn := range fns {
					s.reach(nil, caller, fn, link{sites: fn.Sites, seen: true})
				}
			}
		}
		if l = caller.link(c[i]); !l.seen {
			if via := throughOther(caller, l); via != "" {
				out = append(out, via)
				through := s.nodes[via]
				if through.link(c[i]) == nil {
					through.links = append(through.links, link{to: c[i], may: true, seen: true})
				}
			}
		}
		out = append(out, c[i])
	}
	return out
}

// throughOther is the function the caller calls at the place of l, when that
// is not the one l leads to.
func throughOther(caller *node, l *link) string {
	for _, other := range caller.links {
		if other.to == l.to || !other.seen || other.may {
			continue
		}
		for _, site := range other.sites {
			// One question gives the whole callee (store.save), the other its name.
			if slices.ContainsFunc(l.sites, func(x lsp.Location) bool {
				return x.Range.Start == site.Range.Start || x.Range.End == site.Range.End
			}) {
				return other.to
			}
		}
	}
	return ""
}

// shortest lists up to count chains through the known calls, shortest first,
// none of which goes through a function twice.
func (s *finder) shortest(starts, targets []string, count int) []chain {
	callers := map[string][]string{}
	for from, n := range s.nodes {
		for _, l := range n.links {
			callers[l.to] = append(callers[l.to], from)
		}
	}
	left := map[string]int{} // calls to a target
	queue := slices.Clone(targets)
	for _, t := range targets {
		left[t] = 0
	}
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, from := range callers[at] {
			if _, known := left[from]; !known {
				left[from] = left[at] + 1
				queue = append(queue, from)
			}
		}
	}
	open := &partials{}
	push := func(c chain) {
		if rest, ok := left[c[len(c)-1]]; ok {
			open.order++
			heap.Push(open, partial{c, len(c) + rest, open.order})
		}
	}
	for _, start := range starts {
		push(chain{start})
	}
	var out []chain
	for work := 0; open.Len() > 0 && len(out) < count && work < maxChainWork; work++ {
		c := heap.Pop(open).(partial).chain
		last := c[len(c)-1]
		if left[last] == 0 {
			out = append(out, c)
			continue
		}
		for _, l := range s.nodes[last].links {
			if !slices.Contains(c, l.to) {
				push(append(slices.Clone(c), l.to))
			}
		}
	}
	return out
}

type partial struct {
	chain  chain
	length int // with the calls it still needs at least
	order  int
}

type partials struct {
	list  []partial
	order int
}

func (p *partials) Len() int { return len(p.list) }
func (p *partials) Less(i, j int) bool {
	a, b := p.list[i], p.list[j]
	return a.length < b.length || a.length == b.length && a.order < b.order
}
func (p *partials) Swap(i, j int) { p.list[i], p.list[j] = p.list[j], p.list[i] }
func (p *partials) Push(x any)    { p.list = append(p.list, x.(partial)) }
func (p *partials) Pop() any {
	x := p.list[len(p.list)-1]
	p.list = p.list[:len(p.list)-1]
	return x
}

// ends are the functions known to lead to the target that no function is
// known to call, tests last; none of a search that was stopped, which can't
// know.
func (s *finder) ends() []string {
	if s.stopped != "" {
		return nil
	}
	called := map[string]bool{}
	for _, n := range s.nodes {
		for _, l := range n.links {
			called[l.to] = true
		}
	}
	var out []string
	for i, n := range s.nodes {
		if n.before > 0 && !called[i] {
			out = append(out, i)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		if x, y := isTest(s.nodes[a].fn), isTest(s.nodes[b].fn); x != y {
			if x {
				return 1
			}
			return -1
		}
		return strings.Compare(a, b)
	})
	return out[:min(len(out), maxEnds)]
}

var testFile = regexp.MustCompile(`(_test\.\w+|\.(test|spec)\.\w+)$`)

func isTest(fn lsp.Function) bool { return testFile.MatchString(fn.Definition.Path) }

// trail is where the calls end on the way to the target: a function that is
// used as a value, so that nobody can say from here who calls it.
type trail struct {
	of    string // the function used as a value
	use   use
	chain chain // from the start to the function that uses it, nil when that isn't reached
}

// trails looks for the target and the functions known to lead to it where
// they are named and not called. Those the start reaches come first.
func (s *finder) trails(ctx context.Context) []trail {
	var ids []string
	sites := map[string][]lsp.Location{}
	for i, n := range s.nodes {
		if n.before >= 0 {
			ids = append(ids, i)
		}
		for _, l := range n.links {
			sites[l.to] = append(sites[l.to], l.sites...)
		}
	}
	slices.SortFunc(ids, func(a, b string) int {
		if d := s.nodes[a].before - s.nodes[b].before; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	var reached, rest []trail
	for _, of := range ids[:min(len(ids), maxTrailFunctions)] {
		if ctx.Err() != nil || len(reached) >= maxTrails || !s.spend() {
			break
		}
		uses, err := s.g.uses(ctx, s.nodes[of].fn, sites[of])
		if err != nil {
			continue
		}
		for _, u := range uses {
			t := trail{of: of, use: u}
			if in := s.nodes[u.in]; in != nil && in.from >= 0 {
				if c := s.shortest(s.starts, []string{u.in}, 1); len(c) > 0 {
					t.chain = c[0]
				}
			}
			if t.chain != nil {
				reached = append(reached, t)
			} else {
				rest = append(rest, t)
			}
		}
	}
	all := append(reached, rest...)
	return all[:min(len(all), maxTrails)]
}
