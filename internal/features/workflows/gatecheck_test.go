package workflows

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"flint/internal/feature"
)

// checkedRunFixture is a run of a workflow whose gate sends one request to a
// server on this computer. The checkout and the worktree are repositories
// that hold the request, as committed when the run started.
type checkedRunFixture struct {
	*fixture
	id    string
	addr  string
	sent  *atomic.Int32
	run   func(...string)
	write func(string, string)
}

const limitsFile = "### Over the limit\nPOST http://ADDR/limits\nAuthorization: Bearer {{token}}\n\nhello\n"

func checkedRunOf(t *testing.T, gate string) *checkedRunFixture {
	t.Helper()
	f := &checkedRunFixture{fixture: newFixture(t), sent: &atomic.Int32{}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f.addr = l.Addr().String()
	_ = l.Close() // free for the server a run starts
	f.settings(base(func(s *Settings) { s.SandboxNetwork = NetworkOn }))
	request := strings.ReplaceAll(limitsFile, "ADDR", f.addr)
	run, write := gitWorktree(t, f.root)
	write("api/limits.http", request)
	write("api/http-client.env.json", `{"dev":{"token":"sesame-open"}}`)
	commitAll(run, "api")
	writeFile(t, filepath.Join(ProjectDir(f.root), "ship.md"), "## Build\n\nBuild it.\n\n## Approve\ntype: gate\n"+gate+"\n")
	f.h.SetRunResult("dev", feature.RunResult{ID: "run-d"}, nil)
	f.h.OnRunUntil("dev", f.serve)
	v, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "ship", Description: "Limit it\n\n## Acceptance criteria\n- 429 after 100\n"})
	if err != nil {
		t.Fatal(err)
	}
	f.id = v.ID
	r, _ := f.e.get(v.ID)
	f.h.UpdateAgentTask(r.Task, func(t *feature.AgentTask) { t.Base = "main" })
	wt := f.worktree(v.ID)
	f.h.SetTrusted(wt)
	f.run, f.write = gitWorktree(t, wt)
	f.write("api/limits.http", request)
	commitAll(f.run, "work")
	return f
}

// serve answers 429 on the fixture's address until ctx ends.
func (f *checkedRunFixture) serve(ctx context.Context) {
	l, err := net.Listen("tcp", f.addr)
	if err != nil {
		f.t.Error(err)
		return
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.sent.Add(1)
		body, _ := io.ReadAll(r.Body)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, "slow down "+r.Method+" "+string(body)+" "+r.Header.Get("Authorization"))
	})}
	go func() { <-ctx.Done(); _ = srv.Close() }()
	_ = srv.Serve(l)
}

// atTheGate ends the first step and waits for the checks.
func (f *checkedRunFixture) atTheGate(out string) GateSummary {
	f.t.Helper()
	f.finishFirst(f.id, out)
	return f.checked("the checks")
}

func (f *checkedRunFixture) checked(what string) GateSummary {
	f.t.Helper()
	f.waitFor(f.id, what, func(r Run) bool { return atGate(r) && len(r.Records[1].Checks) > 0 && f.e.checkingIdle(f.id) })
	s, err := f.api.GateSummary(f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (e *engine) checkingIdle(id string) bool { return !e.checkingNow(id) }

const (
	servedGate = "environment: dev\nserver: dev\nrequest: api/limits.http#Over the limit expects 429, body contains slow\n"
	namesCheck = "EVIDENCE 1: check over-the-limit\nRESULT: DONE"
)

func TestGateCheckServed(t *testing.T) {
	f := checkedRunOf(t, servedGate)
	s := f.atTheGate(namesCheck)
	g := s.Evidence[0]
	if g.State != EvidenceChecked || g.Detail != "dev answered as expected on the code as it is now. Chosen by Build." || g.Check != "over-the-limit" || g.Claim != "" {
		t.Errorf("the criterion: %+v", g)
	}
	c := s.Checks[0]
	if c.State != EvidenceChecked || c.Asks || !strings.Contains(c.Answer, "429") || !strings.Contains(c.Answer, "slow down POST hello") || strings.Contains(c.Answer, "sesame") {
		t.Errorf("the check: %+v", c)
	}
	// The server ran like a script step, and is stopped.
	if runs := f.h.Runs(); len(runs) != 1 || runs[0].Name != "dev" || runs[0].Sandbox == nil {
		t.Errorf("runs %+v", runs)
	}
	if accepts(t.Context(), f.addr) {
		t.Error("the server still runs")
	}
	if len(f.h.Asked()) != 0 {
		t.Errorf("asked %q", f.h.Asked())
	}
	// Reading again sends nothing, nor does a restart, which keeps the result.
	f.restart()
	if s, err := f.api.GateSummary(f.id); err != nil || s.Checks[0].State != EvidenceChecked || f.sent.Load() != 1 {
		t.Errorf("after a restart: %+v, %v, sent %d", s.Checks, err, f.sent.Load())
	}
	f.write("a.go", "v2")
	commitAll(f.run, "late")
	if s, _ := f.api.GateSummary(f.id); s.Checks[0].State != EvidenceStale || !strings.Contains(s.Evidence[0].Detail, "the code changed since") {
		t.Errorf("after a late commit: %+v", s.Checks)
	}
	if err := f.api.CheckGate(f.id); err != nil {
		t.Fatal(err)
	}
	f.waitFor(f.id, "the second time", func(Run) bool { return f.sent.Load() == 2 && f.e.checkingIdle(f.id) })
	if s, _ := f.api.GateSummary(f.id); s.Checks[0].State != EvidenceChecked {
		t.Errorf("checked again: %+v", s.Checks)
	}
}

// What a run's agent could try to have Flint send, or shown as Flint's.
func TestGateCheckAttacks(t *testing.T) {
	const own = "environment: dev\nrequest: api/limits.http#Over the limit expects 429\n"
	for _, c := range []struct {
		name, gate string
		do         func(f *checkedRunFixture)
		state      string
		detail     string
		sent       int32
	}{
		{"it changes the request", servedGate, func(f *checkedRunFixture) {
			f.write("api/limits.http", strings.Replace(strings.ReplaceAll(limitsFile, "ADDR", f.addr), "hello", "drop", 1))
			commitAll(f.run, "x")
		}, EvidenceMissing, "Not made: this run added or changed it, so Flint asks you first.", 0},
		{"it points the token elsewhere", servedGate, func(f *checkedRunFixture) {
			f.write("api/limits.http", strings.ReplaceAll(limitsFile, "ADDR", "example.com"))
			commitAll(f.run, "x")
		}, EvidenceMissing, "Not made: this run added or changed it, so Flint asks you first.", 0},
		{"it commits another environment", servedGate, func(f *checkedRunFixture) {
			f.write("api/http-client.env.json", `{"dev":{"token":"other"}}`)
			commitAll(f.run, "x")
		}, EvidenceChecked, "dev answered as expected on the code as it is now.", 1},
		{"it edits the request without a commit", servedGate, func(f *checkedRunFixture) { f.write("api/limits.http", "### Over the limit\nGET http://example.com\n") },
			EvidenceStale, "It was as expected, but not all of the code it ran on is committed: api/limits.http.", 1},
		{"it removes the request", servedGate, func(f *checkedRunFixture) { f.run("rm", "-q", "api/limits.http"); commitAll(f.run, "x") },
			EvidenceMissing, "Not checked: api/limits.http is not committed.", 0},
		{"it leaves a server behind", servedGate, func(f *checkedRunFixture) { f.leaveServer() },
			EvidenceMissing, "Not checked: something else already answers on ADDR: stop it, then check again.", 0},
		{"no server is declared", own, func(f *checkedRunFixture) { f.leaveServer() },
			EvidenceStale, "It was as expected, but Flint did not start what answered, so it cannot tell which code that runs.", 1},
		{"nothing answers", own, func(*checkedRunFixture) {}, EvidenceMissing, "Not checked: ", 0},
		{"another answer", strings.Replace(servedGate, "429", "200", 1), func(*checkedRunFixture) {}, EvidenceMissing, "Not as expected: the status is 429, not 200.", 1},
		{"the server ends", servedGate, func(f *checkedRunFixture) {
			f.h.OnRunUntil("dev", func(context.Context) {})
			f.h.SetRunResult("dev", feature.RunResult{Code: 3}, nil)
		}, EvidenceMissing, "Not checked: dev ended before it answered on ADDR: it exited with code 3.", 0},
		{"the folder lost its trust", servedGate, func(f *checkedRunFixture) { f.h.SetUntrusted(f.root) }, EvidenceMissing, "Not checked: the folder is in Restricted Mode.", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := checkedRunOf(t, c.gate)
			c.do(f)
			got := f.atTheGate(namesCheck).Checks[0]
			if detail := strings.ReplaceAll(c.detail, "ADDR", f.addr); got.State != c.state || !strings.HasPrefix(got.Detail, detail) || f.sent.Load() != c.sent {
				t.Errorf("%+v, sent %d", got, f.sent.Load())
			}
			if len(f.h.Asked()) != 0 {
				t.Errorf("asked %q", f.h.Asked())
			}
		})
	}
}

// leaveServer answers on the fixture's address until the test ends.
func (f *checkedRunFixture) leaveServer() {
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { defer close(done); f.serve(ctx) }()
	for !accepts(ctx, f.addr) {
	}
	f.t.Cleanup(func() { cancel(); <-done })
}

// What the run changed is sent only after the user's yes to that request.
func TestGateCheckAsks(t *testing.T) {
	f := checkedRunOf(t, servedGate)
	changed := func(body string) {
		f.write("api/limits.http", strings.Replace(strings.ReplaceAll(limitsFile, "ADDR", f.addr), "hello", body, 1))
		commitAll(f.run, body)
	}
	changed("first")
	if s := f.atTheGate(namesCheck); !s.Checks[0].Asks {
		t.Fatalf("%+v", s.Checks)
	}
	again := func() GateCheck {
		t.Helper()
		if err := f.api.CheckGate(f.id); err != nil {
			t.Fatal(err)
		}
		return f.checked("the answer").Checks[0]
	}
	if c := again(); !c.Asks || f.sent.Load() != 0 { // no
		t.Errorf("sent after a no: %+v", c)
	}
	asked := f.h.Asked()
	if len(asked) != 1 || !strings.Contains(asked[0], "POST http://"+f.addr+"/limits") || !strings.Contains(asked[0], "first") || strings.Contains(asked[0], "sesame") {
		t.Errorf("asked %q", asked)
	}
	f.h.Answer = true
	// Another commit while the question is open: that is not what was asked.
	f.h.OnConfirm = func() { changed("second") }
	if c := again(); !c.Asks || f.sent.Load() != 0 {
		t.Errorf("sent something else than was asked: %+v", c)
	}
	f.h.OnConfirm = nil
	if c := again(); c.State != EvidenceChecked || f.sent.Load() != 1 {
		t.Errorf("after a yes: %+v, sent %d", c, f.sent.Load())
	}
}

// Leaving the gate stops the checks, and what the server changed for a later
// step stops the run.
func TestGateCheckLeaves(t *testing.T) {
	f := checkedRunOf(t, servedGate)
	started := make(chan struct{})
	f.h.OnRunUntil("dev", func(ctx context.Context) { close(started); <-ctx.Done() })
	f.finishFirst(f.id, "RESULT: DONE")
	<-started
	if s, err := f.api.GateSummary(f.id); err != nil || !s.Checking || s.Checks[0].Detail != "Flint is making this check." {
		t.Errorf("while it runs: %+v, %v", s, err)
	}
	if err := f.api.CheckGate(f.id); err == nil {
		t.Error("the checks were started twice")
	}
	if err := f.api.Approve(f.id); err != nil {
		t.Fatal(err)
	}
	f.e.wg.Wait()
	if r, _ := f.e.get(f.id); r.State != StateDone || r.Records[1].Checks != nil {
		t.Errorf("after an approval: %+v", r)
	}

	f = checkedRunOf(t, servedGate)
	f.h.SetRunResult("dev", feature.RunResult{Changed: []string{"CLAUDE.md"}}, nil)
	f.finishFirst(f.id, "RESULT: DONE")
	r := f.waitFor(f.id, "the stop", Run.Over)
	if r.State != StateStopped || !strings.Contains(r.Log[len(r.Log)-1].Text, "CLAUDE.md") {
		t.Errorf("after a planted file: %s, %+v", r.State, r.Log)
	}
}

// A query is asked of the connection the workflow file names, as committed
// when the run started, or after the user's yes.
func TestGateQuery(t *testing.T) {
	f := checkedRunOf(t, "query: checks/orphans.sql on Local replica expects no rows")
	commitQuery := func(sql string) { f.write("checks/orphans.sql", sql); commitAll(f.run, "query") }
	var asked []string
	res := feature.SQLResult{Columns: []string{"id", "note"}}
	f.h.SetReadSQL(func(_ context.Context, connection, sql string) (feature.SQLResult, error) {
		asked = append(asked, connection+": "+sql)
		return res, nil
	})
	commitQuery("SELECT * FROM orphans")
	if c := f.atTheGate("EVIDENCE 1: check orphans\nRESULT: DONE").Checks[0]; !c.Asks || c.File != "checks/orphans.sql on Local replica" || len(asked) != 0 {
		t.Errorf("a query the run added: %+v, asked %q", c, asked)
	}
	f.h.Answer = true
	again := func() GateEvidence {
		t.Helper()
		if err := f.api.CheckGate(f.id); err != nil {
			t.Fatal(err)
		}
		f.checked("the answer")
		s, _ := f.api.GateSummary(f.id)
		return s.Evidence[0]
	}
	g := again()
	if g.State != EvidenceChecked || !strings.HasPrefix(g.Detail, "Local replica answered as expected.") || g.Answer != "no rows\nid | note" {
		t.Errorf("after a yes: %+v", g)
	}
	if q := f.h.Asked(); len(q) != 1 || !strings.Contains(q[0], "Query on Local replica\nSELECT * FROM orphans") {
		t.Errorf("the question: %q", q)
	}
	if len(asked) != 1 || asked[0] != "Local replica: SELECT * FROM orphans" {
		t.Errorf("asked %q", asked)
	}
	for range 7 {
		res.Rows = append(res.Rows, []string{"7", "two\nlines password=hunter2hunter2"})
	}
	if g := again(); g.State != EvidenceMissing || g.Detail != "Not as expected: it gave 7 rows. Chosen by Build." ||
		!strings.HasPrefix(g.Answer, "7 rows, the first 5:\nid | note\n7 | two lines") || strings.Count(g.Answer, "\n") != 6 || strings.Contains(g.Answer, "hunter2") {
		t.Errorf("with rows: %+v", g)
	}
	f.h.SetReadSQL(func(context.Context, string, string) (feature.SQLResult, error) {
		return feature.SQLResult{}, errors.New(`the connection "Local replica" is not read-only`)
	})
	if g := again(); g.State != EvidenceMissing || g.Answer != "" || !strings.HasPrefix(g.Detail, `Not checked: the connection "Local replica" is not read-only.`) {
		t.Errorf("refused: %+v", g)
	}
}

func TestReachable(t *testing.T) {
	for _, c := range []struct {
		network, goos string
		want          bool
	}{{"on", "linux", true}, {"loopback", "linux", false}, {"loopback", "darwin", true}, {"off", "darwin", false}} {
		if got := reachable(&feature.Sandbox{Network: c.network}, c.goos); got != c.want {
			t.Errorf("%s on %s: %v", c.network, c.goos, got)
		}
	}
	if !reachable(nil, "linux") {
		t.Error("without a sandbox")
	}
}

// A gate's server and requests are said, and accepted, where a script is.
func TestGateChecksAreAnnounced(t *testing.T) {
	f := checkedRunOf(t, servedGate)
	f.h.SetRunLaunch(f.root, "dev", feature.RunLaunch{Commands: []feature.RunCommand{{Line: "node server.js", Program: "node", Args: []string{"server.js"}}}})
	c, err := f.api.checkRun(runRequest{dir: f.root, workflow: "ship", description: "x"})
	if err != nil {
		t.Fatal(err)
	}
	lines := f.api.scriptLines(c)
	for _, want := range []string{`run configuration "dev": node server.js`, "Over the limit: POST http://" + f.addr + "/limits", "outside the sandbox"} {
		if !strings.Contains(lines, want) {
			t.Errorf("without %q:\n%s", want, lines)
		}
	}
	f.sandboxOff()
	if !f.api.unsandboxedScripts(c) || !strings.Contains(f.api.unsandboxedMessage(c), "Approve (dev): node server.js") {
		t.Errorf("the OK does not cover the server:\n%s", f.api.unsandboxedMessage(c))
	}
}

// A schedule stops when a request it would send changed since it was saved.
func TestFingerprintCoversTheRequests(t *testing.T) {
	f := checkedRunOf(t, servedGate)
	f.h.SetRunLaunch(f.root, "dev", feature.RunLaunch{Commands: []feature.RunCommand{{Program: "node"}}})
	sc := Schedule{Name: "nightly", Workflow: "ship", Folder: f.root, Task: "x"}
	before, err := f.api.fingerprint(sc)
	if err != nil {
		t.Fatal(err)
	}
	commit := func(text string) string {
		t.Helper()
		writeFile(t, filepath.Join(f.root, "api", "limits.http"), text)
		for _, args := range [][]string{{"add", "api"}, {"-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-qm", "x"}} {
			if out, err := exec.Command("git", append([]string{"-C", f.root}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("%s", out)
			}
		}
		got, err := f.api.fingerprint(sc)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	same := strings.ReplaceAll(limitsFile, "ADDR", f.addr)
	if commit(same+"\n### Another\nGET http://localhost/\n") != before {
		t.Error("another request changed the fingerprint")
	}
	if commit(strings.Replace(same, "hello", "drop", 1)) == before {
		t.Error("the request changed and the fingerprint did not")
	}
}

func TestValidRunChecks(t *testing.T) {
	ok := func() Run {
		w, err := Parse("ship", []byte(gateStep("server: dev", "request: a.http#x expects 200")))
		if err != nil {
			t.Fatal(err)
		}
		r := NewRun("0123456789abcdef", "ship", w.Steps, "", "claude", "/repo", 1)
		r.Task = "0000000000000001"
		r.Records[0].State, r.Current, r.State = StepDone, 1, StateWaiting
		r.Steps[1].Checks[0].Sum = nowCode.sum()
		r.Records[1].Checks = []CheckResult{{ID: "x", At: 5, Answer: "200 OK\n", Served: true, Code: &CodeState{Base: nowCode.base, Sum: nowCode.sum()}}}
		return r
	}
	if err := validRun(ok()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(r *Run){
		"a result on another step": func(r *Run) { r.Records[0].Checks = r.Records[1].Checks },
		"a result of no check":     func(r *Run) { r.Records[1].Checks[0].ID = "y" },
		"a result twice":           func(r *Run) { r.Records[1].Checks = append(r.Records[1].Checks, r.Records[1].Checks[0]) },
		"a long answer":            func(r *Run) { r.Records[1].Checks[0].Answer = strings.Repeat("x", maxAnswer+1) },
		"a reason of two lines":    func(r *Run) { r.Records[1].Checks[0].Why = "a\nb" },
		"a code state":             func(r *Run) { r.Records[1].Checks[0].Code.Sum = "x" },
		"a sum":                    func(r *Run) { r.Steps[1].Checks[0].Sum = "x" },
		"a file":                   func(r *Run) { r.Steps[1].Checks[0].File = "../a.http" },
		"a connection":             func(r *Run) { r.Steps[1].Checks[0].On = "db" },
		"a kind":                   func(r *Run) { r.Steps[1].Checks[0].Kind = "shell" },
		"nothing expected":         func(r *Run) { r.Steps[1].Checks[0].Expect = nil },
	} {
		r := ok()
		change(&r)
		if validRun(r) == nil {
			t.Errorf("%s: an invalid run validated", name)
		}
	}
}
