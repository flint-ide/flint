package codenav

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/internal/codenav/codenavtest"
	"flint/internal/lsp"
)

func TestMain(m *testing.M) {
	codenavtest.MaybeRun()
	os.Exit(m.Run())
}

var demo = map[string]string{
	"main.go": `package main

func main() {
	s := &Shop{}
	s.Open()
	register(late)
}

func register(f func()) {}

func late() { unused() }

func unused() {}
`,
	"shop/shop.go": `package shop

type Store interface {
	Save(order string)
}

type Shop struct{ store Store }

func (s *Shop) Open() {
	checkout(s.store)
}

func checkout(store Store) {
	store.Save("a")
	store.Save("b")
}
`,
	"shop/disk.go": `package shop

type Disk struct{}

func (d *Disk) Save(order string) { write(order) }

type Memory struct{}

func (m *Memory) Save(order string) {}

func write(line string) {}
`,
	"notes.txt": "checkout\n",
}

func nav(t *testing.T, mode, root string, change ...func(*Folder)) (*Nav, *lsp.Manager, func() string) {
	t.Helper()
	log := codenavtest.Install(t, mode)
	m := lsp.NewManager()
	t.Cleanup(m.Shutdown)
	f := Folder{Root: root, Server: root}
	for _, fn := range change {
		fn(&f)
	}
	n, err := New(m, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.Close)
	return n, m, log
}

func TestAsk(t *testing.T) {
	root := codenavtest.Write(t, demo)
	n, _, _ := nav(t, codenavtest.Full, root)
	for _, tt := range []struct {
		query, symbol, file string
		limit               int
		want                string
	}{
		{Definition, "checkout", "", 0, "definition: 1\nshop/shop.go:13  checkout  func checkout(store Store) {"},
		{Definition, "Save", "", 0, "definition: 3\nshop/disk.go:5  Disk.Save  func (d *Disk) Save(order string) { write(order) }\n" +
			"shop/disk.go:9  Memory.Save  func (m *Memory) Save(order string) {}\nshop/shop.go:4  Store.Save  Save(order string)"},
		{Definition, "shop.Shop.Open", "", 0, "definition: 1\nshop/shop.go:9  Shop.Open  func (s *Shop) Open() {"},
		{Definition, "(*Disk).Save", "", 0, "definition: 1\nshop/disk.go:5  Disk.Save  func (d *Disk) Save(order string) { write(order) }"},
		{Definition, "shop/shop.go:14", "", 0, "definition: 1\nshop/shop.go:13  checkout  func checkout(store Store) {"},
		{Usages, "checkout", "", 0, "shop/shop.go:13  checkout  func checkout(store Store) {\nusages: 1\nshop/shop.go:10  Shop.Open  checkout(s.store)"},
		{Usages, "Store.Save", "", 1, "shop/shop.go:4  Store.Save  Save(order string)\nusages: 2\nshop/shop.go:14  checkout  store.Save(\"a\")\n… cut: 1 more"},
		{Implementations, "Store.Save", "", 0, "shop/shop.go:4  Store.Save  Save(order string)\nimplementations: 2\n" +
			"shop/disk.go:5  Disk.Save  func (d *Disk) Save(order string) { write(order) }\nshop/disk.go:9  Memory.Save  func (m *Memory) Save(order string) {}"},
		{Callers, "Store.Save", "", 0, "shop/shop.go:4  Store.Save  Save(order string)\ncallers: 1\nshop/shop.go:14  checkout  store.Save(\"a\")  (+1 more)"},
		{Calls, "checkout", "shop/shop.go", 0, "shop/shop.go:13  checkout  func checkout(store Store) {\ncalls: 1\nshop/shop.go:14  Store.Save (shop/shop.go:4)  store.Save(\"a\")  (+1 more)"},
		{Calls, "unused", "", 0, "main.go:13  unused  func unused() {}\ncalls: the language server knows none"},
		{Symbols, "shop/disk.go", "", 0, "symbols: 3\nshop/disk.go:5  Disk.Save  func (d *Disk) Save(order string) { write(order) }\n" +
			"shop/disk.go:9  Memory.Save  func (m *Memory) Save(order string) {}\nshop/disk.go:11  write  func write(line string) {}"},
		{Symbols, "check", "", 0, "symbols: 1\nshop/shop.go:13  checkout  func checkout(store Store) {"},
	} {
		a, err := n.Ask(t.Context(), tt.query, tt.symbol, tt.file, tt.limit)
		if err != nil {
			t.Errorf("%s %s: %v", tt.query, tt.symbol, err)
		} else if a.String() != tt.want {
			t.Errorf("%s %s:\n%s\nwant\n%s", tt.query, tt.symbol, a, tt.want)
		}
	}
}

func TestAskRefuses(t *testing.T) {
	root := codenavtest.Write(t, demo)
	outside := codenavtest.Write(t, map[string]string{"secret.go": "package p\n\nfunc checkout() {}\n"})
	for _, link := range []struct{ to, name string }{{filepath.Join(outside, "secret.go"), "link.go"}, {outside, "linked"}} {
		if err := os.Symlink(link.to, filepath.Join(root, link.name)); err != nil {
			t.Skip(err)
		}
	}
	n, _, log := nav(t, codenavtest.Full, root)
	for _, tt := range []struct {
		query, symbol, file string
		limit               int
		want                string
	}{
		{"rename", "x", "", 0, "query is one of"},
		{Usages, "", "", 0, "name a symbol"},
		{Usages, "a b", "", 0, "not the name of a symbol"},
		{Usages, "--flag", "", 0, "not the name of a symbol"},
		{Usages, "checkout", "", 1000, "limit is between"},
		{Usages, strings.Repeat("x", 400), "", 0, "not the name"},
		{Usages, "nowhere", "", 0, "contains nowhere"},
		{Usages, "order", "", 0, "no declaration of order found"},
		{Usages, "Save", "", 0, "3 symbols are called Save"},
		{Usages, "main.go", "", 0, "main.go is a file"},
		{Usages, "main.go:0", "", 0, "lines count from 1"},
		{Usages, "main.go:99", "", 0, "main.go has no line 99"},
		{Usages, "main.go:2", "", 0, "is in no function"},
		{Usages, "main.go:checkout", "", 0, "main.go declares no checkout"},
		{Symbols, "../x.go", "", 0, "is outside the folder"},
		{Symbols, filepath.Join(outside, "secret.go"), "", 0, "is outside the folder"},
		{Symbols, "link.go", "", 0, "is outside the folder"},
		{Definition, "linked/secret.go:3", "", 0, "is outside the folder"},
		{Definition, "checkout", "link.go", 0, "is outside the folder"},
		{Symbols, "notes.txt", "", 0, "notes.txt has no language server"},
	} {
		_, err := n.Ask(t.Context(), tt.query, tt.symbol, tt.file, tt.limit)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s %q in %q: %v, want %q", tt.query, tt.symbol, tt.file, err, tt.want)
		}
	}
	if strings.Contains(log(), "secret.go") || strings.Contains(log(), "link") {
		t.Errorf("a file outside the folder was opened:\n%s", log())
	}
}

func TestFindPath(t *testing.T) {
	root := codenavtest.Write(t, demo)
	n, _, _ := nav(t, codenavtest.Full, root)
	p, err := n.FindPath(t.Context(), End{Symbol: "main"}, End{Symbol: "write"}, DefaultLimits, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `main reaches write:
main  main.go:3
  → Shop.Open (shop/shop.go:9)  called at main.go:5  s.Open()
    → checkout (shop/shop.go:13)  called at shop/shop.go:10  checkout(s.store)
      → Store.Save (shop/shop.go:4)  called at shop/shop.go:14  store.Save("a")
        → may call Disk.Save  shop/disk.go:5
          → write (shop/disk.go:11)  called at shop/disk.go:5  func (d *Disk) Save(order string) { write(order) }`
	if p.String() != want {
		t.Errorf("path:\n%s\nwant:\n%s", p, want)
	}
	if step := p.Chains[0][3]; step.More != 1 || step.Site.Path != filepath.Join(root, "shop", "shop.go") || step.Site.Range.Start != (lsp.Position{Line: 13, Character: 7}) {
		t.Errorf("step = %+v, site %+v", step, step.Site)
	}

	// A second way repeats only what differs.
	p.Chains = append(p.Chains, slices.Concat(p.Chains[0][:4], []Step{{Name: "Memory.Save", Path: "shop/disk.go", Line: 9, MayCall: true}}))
	if text, more := p.String(), "\n        or → may call Memory.Save  shop/disk.go:9"; text != want+more {
		t.Errorf("two chains:\n%s", text)
	}

	// The end given as the editor's position: on the call of checkout.
	at := lsp.Position{Line: 9, Character: 3}
	p, err = n.FindPath(t.Context(), End{File: filepath.Join(root, "shop", "shop.go"), Pos: &at}, End{Symbol: "Disk.Save"}, DefaultLimits, nil)
	if err != nil || len(p.Chains) != 1 || p.From.Name != "checkout" || !p.Chains[0][2].MayCall || p.Chains[0][0].EndLine != 16 {
		t.Errorf("path = %+v, %v", p, err)
	}
	// Where a declaration starts, with the name.
	start := lsp.Position{Line: 12}
	p, err = n.FindPath(t.Context(), End{File: filepath.Join(root, "shop", "shop.go"), Pos: &start, Symbol: "checkout"}, End{Symbol: "Disk.Save"}, DefaultLimits, nil)
	if err != nil || p.From.Name != "checkout" {
		t.Errorf("path = %+v, %v", p, err)
	}
}

func TestFindPathSaysWhereItEnds(t *testing.T) {
	root := codenavtest.Write(t, demo)
	n, _, _ := nav(t, codenavtest.Full, root)
	p, err := n.FindPath(t.Context(), End{Symbol: "main"}, End{Symbol: "unused"}, DefaultLimits, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"No chain of calls found from main to unused",
		"main.go:6  late is used as a value in main; who calls it from there can't be told.",
		"The calls from main get as far as main:",
		"This doesn't mean there is no way",
	} {
		if !strings.Contains(p.String(), want) {
			t.Errorf("no %q in\n%s", want, p)
		}
	}
	for _, tt := range []struct{ from, to, want string }{
		{"main", "Save", "3 symbols are called Save"},
		{"main", "nowhere", "target: no file"},
		{"Shop", "main", "start: no declaration of Shop"},
		{"main", "main.go:4", "both ends are main"},
	} {
		if _, err := n.FindPath(t.Context(), End{Symbol: tt.from}, End{Symbol: tt.to}, DefaultLimits, nil); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s to %s: %v", tt.from, tt.to, err)
		}
	}
}

func TestFindPathWithoutAnswers(t *testing.T) {
	root := codenavtest.Write(t, demo)
	t.Run("no call hierarchy", func(t *testing.T) {
		n, _, _ := nav(t, codenavtest.NoCalls, root)
		if _, err := n.FindPath(t.Context(), End{Symbol: "main"}, End{Symbol: "write"}, DefaultLimits, nil); err == nil || !strings.Contains(err.Error(), "call hierarchy") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("time", func(t *testing.T) {
		n, _, _ := nav(t, codenavtest.Hang, root)
		limits := DefaultLimits
		limits.Time = 300 * time.Millisecond
		p, err := n.FindPath(t.Context(), End{Symbol: "main"}, End{Symbol: "unused"}, limits, nil)
		if err != nil || len(p.Chains) != 0 || !slices.ContainsFunc(p.Notes, func(s string) bool { return strings.Contains(s, "stopped after") }) {
			t.Errorf("path = %+v, %v", p, err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		n, _, _ := nav(t, codenavtest.Hang, root)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(300*time.Millisecond, cancel)
		if _, err := n.FindPath(ctx, End{Symbol: "main"}, End{Symbol: "unused"}, DefaultLimits, nil); !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

// A question starts a server only where it may, and leaves nothing open.
func TestServers(t *testing.T) {
	root := codenavtest.Write(t, demo)
	t.Run("may not start", func(t *testing.T) {
		n, m, log := nav(t, codenavtest.Full, root, func(f *Folder) { f.NoStart = "a confined agent may have written to this folder" })
		if n.Available() {
			t.Error("available")
		}
		if _, err := n.Ask(t.Context(), Usages, "checkout", "", 0); !errors.Is(err, lsp.ErrNotRunning) || !strings.Contains(err.Error(), "confined agent") {
			t.Errorf("err = %v", err)
		}
		if log() != "" {
			t.Errorf("a server started:\n%s", log())
		}
		path := filepath.Join(root, "main.go")
		m.Open(root, path, demo["main.go"]) // the user does
		if !n.Available() {
			t.Error("not available with a running server")
		}
		if _, err := n.Ask(t.Context(), Usages, "checkout", "", 0); err != nil {
			t.Error(err)
		}
	})
	t.Run("restricted", func(t *testing.T) {
		n, m, log := nav(t, codenavtest.Full, root)
		m.Trusted = func(string) bool { return false }
		if _, err := n.Ask(t.Context(), Usages, "checkout", "", 0); !errors.Is(err, lsp.ErrRestricted) || n.Available() || log() != "" {
			t.Errorf("err = %v, log %q", err, log())
		}
	})
	t.Run("not readable", func(t *testing.T) {
		n, _, log := nav(t, codenavtest.Full, root, func(f *Folder) {
			f.Allowed = func(path string) error {
				if filepath.Base(filepath.Dir(path)) == "shop" {
					return errors.New("not that one")
				}
				return nil
			}
		})
		if _, err := n.Ask(t.Context(), Symbols, "shop/shop.go", "", 0); err == nil || err.Error() != "not that one" {
			t.Errorf("err = %v", err)
		}
		a, err := n.Ask(t.Context(), Calls, "main", "", 0)
		if err != nil || a.Outside != 1 || strings.Contains(a.String(), "shop") || strings.Contains(log(), "shop") {
			t.Errorf("answer = %s, %v\n%s", a, err, log())
		}
	})
	t.Run("closes its files", func(t *testing.T) {
		n, _, log := nav(t, codenavtest.Full, root)
		if _, err := n.Ask(t.Context(), Usages, "checkout", "", 0); err != nil {
			t.Fatal(err)
		}
		n.Close()
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if opened := strings.Count(log(), "open "); opened > 0 && strings.Count(log(), "close ") == opened {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("log:\n%s", log())
			}
		}
	})
}

func TestParse(t *testing.T) {
	for _, tt := range []struct {
		symbol, file string
		want         question
	}{
		{"Open", "", question{names: []string{"Open"}}},
		{"Manager.Open", "", question{names: []string{"Manager", "Open"}}},
		{"(*Manager).Open", "", question{names: []string{"Manager", "Open"}}},
		{"store::Disk::save()", "", question{names: []string{"store", "Disk", "save"}}},
		{"a/b.go:12", "", question{file: "a/b.go", line: 12}},
		{"a/b.go:12:7", "", question{file: "a/b.go", line: 12, col: 7}},
		{"a/b.go:Open", "", question{file: "a/b.go", names: []string{"Open"}}},
		{"a/b.go:(*T).Open", "", question{file: "a/b.go", names: []string{"T", "Open"}}},
		{"a/b.go", "", question{file: "a/b.go"}},
		{"b.go", "", question{file: "b.go"}},
		{"Open", "b.go", question{file: "b.go", names: []string{"Open"}}},
		{"", "b.go", question{file: "b.go"}},
	} {
		got, err := parse(tt.symbol, tt.file)
		if err != nil || got.file != tt.want.file || got.line != tt.want.line || got.col != tt.want.col || !slices.Equal(got.names, tt.want.names) {
			t.Errorf("parse(%q, %q) = %+v, %v", tt.symbol, tt.file, got, err)
		}
	}
}

func TestImportsAndCalls(t *testing.T) {
	lines := strings.Split("import {\n  a,\n  b,\n} from './x'\nconst t = { a, b }\nexport { a }\na(1)\n a (1)\nq = a", "\n")
	for i, want := range []bool{true, true, true, true, false, true, false, false, false} {
		if got := isImport(lines, i); got != want {
			t.Errorf("isImport %q = %v", lines[i], got)
		}
	}
	for i, end := range map[int]int{6: 1, 7: 2} {
		if !calledAt(lines, lsp.Position{Line: i, Character: end}) {
			t.Errorf("%q is no call", lines[i])
		}
	}
	if calledAt(lines, lsp.Position{Line: 8, Character: 5}) {
		t.Error("a value is a call")
	}
	if from16("aé😀b", 4) != "b" || word("x.näme(", 4) != "näme" {
		t.Error("UTF-16 offsets")
	}
}
