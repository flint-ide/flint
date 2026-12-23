package workflows

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"flint/internal/testrun"
	"flint/internal/textsafe"
)

// A script step's whole output (docs/design/script-output.md): every
// attempt's output is kept with the run as output-<attempt>.log next to its
// artifacts, counted in the run's bound, and the failures recognised in it
// are recorded and put first in the note an agent gets when the work is
// sent back.

// Bounds of the kept outputs and the failures.
const (
	// maxStepOutputs is how many attempts of a step keep their output.
	maxStepOutputs = 5
	// maxOutputFile bounds one kept output (feature.RunResult.Log).
	maxOutputFile = 1 << 20
	// MaxFailures bounds a record's Failures, in bytes.
	MaxFailures = 4096
	// maxFailuresShown is how many failures failureText names.
	maxFailuresShown = 20
)

// OutputFile is the kept output of one attempt of a script step.
type OutputFile struct {
	Attempt int   `json:"attempt"`
	Size    int64 `json:"size"`
	// Cut: the middle of the output was left out (RunResult.LogCut).
	Cut bool `json:"cut"`
	// Kept: the file is kept; false when it did not fit the run's bound.
	Kept bool `json:"kept"`
	// SHA256 is of the file as Flint wrote it ("" in an older run).
	SHA256 string `json:"sha256,omitempty"`
}

// outputPath is the kept output of step's attempt n in run id.
func outputPath(root, id, step string, n int) string {
	return filepath.Join(root, id, step, fmt.Sprintf("output-%d.log", n))
}

// outputBytes is the size of the kept outputs of list.
func outputBytes(list []OutputFile) int64 {
	n := int64(0)
	for _, o := range list {
		if o.Kept {
			n += o.Size
		}
	}
	return n
}

// recordBytes is what a record keeps in Flint's folder: its kept artifacts
// and its kept outputs.
func recordBytes(rec Record) int64 {
	return keptBytes(rec.Artifacts) + outputBytes(rec.Outputs)
}

// latestOutput is the latest attempt of rec whose output is kept, 0 when
// none.
func (rec Record) latestOutput() int {
	for k := len(rec.Outputs) - 1; k >= 0; k-- {
		if rec.Outputs[k].Kept {
			return rec.Outputs[k].Attempt
		}
	}
	return 0
}

// failureText renders failures for a record and the feedback: each its name
// (with its package), its detail indented, at most maxFailuresShown and
// MaxFailures bytes, plain text. "" for none.
func failureText(fs []testrun.Failure) string {
	if len(fs) == 0 {
		return ""
	}
	var b strings.Builder
	for k, f := range fs {
		if k == maxFailuresShown {
			fmt.Fprintf(&b, "and %d more failures\n", len(fs)-k)
			break
		}
		switch {
		case f.Kind == testrun.FailureBuild:
			b.WriteString("build failed: " + f.Name)
		case f.Kind == testrun.FailurePackage:
			b.WriteString("package failed: " + f.Name)
		case f.Package != "" && f.Package != f.Name:
			b.WriteString(f.Name + "  (" + f.Package + ")")
		default:
			b.WriteString(f.Name)
		}
		b.WriteByte('\n')
		for _, d := range f.Detail {
			b.WriteString("    " + strings.TrimSpace(d) + "\n")
		}
	}
	s := strings.TrimRight(textsafe.Plain(b.String()), "\n")
	if len(s) > MaxFailures {
		s = cutText(s, MaxFailures)
	}
	return s
}

// scriptFailures is what Flint recognises as failing in a script's output:
// the whole output when it was captured, else its end.
func scriptFailures(log, output string) string {
	if log == "" {
		log = output
	}
	return failureText(testrun.Failures(log))
}

// withOutput records the output file of step m's latest attempt (o, when
// its attempt is set) and the failures read in it. A file that would take
// the run past its bound (what the other steps keep counting first) is
// marked not kept; the step keeps its last maxStepOutputs attempts.
func (r Run) withOutput(m int, o OutputFile, failures string) Run {
	r = r.clone()
	rec := &r.Records[m]
	rec.Failures = failures
	if o.Attempt <= 0 {
		return r
	}
	outs := slices.DeleteFunc(slices.Clone(rec.Outputs), func(x OutputFile) bool { return x.Attempt >= o.Attempt })
	if o.Kept {
		used := int64(0)
		for k, other := range r.Records {
			switch {
			case k != m:
				used += recordBytes(other)
			default:
				used += keptBytes(other.Artifacts) + outputBytes(outs)
			}
		}
		if o.Size > maxRunArtifacts-used {
			o.Kept = false
		}
	}
	outs = append(outs, o)
	if len(outs) > maxStepOutputs {
		outs = slices.Clone(outs[len(outs)-maxStepOutputs:])
	}
	rec.Outputs = outs
	return r
}

// keepOutput writes the whole output text of attempt n of step m of run r
// and reports the file as the record will list it, with a release that
// ends its reservation against the run's bound (call it once the step's
// end is recorded). The output of attempt n-maxStepOutputs is removed. A
// zero OutputFile when there is nothing to keep.
func (e *engine) keepOutput(r Run, m, n int, text string, cut bool) (OutputFile, func()) {
	root := e.artifactsRoot()
	if text == "" || n <= 0 {
		return OutputFile{}, func() {}
	}
	sum := sha256.Sum256([]byte(text))
	o := OutputFile{Attempt: n, Size: int64(len(text)), Cut: cut, SHA256: hex.EncodeToString(sum[:])}
	if root == "" {
		return o, func() {}
	}
	step := r.Steps[m].ID
	if old := n - maxStepOutputs; old > 0 {
		_ = os.Remove(outputPath(root, r.ID, step, old))
	}
	if len(text) > maxOutputFile || !e.reserveKept(r.ID, m, o.Size) {
		return o, func() {}
	}
	if err := writeKept(outputPath(root, r.ID, step, n), []byte(text)); err != nil {
		e.releaseKept(r.ID, o.Size)
		return o, func() {}
	}
	o.Kept = true
	return o, func() { e.releaseKept(r.ID, o.Size) }
}

// dropUnlisted removes the output file o of step m of run r that keepOutput
// wrote when the step's record rec (nil when its end was not recorded)
// does not list it as kept: it did not fit the run's bound once the step's
// end was counted, or the run moved on. No file outlives its listing.
func (e *engine) dropUnlisted(r Run, m int, o OutputFile, rec *Record) {
	root := e.artifactsRoot()
	if !o.Kept || root == "" {
		return
	}
	if rec != nil && slices.ContainsFunc(rec.Outputs, func(x OutputFile) bool { return x.Attempt == o.Attempt && x.Kept }) {
		return
	}
	_ = os.Remove(outputPath(root, r.ID, r.Steps[m].ID, o.Attempt))
}

// OutputContent is the kept output of one attempt of a script step.
type OutputContent struct {
	Step    string `json:"step"`
	Attempt int    `json:"attempt"`
	Size    int64  `json:"size"`
	Cut     bool   `json:"cut"`
	Text    string `json:"text"`
}

// output reads the kept output of step (an id or a title; "" for the
// script step that failed last, else the last one with a kept output) of
// run r, attempt n (0 for the latest kept). The file is named from the
// run's id, the record's step id and an attempt the record lists as kept,
// never from what the caller gave.
func (e *engine) output(r Run, step string, n int) (OutputContent, error) {
	i := outputStep(r, step)
	if i < 0 {
		if step == "" {
			return OutputContent{}, errors.New("this run has no kept script output")
		}
		return OutputContent{}, fmt.Errorf("the run has no step %q", step)
	}
	rec := r.Records[i]
	if n == 0 {
		n = rec.latestOutput()
	}
	k := slices.IndexFunc(rec.Outputs, func(o OutputFile) bool { return o.Attempt == n && o.Kept })
	root := e.artifactsRoot()
	if k < 0 || root == "" {
		if n == 0 {
			return OutputContent{}, fmt.Errorf("Flint keeps no output of the step %q", r.Steps[i].Title)
		}
		return OutputContent{}, fmt.Errorf("Flint keeps no output of attempt %d of the step %q", n, r.Steps[i].Title)
	}
	f, err := os.Open(outputPath(root, r.ID, r.Steps[i].ID, n))
	if err != nil {
		return OutputContent{}, errors.New("the kept output is gone")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOutputFile))
	if err != nil {
		return OutputContent{}, err
	}
	// keepOutput writes at most maxOutputFile bytes of valid UTF-8; a file
	// changed since is read bounded and its invalid bytes replaced.
	o := rec.Outputs[k]
	return OutputContent{Step: r.Steps[i].ID, Attempt: n, Size: o.Size, Cut: o.Cut, Text: strings.ToValidUTF8(string(data), "�")}, nil
}

// testsRead is which tests the output of a script step names, and how each
// ended. note says why there may be more than it holds.
type testsRead struct {
	results []testrun.Result
	note    string
}

// stepTests reads the tests in the kept output of the latest attempt of
// script step m of r, unless the file is not what Flint wrote.
func (e *engine) stepTests(r Run, m int) testsRead {
	rec := r.Records[m]
	k := slices.IndexFunc(rec.Outputs, func(o OutputFile) bool { return o.Attempt == rec.Attempts && o.Kept })
	if k < 0 {
		return testsRead{note: "Flint kept no output of it"}
	}
	c, err := e.output(r, r.Steps[m].ID, rec.Attempts)
	if err != nil {
		return testsRead{note: err.Error()}
	}
	if sum := sha256.Sum256([]byte(c.Text)); hex.EncodeToString(sum[:]) != rec.Outputs[k].SHA256 {
		return testsRead{note: "the kept output was changed"}
	}
	t := testsRead{results: testrun.Results(c.Text)}
	if c.Cut {
		t.note = "Flint kept only a part of it"
	}
	return t
}

// outputStep is the step whose output `flint run log` reads: step's index
// (an id or a title), or for "" the script step that failed last, else the
// last script step with a kept output; -1 when none.
func outputStep(r Run, step string) int {
	if step != "" {
		return r.stepIndex(step)
	}
	last := -1
	for i, s := range r.Steps {
		if s.Kind != KindScript || i >= len(r.Records) {
			continue
		}
		if r.Records[i].State == StepFailed && r.Records[i].latestOutput() > 0 {
			return i
		}
		if r.Records[i].latestOutput() > 0 {
			last = i
		}
	}
	return last
}

// stepIndex is the index of the step with id or title s, -1 when none.
func (r Run) stepIndex(s string) int {
	if i := slices.IndexFunc(r.Steps, func(st Step) bool { return st.ID == s }); i >= 0 {
		return i
	}
	return slices.IndexFunc(r.Steps, func(st Step) bool { return st.Title == s })
}

// failureFeedback is the note an agent gets when step i failed with reason
// and the work is sent back, within budget bytes: what failed, the failures
// Flint recognised, the end of the output (cut first when space is short)
// and the command that prints the whole output.
func (r Run) failureFeedback(i int, reason string, budget int) string {
	rec := r.Records[i]
	head := fmt.Sprintf("The step %q failed: %s", r.title(i), reason)
	if len(head) > budget {
		head = cutText(head, budget)
	}
	tail := ""
	if n := rec.latestOutput(); n > 0 && n == rec.Attempts {
		tail = fmt.Sprintf("\nThe whole output: flint run log %s %s --attempt %d", r.ID, r.Steps[i].ID, n)
	}
	room := budget - len(head) - len(tail)
	b := head
	label := "\nWhat it said:\n"
	if f := strings.TrimSpace(rec.Failures); f != "" {
		const fl = "\nFailures Flint found in its output:\n"
		if room-len(fl) > 64 {
			if len(f) > room-len(fl) {
				f = cutText(f, room-len(fl))
			}
			b += fl + f
			room -= len(fl) + len(f)
			label = "\nThe end of what it printed:\n"
		}
	}
	if out := strings.TrimSpace(rec.Output); out != "" && room > 32 {
		b += label + tailBytes(out, room-len(label)-1)
		room = budget - len(b) - len(tail)
	}
	if room >= 0 {
		b += tail
	}
	return b
}
