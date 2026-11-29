package testrun

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Failures in plain text (docs/design/script-output.md, "Recognising
// failures"): what a test runner's console output says failed, for a script
// step that ran `go test ./...`, `node --test`, pytest, jest or vitest
// without a machine-readable reporter. The rules are line based and narrow
// on purpose: anything they do not name is ignored.

// Kinds of a Failure.
const (
	FailureTest    = "test"
	FailurePackage = "package"
	FailureBuild   = "build"
	FailurePanic   = "panic"
	FailureRace    = "race"
)

// Bounds of what Failures returns.
const (
	maxFailures    = 50
	maxDetailLines = 20
	maxFailureLine = 300
	// raceSections and raceSectionLines bound the excerpt of a Go race
	// report kept: its first sections (the two accesses), each its header
	// and first frames.
	raceSections     = 2
	raceSectionLines = 5
)

// Failure is a failing test, package or build that a test runner's text
// output names.
type Failure struct {
	Kind    string   `json:"kind"`    // "test", "package", "build", "panic", "race"
	Name    string   `json:"name"`    // TestX/sub, path::test, "Suite › test", the package
	Package string   `json:"package"` // the Go package or test file, when the output says
	Detail  []string `json:"detail"`
}

var (
	goFailRe     = regexp.MustCompile(`^(\s*)--- FAIL: (\S+) \([0-9.]+s\)\s*$`)
	goPkgFailRe  = regexp.MustCompile(`^FAIL\t(\S+)(?:\t\S+| \[(?:build|setup) failed\])\s*$`)
	goPkgOKRe    = regexp.MustCompile(`^ok\s+\S+`)
	goRunRe      = regexp.MustCompile(`^=== (?:RUN|CONT|NAME)\s+(\S+)\s*$`)
	goBuildRe    = regexp.MustCompile(`^# (\S+)(?: \[[^\]]*\])?\s*$`)
	goFileLineRe = regexp.MustCompile(`^(?:vet: )?\S+\.go:\d+(?::\d+)?: `)
	tapNotOKRe   = regexp.MustCompile(`^(\s*)not ok \d+(?: -)?\s*(.*)$`)
	tapSkipRe    = regexp.MustCompile(`(?i)\s#\s*(?:SKIP|TODO)\b`)
	yamlKeyRe    = regexp.MustCompile(`^([A-Za-z_]+):`)
	subtestsRe   = regexp.MustCompile(`^'?\d+ subtests? failed'?$`)
	specItemRe   = regexp.MustCompile(`^(\s*)✖ (.+?)(?: \([0-9.]+m?s\))?\s*$`)
	specAtRe     = regexp.MustCompile(`^\s*test at (\S+)\s*$`)
	pytestSumRe  = regexp.MustCompile(`^(?:FAILED|ERROR) (\S+::\S+)(?: - (.*))?$`)
	pytestSecRe  = regexp.MustCompile(`^_{3,} (.+?) _{3,}$`)
	pytestLocRe  = regexp.MustCompile(`^\S+\.py:\d+: `)
	jestFileRe   = regexp.MustCompile(`^FAIL +(\S+)(?: +\(.*\))?$`)
)

// yamlKept are the keys of a TAP YAML block a failure's detail keeps:
// node:test's error, expected, actual, operator, location, failureType and
// stack, tape's and node-tap's message, at, found, wanted, got and want.
var yamlKept = map[string]bool{
	"error": true, "expected": true, "actual": true, "operator": true, "location": true, "failureType": true, "stack": true,
	"message": true, "at": true, "found": true, "wanted": true, "got": true, "want": true,
}

// stackLines is how many lines of a TAP block's stack are kept, yamlLines
// how many lines under any other kept key.
const (
	stackLines = 3
	yamlLines  = 8
)

// entry is a failure as it is read: lang says which rules found it, key a
// pytest node id's test part (its section is looked up at the end).
type entry struct {
	f    Failure
	lang string
	key  string
}

// mode is what the lines after a failure's first line are read as.
type mode int

const (
	modeNone mode = iota
	modeGoTest
	modeGoBuild
	modePanic
	modeTAP
	modeSpec
	modeJest
	modeVitest
)

type failureParser struct {
	out []entry
	cur *entry
	// mode and indent say how the lines after cur's first line are read.
	mode   mode
	indent int
	// pkgStart is the first entry the next Go package line names.
	pkgStart int
	// vName and vLines are `go test -v` output: the lines a test logged
	// after its === RUN line, before its --- FAIL line.
	vName  string
	vLines map[string][]string
	// TAP's YAML block: inside it, its keys' indentation, the key read and
	// whether its lines are kept, stack lines kept so far.
	yaml, yamlKeep bool
	yamlIndent     int
	yamlKey        string
	yamlKeyLines   int
	// race is the excerpt of a Go race report ("WARNING: DATA RACE") read
	// last and not yet given to a failure; inRace while it is read, its
	// sections so far.
	race             []string
	inRace, raceSkip bool
	raceSections     int
	// spec: after node's "✖ failing tests:"; specAt is a "test at" line.
	spec   bool
	specAt string
	// jestFile is the file of jest's last FAIL line.
	jestFile string
	// pytest sections: the one being read and each one's lines.
	section  string
	sections map[string][]string
}

// Failures reads plain-text output of go test, TAP, node:test, pytest,
// jest and vitest and returns what failed, in output order: at most
// maxFailures (50), each with at most maxDetailLines (20) lines of at
// most 300 bytes. Nil when nothing is recognised.
func Failures(text string) []Failure {
	p := &failureParser{vLines: map[string][]string{}, sections: map[string][]string{}}
	for _, line := range strings.Split(text, "\n") {
		p.line(strings.TrimRight(line, "\r"))
	}
	p.finish()
	return p.result()
}

// line reads one line: as more of the current failure while its rules
// say so, else as the start of something new.
func (p *failureParser) line(line string) {
	if p.cur != nil && p.more(line) {
		return
	}
	p.end()
	p.start(line)
}

// end closes the current failure.
func (p *failureParser) end() {
	if p.cur == nil {
		return
	}
	e := p.cur
	p.cur, p.mode, p.yaml = nil, modeNone, false
	e.f.Detail = dedent(e.f.Detail)
	if e.lang == "go" && e.f.Kind == FailureTest && p.race != nil && raceDetected(e.f.Detail) {
		e.f.Detail = append(e.f.Detail, p.race...)[:min(len(e.f.Detail)+len(p.race), maxDetailLines)]
		p.race = nil
	}
	switch {
	case e.f.Kind == FailureBuild && len(e.f.Detail) == 0:
		return // a "# pkg" line without errors
	case e.lang == "go" && e.f.Kind == FailureTest && len(e.f.Detail) == 0:
		e.f.Detail = p.vLines[e.f.Name]
	case (e.lang == "tap" || e.lang == "spec") && subtestsOnly(e.f.Detail):
		return // a parent: its failed subtests are listed
	}
	if len(p.out) < maxFailures {
		p.out = append(p.out, *e)
	}
}

// raceDetected reports whether a Go test's detail says the race detector
// failed it.
func raceDetected(detail []string) bool {
	for _, l := range detail {
		if strings.Contains(l, "race detected during execution of test") {
			return true
		}
	}
	return false
}

// raceLine reads a line of a Go race report: its first sections are kept
// (each its header and first frames), the "=====" line ends it.
func (p *failureParser) raceLine(line string) {
	trim := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trim, "=========="):
		p.inRace, p.raceSkip = false, false
		p.trimRace()
	case p.raceSkip:
	case trim == "":
		if n := len(p.race); n > 0 && p.race[n-1] != "" {
			p.raceSections++
			p.race = append(p.race, "") // ends a section
		}
	case p.raceSections >= raceSections:
	default:
		n := 0
		for k := len(p.race) - 1; k >= 1 && p.race[k] != ""; k-- { // past the WARNING line
			n++
		}
		if n < raceSectionLines {
			p.race = append(p.race, cutLine(strings.TrimRight(line, " \t")))
		}
	}
}

// trimRace drops the empty lines that end the race excerpt.
func (p *failureParser) trimRace() {
	for len(p.race) > 0 && p.race[len(p.race)-1] == "" {
		p.race = p.race[:len(p.race)-1]
	}
}

// raceFailure adds the race report no test failure took as its own
// failure.
func (p *failureParser) raceFailure(pkg string) {
	if p.race != nil && len(p.out) < maxFailures {
		p.out = append(p.out, entry{f: Failure{Kind: FailureRace, Name: "data race", Package: pkg, Detail: p.race}, lang: "go"})
	}
	p.race = nil
}

// subtestsOnly reports a node:test parent that failed only because its
// subtests did.
func subtestsOnly(detail []string) bool {
	for _, l := range detail {
		l = strings.TrimSpace(l)
		if l == "failureType: 'subtestsFailed'" || subtestsRe.MatchString(l) || subtestsRe.MatchString(strings.TrimPrefix(l, "error: ")) {
			return true
		}
	}
	return false
}

// begin starts a failure whose following lines are read in mode m.
func (p *failureParser) begin(e entry, m mode, indent int) {
	p.cur, p.mode, p.indent = &e, m, indent
}

// add appends a line to the current failure's detail, bounded.
func (p *failureParser) add(line string) {
	if len(p.cur.f.Detail) < maxDetailLines {
		p.cur.f.Detail = append(p.cur.f.Detail, cutLine(strings.TrimRight(line, " \t")))
	}
}

// more reports whether line belongs to the current failure (and adds it).
func (p *failureParser) more(line string) bool {
	trim := strings.TrimSpace(line)
	switch p.mode {
	case modeGoTest:
		if trim == "" {
			return true
		}
		if indentOf(line) <= p.indent || strings.HasPrefix(trim, "--- ") || strings.HasPrefix(trim, "=== ") {
			return false
		}
		p.add(line)
		return true
	case modeGoBuild:
		if trim == "" || !goFileLineRe.MatchString(line) && indentOf(line) == 0 && !strings.HasPrefix(line, "too many errors") {
			return false
		}
		p.add(line)
		return true
	case modePanic:
		switch {
		case strings.HasPrefix(line, "FAIL") || strings.HasPrefix(line, "exit status") || strings.HasPrefix(line, "ok "):
			return false
		case trim == "":
			return true
		}
		p.add(line)
		return true
	case modeTAP:
		return p.moreTAP(line, trim)
	case modeSpec:
		if trim == "" {
			return true
		}
		if indentOf(line) <= p.indent {
			return false
		}
		p.add(line)
		return true
	case modeJest:
		switch {
		case trim == "":
			return true
		case strings.HasPrefix(trim, "●") || strings.HasPrefix(trim, "FAIL ") || strings.HasPrefix(trim, "PASS ") || strings.HasPrefix(trim, "Test Suites:") || trim == "Summary of all failing tests":
			return false
		}
		p.add(line)
		return true
	case modeVitest:
		switch {
		case trim == "":
			return true
		case strings.HasPrefix(trim, "FAIL ") || strings.HasPrefix(trim, "⎯") || strings.HasPrefix(trim, "Test Files"):
			return false
		}
		p.add(line)
		return true
	}
	return false
}

// moreTAP reads the YAML block after a "not ok" line: only the keys that
// explain the failure are kept.
func (p *failureParser) moreTAP(line, trim string) bool {
	if !p.yaml {
		switch {
		case trim == "":
			return true
		case trim == "---" && indentOf(line) >= p.indent:
			p.yaml, p.yamlIndent, p.yamlKeep = true, -1, false
			return true
		}
		return false
	}
	switch {
	case trim == "...":
		p.end()
		return true
	case trim == "":
		return true
	}
	in := indentOf(line)
	if p.yamlIndent < 0 {
		p.yamlIndent = in
	}
	if m := yamlKeyRe.FindStringSubmatch(trim); m != nil && in <= p.yamlIndent {
		p.yamlKey, p.yamlKeep, p.yamlKeyLines = m[1], yamlKept[m[1]], 0
		if p.yamlKeep && m[1] != "stack" {
			p.add(line) // dedent (end) aligns it with its block's lines
		}
		return true
	}
	if !p.yamlKeep {
		return true
	}
	limit := yamlLines
	if p.yamlKey == "stack" {
		limit = stackLines
	}
	if p.yamlKeyLines >= limit {
		return true
	}
	p.yamlKeyLines++
	p.add(line)
	return true
}

// start reads a line that belongs to no failure.
func (p *failureParser) start(line string) {
	trim := strings.TrimSpace(line)
	if p.section != "" {
		switch {
		case strings.HasPrefix(line, "E ") || pytestLocRe.MatchString(line):
			if len(p.sections[p.section]) < maxDetailLines {
				p.sections[p.section] = append(p.sections[p.section], cutLine(strings.TrimRight(line, " \t")))
			}
		case strings.HasPrefix(line, "="):
			p.section = ""
		}
	}
	if p.inRace {
		p.raceLine(line)
		return
	}
	if trim == "WARNING: DATA RACE" {
		// The first report a test failure takes is kept; later ones
		// before it are read past.
		p.inRace, p.raceSkip = true, p.race != nil
		if !p.raceSkip {
			p.race, p.raceSections = []string{"WARNING: DATA RACE"}, 0
		}
		return
	}
	if m := goRunRe.FindStringSubmatch(line); m != nil {
		p.vName = m[1]
		return
	}
	if m := goFailRe.FindStringSubmatch(line); m != nil {
		p.vName = ""
		p.begin(entry{f: Failure{Kind: FailureTest, Name: m[2]}, lang: "go"}, modeGoTest, indentOf(line))
		return
	}
	if m := goPkgFailRe.FindStringSubmatch(line); m != nil {
		p.goPackage(m[1], true)
		return
	}
	if goPkgOKRe.MatchString(line) {
		p.goPackage("", false)
		return
	}
	if m := goBuildRe.FindStringSubmatch(line); m != nil {
		pkg := strings.Trim(m[1], "[]") // go vet: "# [pkg]"
		p.begin(entry{f: Failure{Kind: FailureBuild, Name: pkg, Package: pkg}, lang: "go"}, modeGoBuild, 0)
		return
	}
	if rest, ok := strings.CutPrefix(line, "panic: "); ok {
		p.begin(entry{f: Failure{Kind: FailurePanic, Name: cutLine(strings.TrimSpace(rest))}, lang: "go"}, modePanic, 0)
		return
	}
	if m := tapNotOKRe.FindStringSubmatch(line); m != nil {
		if tapSkipRe.MatchString(m[2]) {
			return
		}
		p.begin(entry{f: Failure{Kind: FailureTest, Name: cutLine(strings.TrimSpace(m[2]))}, lang: "tap"}, modeTAP, indentOf(line))
		return
	}
	if strings.Contains(trim, "✖ failing tests:") {
		p.spec = true
		return
	}
	if p.spec {
		if m := specAtRe.FindStringSubmatch(line); m != nil {
			p.specAt = m[1]
			return
		}
		if m := specItemRe.FindStringSubmatch(line); m != nil {
			p.begin(entry{f: Failure{Kind: FailureTest, Name: cutLine(m[2]), Package: p.specAt}, lang: "spec"}, modeSpec, indentOf(line))
			p.specAt = ""
			return
		}
	}
	if m := pytestSumRe.FindStringSubmatch(trim); m != nil {
		p.pytest(m[1], m[2])
		return
	}
	if m := pytestSecRe.FindStringSubmatch(trim); m != nil {
		p.section = m[1]
		return
	}
	if rest, ok := strings.CutPrefix(trim, "FAIL "); ok && strings.Contains(rest, " > ") {
		file, name, _ := strings.Cut(strings.TrimSpace(rest), " > ")
		p.begin(entry{f: Failure{Kind: FailureTest, Name: cutLine(name), Package: file}, lang: "vitest"}, modeVitest, 0)
		return
	}
	if m := jestFileRe.FindStringSubmatch(trim); m != nil && !strings.Contains(line, "\t") {
		p.jestFile = m[1]
		return
	}
	if rest, ok := strings.CutPrefix(trim, "● "); ok && (p.jestFile != "" || strings.Contains(rest, " › ") || rest == "Test suite failed to run") {
		p.begin(entry{f: Failure{Kind: FailureTest, Name: cutLine(strings.TrimSpace(rest)), Package: p.jestFile}, lang: "jest"}, modeJest, 0)
		return
	}
	if p.vName != "" && indentOf(line) > 0 && trim != "" && !strings.HasPrefix(trim, "--- ") {
		if l := p.vLines[p.vName]; len(l) < maxDetailLines && len(p.vLines) < 10*maxFailures {
			p.vLines[p.vName] = append(l, cutLine(strings.TrimSpace(line)))
		}
	}
}

// goPackage reads a Go package's result line: it names the package of the
// Go failures read since the last one; a FAIL line without any is the
// package's own failure.
func (p *failureParser) goPackage(pkg string, failed bool) {
	named := false
	for i := p.pkgStart; i < len(p.out); i++ {
		e := &p.out[i]
		if e.lang == "go" && e.f.Package == "" && pkg != "" {
			e.f.Package = pkg
		}
	}
	for _, e := range p.out {
		if e.lang == "go" && e.f.Package == pkg {
			named = true
		}
	}
	if failed && p.race != nil {
		p.raceFailure(pkg)
		named = true
	}
	p.race, p.inRace = nil, false
	if failed && !named && len(p.out) < maxFailures {
		p.out = append(p.out, entry{f: Failure{Kind: FailurePackage, Name: pkg, Package: pkg}, lang: "go"})
	}
	p.pkgStart = len(p.out)
	p.vLines = map[string][]string{}
}

// pytest adds a line of pytest's short test summary.
func (p *failureParser) pytest(id, msg string) {
	if len(p.out) >= maxFailures {
		return
	}
	file, test, _ := strings.Cut(id, "::")
	f := Failure{Kind: FailureTest, Name: cutLine(id), Package: file}
	if msg = strings.TrimSpace(msg); msg != "" {
		f.Detail = []string{cutLine(msg)}
	}
	p.out = append(p.out, entry{f: f, lang: "pytest", key: test})
}

// finish closes what is open and gives pytest failures their sections.
func (p *failureParser) finish() {
	p.end()
	p.trimRace() // a report the output ends in
	p.raceFailure("")
	for i := range p.out {
		e := &p.out[i]
		if e.lang != "pytest" {
			continue
		}
		for name, lines := range p.sections {
			if strings.ReplaceAll(name, ".", "::") == e.key {
				e.f.Detail = append(e.f.Detail, lines...)
				e.f.Detail = e.f.Detail[:min(len(e.f.Detail), maxDetailLines)]
			}
		}
	}
}

// result drops parents whose failed subtests are listed and failures seen
// twice (the first is kept, with the longer detail).
func (p *failureParser) result() []Failure {
	var out []Failure
	seen := map[string]int{}
	for k, e := range p.out {
		if e.lang == "go" && e.f.Kind == FailureTest && len(e.f.Detail) == 0 && p.hasSubtest(k) {
			continue
		}
		key := e.lang + "\x00" + e.f.Kind + "\x00" + e.f.Package + "\x00" + e.f.Name
		if i, ok := seen[key]; ok {
			if len(e.f.Detail) > len(out[i].Detail) {
				out[i].Detail = e.f.Detail
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, e.f)
	}
	return out
}

// hasSubtest reports whether a failure of a subtest of Go test k is listed.
func (p *failureParser) hasSubtest(k int) bool {
	parent := p.out[k].f
	for _, e := range p.out {
		if e.lang == "go" && e.f.Package == parent.Package && strings.HasPrefix(e.f.Name, parent.Name+"/") {
			return true
		}
	}
	return false
}

// indentOf is the number of spaces and tabs line starts with.
func indentOf(line string) int {
	return len(line) - len(strings.TrimLeft(line, " \t"))
}

// dedent removes the indentation every non-empty line has.
func dedent(lines []string) []string {
	if len(lines) == 0 {
		return nil
	}
	common := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if in := indentOf(l); common < 0 || in < common {
			common = in
		}
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if len(l) >= common && common > 0 {
			l = l[common:]
		}
		out = append(out, l)
	}
	return out
}

// cutLine bounds a line to maxFailureLine bytes, at a rune.
func cutLine(s string) string {
	if len(s) <= maxFailureLine {
		return s
	}
	s = s[:maxFailureLine]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}
