// Package codenavtest is the test binary standing in for gopls: a small
// language server that reads the Go files of its folder itself and answers
// like gopls does, for the tests of codenav and of package main. A test's
// TestMain calls MaybeRun first. It is only ever linked into test binaries.
package codenavtest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Modes of the fake.
const (
	Full    = "full"
	NoCalls = "nocalls" // no call hierarchy
	Hang    = "hang"    // answers no question about outgoing calls
)

const (
	envMode = "FLINT_FAKE_NAV"
	envLog  = "FLINT_FAKE_NAV_LOG"
)

// Install makes "gopls" on the PATH this fake for the test, and returns a
// function that reads what it was told so far: "start", "open a.go" and
// "close a.go", a line each.
func Install(t testing.TB, mode string) (log func() string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "log")
	script := fmt.Sprintf("#!/bin/sh\n%s=%s %s='%s' exec '%s'\n", envMode, mode, envLog, path, exe)
	if err := os.WriteFile(filepath.Join(dir, "gopls"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(filepath.ListSeparator)+os.Getenv("PATH"))
	return func() string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
}

// Write writes files (path to text) into a new folder and returns it.
func Write(t testing.TB, files map[string]string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// MaybeRun runs the server when the binary was started as one, and does not
// return then.
func MaybeRun() {
	mode := os.Getenv(envMode)
	if mode == "" {
		return
	}
	s := &server{mode: mode}
	s.log("start")
	in := bufio.NewReader(os.Stdin)
	for {
		length := 0
		for {
			line, err := in.ReadString('\n')
			if err != nil {
				os.Exit(0)
			}
			if line = strings.TrimSpace(line); line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				length, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(in, body); err != nil {
			os.Exit(0)
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params params          `json:"params"`
		}
		if json.Unmarshal(body, &m) != nil || m.Method == "" {
			continue
		}
		result, answer := s.handle(m.Method, m.Params)
		if len(m.ID) == 0 || !answer {
			continue
		}
		out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
		fmt.Printf("Content-Length: %d\r\n\r\n%s", len(out), out)
	}
}

type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type span struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

type location struct {
	URI   string `json:"uri"`
	Range span   `json:"range"`
}

type item struct {
	Name           string `json:"name"`
	Kind           int    `json:"kind"`
	URI            string `json:"uri"`
	Range          span   `json:"range"`
	SelectionRange span   `json:"selectionRange"`
}

type params struct {
	RootURI      string `json:"rootUri"`
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position position `json:"position"`
	Item     item     `json:"item"`
	Query    string   `json:"query"`
}

type server struct {
	mode string
	root string
	fset *token.FileSet
	decl []decl
	uses []use
}

// decl is a function, a method or an interface's method.
type decl struct {
	item
	owner     string // its type
	container string // of an interface's method: the interface
	outer     span   // the interface
}

// use is a place a function is named at.
type use struct {
	name   string
	method bool // named through a value: x.Name
	call   bool
	at     location
	in     int // index of the declaration around it, -1 for none
}

func (s *server) log(line string) {
	f, err := os.OpenFile(os.Getenv(envLog), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		fmt.Fprintln(f, line)
		f.Close()
	}
}

func path(uri string) string {
	u, _ := url.Parse(uri)
	return u.Path
}

func (s *server) at(from, to token.Pos) location {
	a, b := s.fset.Position(from), s.fset.Position(to)
	return location{(&url.URL{Scheme: "file", Path: a.Filename}).String(), span{position{a.Line - 1, a.Column - 1}, position{b.Line - 1, b.Column - 1}}}
}

// load parses the folder's files.
func (s *server) load() {
	if s.fset != nil {
		return
	}
	s.fset = token.NewFileSet()
	add := func(name *ast.Ident, all ast.Node, kind int, owner, container string, outer span) int {
		sel, body := s.at(name.Pos(), name.End()), s.at(all.Pos(), all.End())
		s.decl = append(s.decl, decl{item{name.Name, kind, sel.URI, body.Range, sel.Range}, owner, container, outer})
		return len(s.decl) - 1
	}
	_ = filepath.WalkDir(s.root, func(p string, _ os.DirEntry, _ error) error {
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		file, err := parser.ParseFile(s.fset, p, nil, 0)
		if err != nil {
			return nil
		}
		for _, d := range file.Decls {
			in := -1
			if fn, ok := d.(*ast.FuncDecl); ok {
				kind, owner := 12, ""
				if fn.Recv != nil {
					t := fn.Recv.List[0].Type
					if star, ok := t.(*ast.StarExpr); ok {
						t = star.X
					}
					kind, owner = 6, t.(*ast.Ident).Name
				}
				in = add(fn.Name, fn, kind, owner, "", span{})
			}
			ast.Inspect(d, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.TypeSpec:
					if t, ok := n.Type.(*ast.InterfaceType); ok {
						for _, m := range t.Methods.List {
							add(m.Names[0], m, 6, "", n.Name.Name, s.at(n.Pos(), n.End()).Range)
						}
						return false
					}
				case *ast.CallExpr:
					switch fun := n.Fun.(type) {
					case *ast.Ident:
						s.uses = append(s.uses, use{fun.Name, false, true, s.at(fun.Pos(), fun.End()), in})
						for _, a := range n.Args {
							s.value(a, in)
						}
						return true
					case *ast.SelectorExpr:
						s.uses = append(s.uses, use{fun.Sel.Name, true, true, s.at(fun.Sel.Pos(), fun.Sel.End()), in})
					}
				case *ast.KeyValueExpr:
					s.value(n.Value, in)
				}
				return true
			})
		}
		return nil
	})
}

func (s *server) value(e ast.Expr, in int) {
	if id, ok := e.(*ast.Ident); ok {
		s.uses = append(s.uses, use{id.Name, false, false, s.at(id.Pos(), id.End()), in})
	}
}

// meant are the declarations a use names: the interface's method when there
// is one.
func (s *server) meant(u use) []int {
	var out []int
	for i, d := range s.decl {
		if d.Name == u.name && u.method == (d.Kind == 6) {
			if d.container != "" {
				return []int{i}
			}
			out = append(out, i)
		}
	}
	return out
}

func (s *server) find(uri string, pos position) int {
	hit := func(r span) bool {
		return r.Start.Line == pos.Line && r.Start.Character <= pos.Character && pos.Character <= r.End.Character
	}
	for i, d := range s.decl {
		if d.URI == uri && hit(d.SelectionRange) {
			return i
		}
	}
	for _, u := range s.uses {
		if u.at.URI == uri && hit(u.at.Range) {
			if m := s.meant(u); len(m) > 0 {
				return m[0]
			}
		}
	}
	return -1
}

func (s *server) handle(method string, p params) (result any, answer bool) {
	name := filepath.Base(path(p.TextDocument.URI))
	switch method {
	case "initialize":
		s.root = path(p.RootURI)
		caps := map[string]any{"documentSymbolProvider": true, "workspaceSymbolProvider": true, "implementationProvider": true, "referencesProvider": true, "definitionProvider": true}
		if s.mode != NoCalls {
			caps["callHierarchyProvider"] = true
		}
		return map[string]any{"capabilities": caps}, true
	case "textDocument/didOpen":
		s.log("open " + name)
	case "textDocument/didClose":
		s.log("close " + name)
	case "exit":
		os.Exit(0)
	case "textDocument/documentSymbol":
		s.load()
		return s.symbols(p.TextDocument.URI), true
	case "workspace/symbol":
		s.load()
		out := []any{}
		for _, d := range s.decl {
			if strings.Contains(strings.ToLower(d.Name), strings.ToLower(p.Query)) {
				out = append(out, map[string]any{"name": d.Name, "kind": d.Kind, "location": location{d.URI, d.SelectionRange}})
			}
		}
		return out, true
	case "textDocument/prepareCallHierarchy", "textDocument/implementation", "textDocument/references", "textDocument/definition":
		s.load()
		if i := s.find(p.TextDocument.URI, p.Position); i >= 0 {
			return s.about(method, i), true
		}
	case "callHierarchy/outgoingCalls", "callHierarchy/incomingCalls":
		if s.mode == Hang && method == "callHierarchy/outgoingCalls" {
			return nil, false
		}
		s.load()
		return s.calls(s.find(p.Item.URI, p.Item.SelectionRange.Start), method == "callHierarchy/outgoingCalls"), true
	}
	return nil, true
}

func (s *server) about(method string, i int) any {
	d := s.decl[i]
	out := []location{}
	switch method {
	case "textDocument/prepareCallHierarchy":
		return []item{d.item}
	case "textDocument/definition":
		out = append(out, location{d.URI, d.SelectionRange})
	case "textDocument/implementation": // a type's method is answered with the interface's, as gopls does
		for _, o := range s.decl {
			if o.Name == d.Name && o.Kind == 6 && (o.container == "") != (d.container == "") {
				out = append(out, location{o.URI, o.SelectionRange})
			}
		}
	default:
		for _, u := range s.uses {
			if slices.Contains(s.meant(u), i) {
				out = append(out, u.at)
			}
		}
	}
	return out
}

func (s *server) calls(of int, outgoing bool) any {
	type call struct {
		From       *item  `json:"from,omitempty"`
		To         *item  `json:"to,omitempty"`
		FromRanges []span `json:"fromRanges"`
	}
	calls := map[int]*call{}
	var order []int
	for _, u := range s.uses {
		if !u.call || u.in < 0 {
			continue
		}
		for _, m := range s.meant(u) {
			other := u.in
			if outgoing {
				other = m
			}
			// Callers of a type's method include those of the interface's.
			through := s.decl[m].container != "" && s.decl[of].Kind == 6 && s.decl[m].Name == s.decl[of].Name
			if outgoing && u.in != of || !outgoing && m != of && !through {
				continue
			}
			if calls[other] == nil {
				c := &call{}
				if outgoing {
					c.To = &s.decl[other].item
				} else {
					c.From = &s.decl[other].item
				}
				calls[other] = c
				order = append(order, other)
			}
			calls[other].FromRanges = append(calls[other].FromRanges, u.at.Range)
		}
	}
	out := []*call{}
	for _, i := range order {
		out = append(out, calls[i])
	}
	return out
}

func (s *server) symbols(uri string) any {
	type symbol struct {
		Name           string    `json:"name"`
		Kind           int       `json:"kind"`
		Range          span      `json:"range"`
		SelectionRange span      `json:"selectionRange"`
		Children       []*symbol `json:"children,omitempty"`
	}
	out := []*symbol{}
	interfaces := map[string]*symbol{}
	for _, d := range s.decl {
		if d.URI != uri {
			continue
		}
		sym := &symbol{Name: d.Name, Kind: d.Kind, Range: d.Range, SelectionRange: d.SelectionRange}
		switch {
		case d.owner != "":
			sym.Name = "(*" + d.owner + ")." + d.Name
		case d.container != "":
			in := interfaces[d.container]
			if in == nil {
				in = &symbol{Name: d.container, Kind: 11, Range: d.outer, SelectionRange: span{d.outer.Start, d.outer.Start}}
				interfaces[d.container] = in
				out = append(out, in)
			}
			in.Children = append(in.Children, sym)
			continue
		}
		out = append(out, sym)
	}
	return out
}
