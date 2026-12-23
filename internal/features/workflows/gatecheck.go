package workflows

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/httpfile"
	"flint/internal/redact"
	"flint/internal/textsafe"
)

// Making the checks of a gate (docs/design/evidence.md, "Checks at the
// gate"): once when the run reaches it, and again when the user asks, never
// because someone looks at the gate. What is sent is the committed version
// of the file in the run's worktree. Flint sends by itself only what was
// committed like that when the run started, before an agent of the run could
// write it; anything else waits for the user's yes to what it is.

// Bounds of making a check.
const (
	probeTimeout  = 30 * time.Second
	serverTimeout = 60 * time.Second
	serverPoll    = 100 * time.Millisecond
	// maxProbeBody bounds what is read of an answer's body.
	maxProbeBody = 1 << 20
	// maxAnswer bounds the part of an answer a run keeps, in bytes, and
	// maxCheckWhy the reason of a check that failed, in characters.
	maxAnswer   = 2048
	maxCheckWhy = 300
	// maxAsked bounds what the question shows of one request, in bytes.
	maxAsked = 600
)

// CheckResult is what one check of a gate gave.
type CheckResult struct {
	ID string `json:"id"`
	// At is when it was made (unix seconds).
	At int64 `json:"at"`
	// Why says what did not hold, or why it could not be made; "" when
	// everything it expects held.
	Why string `json:"why,omitempty"`
	// Asks: it was not made: it waits for the user's yes.
	Asks bool `json:"asks,omitempty"`
	// Answer is the start of what came back, without credentials.
	Answer string `json:"answer,omitempty"`
	// Served: the answer of a request came from the server Flint started on this code.
	Served bool `json:"served,omitempty"`
	// Code is the code of the worktree while the checks were made.
	Code *CodeState `json:"code,omitempty"`
}

// gateVisit is a gate whose checks are being made; the run leaving the gate
// cancels it.
type gateVisit struct{ cancel context.CancelFunc }

// runs is the run configuration step s runs: a script's, or the server of a
// gate's requests ("": none).
func (s Step) runs() string { return cmp.Or(s.Run, s.Server) }

// checkPlan is a check about to be made.
type checkPlan struct {
	Check
	// sum identifies what would be sent now and text shows it to the user;
	// why says that nothing can be.
	sum, text, why string
	request        httpfile.Prepared
	sql            string
}

// asks reports whether the plan needs the user's yes first.
func (p checkPlan) asks() bool { return p.why == "" && p.sum != p.Sum }

// planCheck reads check c of the gate st as it is committed in worktree. An
// environment is the user's: it is read from checkout, so an agent cannot
// point a request's {{host}} or its token elsewhere.
func (e *engine) planCheck(ctx context.Context, st Step, c Check, checkout, worktree string) checkPlan {
	p := checkPlan{Check: c}
	fail := func(why string) checkPlan {
		p.why = cli.Cut(oneLine(textsafe.Plain(redact.Secrets(why))), maxCheckWhy)
		return p
	}
	repo, err := git.Open(ctx, worktree)
	if err != nil {
		return fail("the worktree is not a git checkout")
	}
	file, err := repo.FileAt(ctx, "HEAD", c.File)
	switch {
	case err != nil:
		return fail("Flint could not read " + c.File + " from git")
	case !file.Exists:
		return fail(c.File + " is not committed")
	case file.Binary:
		return fail(c.File + " is not text")
	}
	if c.Kind == checkQuery {
		hash := sha256.Sum256([]byte(file.Content))
		p.sql, p.sum = file.Content, hex.EncodeToString(hash[:])
		p.text = "Query on " + c.On + "\n" + redact.Secrets(textsafe.Plain(strings.TrimSpace(file.Content)))
		return p
	}
	at := filepath.Join(checkout, filepath.FromSlash(c.File))
	p.request, p.sum, err = httpfile.PrepareNamed(httpfile.Target{Path: at, Text: file.Content, Env: st.Environment}, c.Name, time.Now)
	if err != nil {
		return fail(c.File + ": " + err.Error())
	}
	p.text = p.request.Method + " " + p.request.ShownURL()
	if req, err := httpfile.Named(file.Content, c.Name); err == nil {
		if _, rest, ok := strings.Cut(httpfile.Written(req), "\n"); ok {
			p.text += "\n" + rest
		}
	}
	p.text = redact.Secrets(textsafe.Plain(p.text))
	return p
}

// planChecks reads every check of the gate run r waits at.
func (e *engine) planChecks(ctx context.Context, r Run) ([]checkPlan, error) {
	st, task := r.Steps[r.Current], r.workTask(r.Current)
	t, ok := e.host.AgentTasks(ctx, []string{task})[task]
	switch {
	case !ok || t.Stale || t.Worktree == "":
		return nil, errors.New("the task has no worktree")
	case !e.host.Trusted(r.Dir) || !e.host.Trusted(t.Worktree):
		return nil, errors.New("the folder is in Restricted Mode")
	}
	plans := make([]checkPlan, len(st.Checks))
	for i, c := range st.Checks {
		plans[i] = e.planCheck(ctx, st, c, r.Dir, t.Worktree)
	}
	return plans, nil
}

// checkSum identifies what check c of st would send now from checkout, ""
// when there is nothing to send yet.
func (a *API) checkSum(checkout string, st Step, c Check) string {
	ctx, cancel := a.ctx(requestTimeout)
	defer cancel()
	return a.engine.planCheck(ctx, st, c, checkout, checkout).sum
}

// withSums is the steps of a run about to start, each check with what is
// committed for it now (Check.Sum).
func (a *API) withSums(c checkedRun) []Step {
	steps := slices.Clone(c.steps)
	for i, st := range steps {
		if len(st.Checks) == 0 {
			continue
		}
		steps[i].Checks = slices.Clone(st.Checks)
		for k, ch := range st.Checks {
			steps[i].Checks[k].Sum = a.checkSum(c.checkout, st, ch)
		}
	}
	return steps
}

// startChecks makes the checks of the gate r waits at, unless it has none or
// they are being made. allowed are the sums the user said yes to. It reports
// whether they started.
func (e *engine) startChecks(r Run, allowed []string) bool {
	if !atGate(r) || len(r.Steps[r.Current].Checks) == 0 {
		return false
	}
	ctx, cancel := context.WithCancel(e.baseCtx())
	v := &gateVisit{cancel: cancel}
	e.mu.Lock()
	i := e.index(r.ID)
	if e.closed || i < 0 || !atGate(e.runs[i]) || e.runs[i].Current != r.Current || e.checking[r.ID] != nil {
		e.mu.Unlock()
		cancel()
		return false
	}
	e.checking[r.ID] = v
	e.wg.Add(1)
	e.mu.Unlock()
	go func() {
		defer e.wg.Done()
		defer cancel()
		e.takeChecks(ctx, r, v, allowed)
	}()
	return true
}

// checkingNow reports whether the checks of run id are being made.
func (e *engine) checkingNow(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.checking[id] != nil
}

// takeChecks makes the checks and records what they gave, unless the run
// left the gate meanwhile.
func (e *engine) takeChecks(ctx context.Context, r Run, v *gateVisit, allowed []string) {
	m, now := r.Current, e.now()
	st := r.Steps[m]
	out := make([]CheckResult, len(st.Checks))
	for i, c := range st.Checks {
		out[i] = CheckResult{ID: c.ID, At: now}
	}
	plans, err := e.planChecks(ctx, r)
	if err != nil {
		for i := range out {
			out[i].Why = err.Error()
		}
	} else {
		code := e.watchWorktree(ctx, r, m)
		if changed := e.makeChecks(ctx, r, plans, out, allowed); len(changed) > 0 {
			// As after a script step (takeScript), also when the user approved
			// meanwhile: nothing more runs in this worktree.
			_ = e.stop(r.ID, changedReason(changed))
			return
		}
		state := code()
		for i := range out {
			out[i].Code = state
		}
	}
	held := 0
	for _, c := range out {
		if c.Why == "" && !c.Asks {
			held++
		}
	}
	_, _ = e.change(r.ID, func(r Run) (Run, error) {
		if e.checking[r.ID] != v { // e.mu is held: the run left the gate, or Flint quits
			return r, errStale
		}
		delete(e.checking, r.ID)
		r = r.clone()
		r.Records[m].Checks = out
		return r.logged(e.now(), m, fmt.Sprintf("Flint made the checks of %s: %d of %d as expected", r.title(m), held, len(out))), nil
	})
}

// makeChecks makes the plans the user need not say yes to (or did, allowed)
// and fills in out, one for each. changed is what the server's run changed
// that a later step would run (feature.RunResult.Changed).
func (e *engine) makeChecks(ctx context.Context, r Run, plans []checkPlan, out []CheckResult, allowed []string) (changed []string) {
	var ready, served []int
	var addrs []string
	for i, p := range plans {
		switch {
		case p.why != "":
			out[i].Why = p.why
		case p.asks() && !slices.Contains(allowed, p.sum):
			out[i].Asks = true
		default:
			ready = append(ready, i)
			if addr := p.request.LocalAddr(); p.Kind == checkRequest && addr != "" && r.Steps[r.Current].Server != "" {
				served = append(served, i)
				if !slices.Contains(addrs, addr) {
					addrs = append(addrs, addr)
				}
			}
		}
	}
	var srv *gateServer
	if len(served) > 0 {
		var why string
		if srv, why = e.serve(ctx, r, addrs); why != "" {
			for _, i := range served {
				out[i].Why = cli.Cut(oneLine(textsafe.Plain(why)), maxCheckWhy)
			}
			ready = slices.DeleteFunc(ready, func(i int) bool { return slices.Contains(served, i) })
		}
	}
	for _, i := range ready {
		if plans[i].Kind == checkQuery {
			out[i].Why, out[i].Answer = e.query(ctx, plans[i])
			continue
		}
		out[i].Why, out[i].Answer = e.probe(ctx, plans[i])
		if slices.Contains(served, i) {
			if srv.ended() {
				// What answered may have been something else on its port.
				out[i].Why, out[i].Answer = "the server ended while Flint asked it", ""
			}
			out[i].Served = true
		}
	}
	if srv != nil {
		return srv.stop()
	}
	return nil
}

// probe sends one request and says what of the answer does not hold.
func (e *engine) probe(ctx context.Context, p checkPlan) (why, answer string) {
	timeout := min(cmp.Or(p.request.Timeout, probeTimeout), probeTimeout)
	a, err := e.client.Probe(ctx, p.request, timeout, maxProbeBody)
	if err != nil {
		return cli.Cut(oneLine(textsafe.Plain(redact.Secrets(p.request.Hide(err.Error())))), maxCheckWhy), ""
	}
	// Redacted before it is cut to its size, so no credential is cut in two.
	answer = redact.Secrets(p.request.Hide(textsafe.Plain(a.Excerpt(4 * maxAnswer))))
	return cli.Cut(p.unmet(a), maxCheckWhy), cut(answer, maxAnswer-len("…"))
}

// maxAnswerRows bounds the rows an answer keeps: what they hold may be other
// people's data, and the run is stored.
const maxAnswerRows = 5

// query runs one query and says what of its rows does not hold.
func (e *engine) query(ctx context.Context, p checkPlan) (why, answer string) {
	res, err := e.host.ReadSQL(ctx, p.On, p.sql)
	if err != nil {
		return cli.Cut(oneLine(textsafe.Plain(redact.Secrets(err.Error()))), maxCheckWhy), ""
	}
	var b strings.Builder
	b.WriteString(rowsText(Expectation{Op: opIs, Value: strconv.Itoa(len(res.Rows))}))
	if res.More {
		b.WriteString(" and more")
	}
	if len(res.Rows) > maxAnswerRows {
		fmt.Fprintf(&b, ", the first %d:", maxAnswerRows)
	}
	b.WriteString("\n" + rowText(res.Columns))
	for _, row := range res.Rows[:min(len(res.Rows), maxAnswerRows)] {
		b.WriteString("\n" + rowText(row))
	}
	return cli.Cut(p.unmetRows(res), maxCheckWhy), cut(redact.Secrets(b.String()), maxAnswer-len("…"))
}

// rowText is one line of a table: its cells, each on one line and cut.
func rowText(cells []string) string {
	out := make([]string, len(cells))
	for i, c := range cells {
		out[i] = cut(oneLine(textsafe.Plain(c)), gateName)
	}
	return strings.Join(out, " | ")
}

// ---- the server ----

// gateServer is the run configuration that serves a gate's requests.
type gateServer struct {
	cancel context.CancelFunc
	done   chan struct{}
	res    feature.RunResult // set when done is closed
	err    error
}

// ended reports whether the server's run is over.
func (s *gateServer) ended() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

// stop ends the server and says what its run changed.
func (s *gateServer) stop() []string {
	s.cancel()
	<-s.done
	return s.res.Changed
}

// serve runs the gate's server as a script step runs (the same sandbox, the
// configuration read from the checkout) until every one of addrs accepts a
// connection. why says that it does not; the server may still have to be
// stopped then.
func (e *engine) serve(ctx context.Context, r Run, addrs []string) (s *gateServer, why string) {
	name := r.Steps[r.Current].Server
	opts := e.scriptOptions()
	if !reachable(opts.Sandbox, runtime.GOOS) {
		return nil, fmt.Sprintf("Flint cannot reach %s in its sandbox: that needs “Full network” in Settings ▸ Workflows", name)
	}
	for _, addr := range addrs {
		if accepts(ctx, addr) {
			return nil, fmt.Sprintf("something else already answers on %s: stop it, then check again", addr)
		}
	}
	sctx, cancel := context.WithCancel(ctx)
	s = &gateServer{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		s.res, s.err = e.host.RunConfiguration(sctx, r.workTask(r.Current), name, opts)
	}()
	deadline := time.NewTimer(serverTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(serverPoll)
	defer tick.Stop()
	for i := 0; i < len(addrs); {
		if accepts(ctx, addrs[i]) {
			i++
			continue
		}
		select {
		case <-s.done:
			return s, fmt.Sprintf("%s ended before it answered on %s: %s", name, addrs[i], s.how())
		case <-deadline.C:
			return s, fmt.Sprintf("%s did not answer on %s within %s", name, addrs[i], serverTimeout)
		case <-ctx.Done():
			return s, "stopped"
		case <-tick.C:
		}
	}
	return s, ""
}

// how says how the server's run ended.
func (s *gateServer) how() string {
	if s.err != nil {
		return s.err.Error()
	}
	return cmp.Or(scriptOutcome(s.res).reason, "it exited with code 0")
}

// reachable reports whether Flint can connect to a server in the sandbox sb
// (nil: none). On Linux "its own loopback" is a network of its own.
func reachable(sb *feature.Sandbox, goos string) bool {
	return sb == nil || sb.Network == feature.NetworkOn || sb.Network == feature.NetworkLoopback && goos == "darwin"
}

func accepts(ctx context.Context, addr string) bool {
	d := net.Dialer{Timeout: time.Second}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// ---- again, on the user's word ----

// askChecks is what the user is asked before the plans that need it are made,
// and their sums.
func askChecks(plans []checkPlan) (message string, sums []string) {
	var b strings.Builder
	for _, p := range plans {
		if p.asks() {
			sums = append(sums, p.sum)
			fmt.Fprintf(&b, "%s (%s)\n%s\n\n", p.Name, p.File, cut(p.text, maxAsked))
		}
	}
	if len(sums) == 0 {
		return "", nil
	}
	return "This run added or changed what Flint would ask:\n\n" + b.String() + "Flint asks it from this computer, outside the sandbox.", sums
}

// atChecks is the run id at a gate with checks, and what they would do now.
func (a *API) atChecks(id string) (Run, []checkPlan, error) {
	r, err := a.run(id)
	switch {
	case err != nil:
		return Run{}, nil, err
	case !atGate(r):
		return Run{}, nil, errNotAtGate
	case len(r.Steps[r.Current].Checks) == 0:
		return Run{}, nil, errors.New("this approval has no checks")
	case a.engine.checkingNow(id):
		return Run{}, nil, errors.New("Flint is making the checks now")
	}
	ctx, cancel := a.ctx(requestTimeout)
	defer cancel()
	plans, err := a.engine.planChecks(ctx, r)
	return r, plans, err
}

// CheckGate makes the checks of the gate run id waits at again. For what the
// run added or changed since it started, Flint asks first, in a native
// dialog that shows it; a no leaves only those out.
func (a *API) CheckGate(id string) error {
	r, plans, err := a.atChecks(id)
	if err != nil {
		return err
	}
	message, sums := askChecks(plans)
	if len(sums) > 0 && !a.host.Confirm("Make these checks?", message, "Check") {
		sums = nil
	}
	if !a.engine.startChecks(r, sums) {
		return errNotAtGate
	}
	a.host.Emit(EventChanged, id)
	return nil
}
