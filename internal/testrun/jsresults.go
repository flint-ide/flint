package testrun

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// JSParser reads the results of jest and vitest (js/report.cjs): lines of JSON
// after a record separator, between the runner's own output, which the console
// shows as is. The tree has a node per test file, its suites and tests.
type JSParser struct {
	dir string
	// real is dir as the runner reports it, without symbolic links.
	real string
	// wanted matches the full names of the tests the run is limited to; nil: all.
	wanted *regexp.Regexp
	nodes  map[string]*Node
	// files are the ids of the top nodes, inside the ids below each, in the
	// order they came.
	files  []string
	inside map[string][]string
	// errors counts the ones that belong to no test file.
	errors int
	// nodeID: tests are named as pytest does, file::suite::test.
	nodeID bool
}

// NewJSParser creates a parser; dir is the package directory and wanted the
// pattern of the tests the run is limited to ("" for all). Such a run reports
// the other tests of its files as skipped, which are left out.
func NewJSParser(dir, wanted string) *JSParser {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		real = dir
	}
	p := &JSParser{dir: dir, real: real, nodes: map[string]*Node{}, inside: map[string][]string{}}
	if wanted != "" {
		p.wanted = regexp.MustCompile(wanted) // of quoted names: always valid
	}
	return p
}

const recordSeparator = 0x1e

type jsMessage struct {
	// Kind is "file" (it starts), "case" (a test's result), "suite" (a suite
	// that failed by itself), "done" (a file's result) or "error" (one outside
	// any test).
	Kind string `json:"kind"`
	File string `json:"file"`
	// Project names the jest or vitest project; a file can run in several.
	Project string `json:"project"`
	// Path is the suites' names and the test's.
	Path   []string `json:"path"`
	Status Status   `json:"status"`
	Ms     float64  `json:"ms"`
	Note   string   `json:"note"`
	Error  string   `json:"error"`
	At     *struct {
		File   string `json:"file"`
		Line   int    `json:"line"`
		Column int    `json:"column"`
	} `json:"at"`
	// Again marks another attempt of the last test of that name.
	Again bool `json:"again"`
}

// Line implements Parser.
func (p *JSParser) Line(line []byte) ([]byte, []Node) {
	// A test may have written the start of a line just before.
	text, record, found := bytes.Cut(line, []byte{recordSeparator})
	if !found {
		return nil, nil
	}
	var m jsMessage
	if err := json.Unmarshal(record, &m); err != nil {
		return nil, nil
	}
	return append([]byte{}, text...), p.message(m)
}

func (p *JSParser) message(m jsMessage) []Node {
	switch m.Kind {
	case "file":
		if p.wanted != nil {
			return nil // shown once one of the wanted tests is in it
		}
		_, updates := p.parents(m, nil)
		return updates
	case "case":
		if len(m.Path) == 0 || m.Status == Skipped && p.wanted != nil && !p.wanted.MatchString(strings.Join(m.Path, " ")) {
			return nil
		}
		parent, updates := p.parents(m, m.Path[:len(m.Path)-1])
		n := p.test(parent, m)
		n.Status, n.ElapsedMs, n.Output, n.Location = m.Status, m.Ms, m.Note, p.location(m)
		switch m.Status {
		case Failed:
			n.Output = p.output(m)
		case Passed, Skipped:
		default:
			n.Status = Skipped
		}
		return append(updates, *n)
	case "suite":
		n, updates := p.parents(m, m.Path)
		n.Status, n.Output, n.Location = Failed, p.output(m), p.location(m)
		return append(updates, *n)
	case "done":
		return p.done(m)
	case "error":
		p.errors++
		name := "Error outside the tests"
		if p.errors > 1 {
			name += fmt.Sprintf(" (%d)", p.errors)
		}
		n := p.add(name, Node{ID: name, Name: name, Kind: KindPackage, Dir: p.dir, Status: Failed, Output: p.output(m), Location: p.location(m)})
		return []Node{*n}
	}
	return nil
}

// parents returns the node of the message's file, or of the suite at path in
// it, adding the missing ones.
func (p *JSParser) parents(m jsMessage, path []string) (*Node, []Node) {
	var updates []Node
	file := p.local(m.File)
	id := p.fileID(m)
	top := id
	n := p.nodes[id]
	if n == nil {
		n = p.add(top, Node{ID: id, Name: id, Kind: KindPackage, File: file, Dir: p.dir, Status: Running})
		updates = append(updates, *n)
	}
	for i, name := range path {
		id += " › " + name
		child := p.nodes[id]
		if child == nil {
			child = p.add(top, Node{ID: id, Parent: n.ID, Name: name, Kind: KindSuite, Test: p.testName(m, path[:i+1]), File: file, Dir: p.dir, Status: Running})
			updates = append(updates, *child)
		}
		n = child
	}
	return n, updates
}

// test returns the node for a test's result: names can repeat in a file.
func (p *JSParser) test(parent *Node, m jsMessage) *Node {
	name := m.Path[len(m.Path)-1]
	base := parent.ID + " · " + name // not the id of a suite with this name
	id := base
	for i := 2; p.nodes[id] != nil; i++ {
		next := fmt.Sprintf("%s (%d)", base, i)
		if m.Again && p.nodes[next] == nil {
			return p.nodes[id]
		}
		id = next
	}
	return p.add(p.fileID(m), Node{ID: id, Parent: parent.ID, Name: name, Kind: KindTest, Test: p.testName(m, m.Path), File: parent.File, Dir: p.dir})
}

// testName is what a rerun selects the suite or test at path by.
func (p *JSParser) testName(m jsMessage, path []string) string {
	if p.nodeID {
		return p.fileID(m) + "::" + strings.Join(path, "::")
	}
	return strings.Join(path, " ")
}

func (p *JSParser) add(top string, n Node) *Node {
	p.nodes[n.ID] = &n
	if n.ID == top {
		p.files = append(p.files, top)
	} else {
		p.inside[top] = append(p.inside[top], n.ID)
	}
	return &n
}

func (p *JSParser) done(m jsMessage) []Node {
	file := p.nodes[p.fileID(m)]
	if file == nil && p.wanted != nil && m.Status != Failed {
		return nil // none of the wanted tests was in it
	}
	var updates []Node
	if file == nil {
		file, _ = p.parents(m, nil)
	}
	file.Status, file.ElapsedMs, file.Output, file.Location = m.Status, m.Ms, p.output(m), p.location(m)
	updates = append(updates, *file)
	// Suites take their status from what is in them, which came after them.
	children := map[string][]Status{}
	for _, id := range slices.Backward(p.inside[file.ID]) {
		n := p.nodes[id]
		if n.Kind == KindSuite && n.Status == Running {
			n.Status = suiteStatus(children[n.ID])
			updates = append(updates, *n)
		}
		children[n.Parent] = append(children[n.Parent], n.Status)
	}
	return updates
}

func suiteStatus(children []Status) Status {
	status := Skipped
	for _, s := range children {
		if s == Failed {
			return Failed
		}
		if s == Passed {
			status = Passed
		}
	}
	return status
}

func (p *JSParser) fileID(m jsMessage) string {
	id := p.local(m.File)
	if rel, err := filepath.Rel(p.dir, id); err == nil {
		id = filepath.ToSlash(rel)
	}
	if m.Project != "" {
		id += " [" + m.Project + "]"
	}
	return id
}

// local is path as Flint opened the project, when a link leads there.
func (p *JSParser) local(path string) string {
	path = filepath.FromSlash(path)
	if p.real == p.dir || !within(path, p.real) {
		return path
	}
	rel, err := filepath.Rel(p.real, path)
	if err != nil {
		return path
	}
	return filepath.Join(p.dir, rel)
}

var ansiCode = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func (p *JSParser) output(m jsMessage) string {
	return capOutput(strings.TrimSpace(ansiCode.ReplaceAllString(m.Error, "")))
}

func (p *JSParser) location(m jsMessage) *Location {
	if m.At == nil || m.At.Line <= 0 {
		return nil
	}
	path := existingPath(p.local(m.At.File))
	if path == "" {
		return nil
	}
	return &Location{Path: path, Line: m.At.Line, Column: max(m.At.Column, 0)}
}

// Finish implements Parser.
func (p *JSParser) Finish(exitCode int, stopped bool) []Node {
	var updates []Node
	for _, file := range p.files {
		for _, id := range append([]string{file}, p.inside[file]...) {
			if n := p.nodes[id]; n.Status == Running {
				n.Status = unfinished(exitCode, stopped)
				updates = append(updates, *n)
			}
		}
	}
	return updates
}
