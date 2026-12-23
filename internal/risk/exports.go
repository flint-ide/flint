package risk

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strings"
)

// decl is an exported declaration: its name, how others see it, and its
// 1-based lines.
type decl struct {
	name, sig string
	from, to  int
}

// exports lists what a file exports, in the languages with a notion of it
// (Go, JavaScript and TypeScript, Python). ok is false when they can't be
// told: the text does not parse, or has too many.
func exports(file, text string) (decls []decl, ok bool) {
	switch path.Ext(file) {
	case ".go":
		return goExports(file, text)
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		decls = jsExports(text)
	case ".py":
		decls = pyExports(text)
	}
	if len(decls) > maxDecls {
		return nil, false
	}
	return decls, true
}

// goExports leaves out what other modules can't import: commands and internal
// packages.
func goExports(file, text string) ([]decl, bool) {
	if text == "" || slices.Contains(strings.Split(path.Dir(file), "/"), "internal") {
		return nil, true
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", text, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	if f.Name.Name == "main" {
		return nil, true
	}
	var out []decl
	add := func(name string, at ast.Node, shown any) {
		var sig bytes.Buffer
		if format.Node(&sig, fset, shown) == nil {
			out = append(out, decl{name, strings.Join(strings.Fields(sig.String()), " "), fset.Position(at.Pos()).Line, fset.Position(at.End()).Line})
		}
	}
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			name := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) == 1 {
				recv := receiver(d.Recv.List[0].Type)
				if !ast.IsExported(recv) {
					continue
				}
				name = recv + "." + name
			}
			if ast.IsExported(d.Name.Name) {
				head := *d
				head.Body = nil
				if d.Body != nil { // the signature's lines, not the body's
					add(name, &ast.BadDecl{From: d.Pos(), To: d.Body.Pos()}, &head)
				} else {
					add(name, d, &head)
				}
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if s.Name.IsExported() {
						hidePrivate(s.Type)
						add(s.Name.Name, s, s)
					}
				case *ast.ValueSpec: // the value is not part of what callers compile against
					for _, n := range s.Names {
						if n.IsExported() {
							add(n.Name, s, &ast.ValueSpec{Names: []*ast.Ident{n}, Type: cmpType(s.Type)})
						}
					}
				}
			}
		}
	}
	return out, true
}

// cmpType stands for a type left to the compiler, which format.Node needs.
func cmpType(t ast.Expr) ast.Expr {
	if t == nil {
		return ast.NewIdent("inferred")
	}
	return t
}

func receiver(t ast.Expr) string {
	for {
		switch x := t.(type) {
		case *ast.StarExpr:
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

// hidePrivate drops the unexported fields of a struct type.
func hidePrivate(t ast.Expr) {
	s, ok := t.(*ast.StructType)
	if !ok || s.Fields == nil {
		return
	}
	s.Fields.List = slices.DeleteFunc(s.Fields.List, func(f *ast.Field) bool {
		if len(f.Names) == 0 {
			return !ast.IsExported(receiver(selected(f.Type)))
		}
		f.Names = slices.DeleteFunc(f.Names, func(n *ast.Ident) bool { return !n.IsExported() })
		return len(f.Names) == 0
	})
}

// selected is the name an embedded field goes by: Reader for *io.Reader.
func selected(t ast.Expr) ast.Expr {
	if p, ok := t.(*ast.StarExpr); ok {
		t = p.X
	}
	if s, ok := t.(*ast.SelectorExpr); ok {
		return s.Sel
	}
	return t
}

var (
	jsDecl = regexp.MustCompile(`^\s*export\s+(?:declare\s+)?(default\s+)?(?:abstract\s+)?(?:async\s+)?(function\b\*?|class\b|const\b|let\b|var\b|interface\b|type\b|enum\b|namespace\b)\s*([\w$]*)`)
	jsList = regexp.MustCompile(`^\s*export\s+(?:type\s+)?(\*|\{)`)
	jsRest = regexp.MustCompile(`^\s*export\s+default\b`)
	arrow  = regexp.MustCompile(`^\s*(?:async\s*)?(?:<|\(|[\w$]+\s*=>)`)
)

const (
	// maxDecl and maxDeclBytes bound the text read for one declaration.
	maxDecl      = 200
	maxDeclBytes = 8 << 10
	// maxDecls bounds the declarations of a file: more are not compared.
	maxDecls = 2000
)

// from is the text a declaration on line i is read from.
func from(lines []string, i int) string {
	n := 0
	for j := i; j < min(len(lines), i+maxDecl) && n < maxDeclBytes; j++ {
		n += len(lines[j]) + 1
	}
	var b strings.Builder
	for j := i; b.Len() < n; j++ {
		b.WriteString(lines[j])
		b.WriteByte('\n')
	}
	return b.String()[:min(n, maxDeclBytes)]
}

// jsExports reads export statements. It reads lines, it is no parser: a type
// written in an unusual way may be compared in part.
func jsExports(text string) []decl {
	lines := strings.Split(text, "\n")
	var out []decl
	for i, line := range lines {
		if len(out) > maxDecls {
			break
		}
		if !strings.Contains(line, "export") {
			continue
		}
		rest := from(lines, i)
		add := func(name, sig string) {
			n := strings.Count(strings.TrimRight(sig, "\n"), "\n")
			out = append(out, decl{name, clean(sig), i + 1, i + 1 + n})
		}
		if m := jsDecl.FindStringSubmatch(line); m != nil {
			name := m[3]
			if m[1] != "" || name == "" {
				name = "default"
			}
			switch strings.TrimSuffix(m[2], "*") {
			case "function":
				add(name, callHead(rest))
			case "class", "namespace":
				add(name, until(rest, "{"))
			case "interface", "enum":
				add(name, block(rest))
			case "type":
				add(name, typeAlias(rest))
			default: // the type of a constant, and the parameters of a function in one
				head := until(rest, "=")
				if value := rest[len(head):]; len(value) > 1 && arrow.MatchString(value[1:]) {
					head += callHead(value)
				}
				add(name, head)
			}
		} else if jsList.MatchString(line) {
			if sig := block(rest); strings.Contains(line, "*") {
				add("*", line)
			} else {
				end := i + 1 + strings.Count(sig, "\n")
				for name := range strings.SplitSeq(strings.Trim(sig[strings.Index(sig, "{"):], "{} \n"), ",") {
					if f := strings.Fields(name); len(f) > 0 {
						out = append(out, decl{f[len(f)-1], strings.Join(f, " "), i + 1, end})
					}
				}
			}
		} else if jsRest.MatchString(line) {
			add("default", "export default")
		}
	}
	return out
}

var lineComment = regexp.MustCompile(`(?m)(^|\s)//.*$`)

// clean drops comments, layout and the separators that depend on it.
func clean(sig string) string {
	sig = strings.Join(strings.Fields(lineComment.ReplaceAllString(sig, "")), " ")
	return strings.NewReplacer(", }", " }", ", )", ")", "( ", "(", " )", ")", "; }", " }").Replace(strings.TrimRight(sig, " ;{="))
}

func until(text, stop string) string {
	head, _, _ := strings.Cut(text, stop)
	return head
}

// closing is where the brackets opened first in text are closed again, or the
// end of text.
func closing(text string) int {
	depth := 0
	for i, r := range text {
		switch r {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}

// callHead is a function without its body: the parameters and the return type.
func callHead(text string) string {
	open := strings.IndexByte(text, '(')
	if a := strings.Index(text, "=>"); open < 0 || a >= 0 && a < open { // x => …
		return until(text, "=>")
	}
	end := open + closing(text[open:])
	return text[:end] + returnType(until(text[end:], "\n"))
}

// returnType is the ": T" or "-> T" rest starts with, up to the body.
func returnType(rest string) string {
	if t := strings.TrimSpace(rest); !strings.HasPrefix(t, ":") && !strings.HasPrefix(t, "->") {
		return ""
	}
	depth, last := 0, ':'
	for i, r := range rest {
		switch {
		case depth == 0 && r == '{' && !strings.ContainsRune(":|&", last), depth == 0 && last == '=' && r == '>':
			return strings.TrimRight(rest[:i], "= ")
		case strings.ContainsRune("([{", r):
			depth++
		case strings.ContainsRune(")]}", r):
			depth--
		}
		if r != ' ' {
			last = r
		}
	}
	return rest
}

// block is text up to the end of its first { }.
func block(text string) string {
	open := strings.Index(text, "{")
	if open < 0 {
		return until(text, "\n")
	}
	return text[:open+closing(text[open:])]
}

// typeAlias is text up to the line that ends the type.
func typeAlias(text string) string {
	depth, lines := 0, strings.Split(text, "\n")
	for i, l := range lines {
		for _, r := range l {
			switch r {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
			}
		}
		next := ""
		if i+1 < len(lines) {
			next = strings.TrimSpace(lines[i+1])
		}
		goesOn := strings.HasSuffix(strings.TrimSpace(l), "=") || next != "" && strings.ContainsRune("|&?:", rune(next[0]))
		if depth <= 0 && !goesOn {
			return strings.Join(lines[:i+1], "\n")
		}
	}
	return text
}

var (
	pyDef   = regexp.MustCompile(`^( {4}|\t)?(?:async\s+)?def\s+(\w+)\s*\(`)
	pyClass = regexp.MustCompile(`^class\s+(\w+)`)
)

// pyExports lists the functions, classes and methods without a leading
// underscore.
func pyExports(text string) []decl {
	lines := strings.Split(text, "\n")
	var out []decl
	class := ""
	for i, line := range lines {
		if len(out) > maxDecls {
			break
		}
		if line != "" && !strings.ContainsAny(line[:1], " \t#@)") {
			class = ""
		}
		if m := pyClass.FindStringSubmatch(line); m != nil {
			class = m[1]
			if !strings.HasPrefix(class, "_") {
				out = append(out, decl{class, clean(until(line, ":")), i + 1, i + 1})
			}
			continue
		}
		m := pyDef.FindStringSubmatch(line)
		if m == nil || strings.HasPrefix(m[2], "_") && m[2] != "__init__" || m[1] != "" && (class == "" || strings.HasPrefix(class, "_")) {
			continue
		}
		name := m[2]
		if m[1] != "" {
			name = class + "." + name
		}
		sig := callHead(from(lines, i))
		out = append(out, decl{name, clean(strings.TrimRight(sig, ": ")), i + 1, i + 1 + strings.Count(sig, "\n")})
	}
	return out
}

// movedKey identifies a declaration others still find after it moved to
// another file: in Go, one of the same package.
func movedKey(file string, d decl) string {
	if path.Ext(file) == ".go" {
		return path.Dir(file) + "\x00" + d.name + "\x00" + d.sig
	}
	return ""
}

// movedNames are what the change adds that may be missing elsewhere: exported
// Go declarations (movedKey) and tests (movedTest).
func movedNames(changes []Change) map[string]bool {
	out := map[string]bool{}
	for _, c := range changes {
		if c.Deleted || c.Unread != "" {
			continue
		}
		if IsTest(c.Path) {
			old := testNames(c.OrigOr(), c.Before)
			for name := range testNames(c.Path, c.After) {
				if _, was := old[name]; !was {
					out[movedTest(c.Path, name)] = true
				}
			}
		} else if path.Ext(c.Path) == ".go" {
			decls, _ := exports(c.Path, c.After)
			for _, d := range decls {
				out[movedKey(c.Path, d)] = true
			}
		}
	}
	return out
}
