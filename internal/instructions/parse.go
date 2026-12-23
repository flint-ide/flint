package instructions

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf16"
)

// mention is something a file says that can be looked up: a path, or a name a
// script runner knows.
type mention struct {
	line     int
	from, to int // UTF-16 columns
	kind     Kind
	text     string
	// name is what to look up: a slash path, or a target, script or task.
	name string
	// dirs are the folders a path may be relative to.
	dirs []string
	// runner is "make", "npm" or "task", "" for a path.
	runner string
}

// maxLine leaves out lines nobody wrote by hand.
const maxLine = 4 << 10

var (
	codeSpan = regexp.MustCompile("(`+)([^`]+)(`+)")
	fence    = regexp.MustCompile("^ {0,3}(?:```+|~~~+)[ \t]*([A-Za-z-]*)")
	inline   = regexp.MustCompile(`\]\(\s*<?([^)\s>]+)>?(?:\s+["'][^)]*)?\)`)
	refLink  = regexp.MustCompile(`^ {0,3}\[[^\]]+\]:\s+<?([^\s>]+)`)
	// imported is Claude Code's way to include another file.
	imported = regexp.MustCompile(`(?:^|\s)@((?:[\w.-]+/)*[\w.-]+\.md)\b`)
	scheme   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	// aside is a sentence that may well name what isn't there: an example,
	// something to make, something that is gone.
	aside = regexp.MustCompile(`(?i)\b(e\.g|examples?|such as|for instance|removed?|deleted?|renamed|no longer|(do|does|did)(n't| not)|creates?|generate[sd]?|writes?|outputs?)\b`)

	repoPath = regexp.MustCompile(`^(?:\./)?[A-Za-z0-9_.@+-]+(?:/[A-Za-z0-9_.@+-]+)+/?$`)
	position = regexp.MustCompile(`(?::\d+){1,2}(?:-\d+)?$|#L\d+.*$`)
	madeUp   = regexp.MustCompile(`(?i)^(foo|bar|baz|qux|x+|n+|yyyy.*|example.*|your.*|my[-_].*|some.*|name|path|file(name)?|dir)$`)
	goal     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	script   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_:.-]*$`)
	// subcommand is another program's "task", as in "gh task list": a "task
	// list" next to it is that one, cut short.
	subcommand = regexp.MustCompile("`[^`\\n]*\\b([A-Za-z0-9_-]+) task [a-z]")
	variable   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
)

var shells = map[string]bool{"bash": true, "sh": true, "shell": true, "zsh": true, "console": true, "shell-session": true, "terminal": true}

// mentions reads the Markdown text of the file at rel.
func mentions(rel, text string) []mention {
	p := parser{dir: path.Dir(rel)}
	for _, m := range subcommand.FindAllStringSubmatch(text, -1) {
		p.noTask = p.noTask || m[1] != "wails3"
	}
	inFence, isShell := "", false
	for i, line := range strings.Split(text, "\n") {
		p.n, p.line = i+1, strings.TrimSuffix(line, "\r")
		if m := fence.FindStringSubmatch(p.line); m != nil {
			mark := strings.TrimSpace(p.line)[:3]
			switch inFence {
			case "":
				inFence, isShell = mark, shells[strings.ToLower(m[1])]
				p.cd, p.elsewhere = nil, false
			case mark:
				inFence = ""
			}
			continue
		}
		if len(p.line) > maxLine {
			continue
		}
		if inFence != "" {
			if isShell {
				p.commands(0, p.line)
			}
			continue
		}
		p.prose()
	}
	return p.found
}

type parser struct {
	dir   string // the file's folder
	n     int
	line  string
	found []mention
	// cd are the folders a shell block has gone to, elsewhere that it left
	// for one Flint can't follow.
	cd        []string
	elsewhere bool
	noTask    bool // "task" is not the program of that name
}

func (p *parser) add(from, to int, m mention) {
	m.line = p.n
	m.from, m.to = columns(p.line[:from]), columns(p.line[:to])
	p.found = append(p.found, m)
}

func columns(s string) int { return len(utf16.Encode([]rune(s))) }

func (p *parser) prose() {
	skip := aside.MatchString(p.line)
	rest := []byte(p.line)
	for _, m := range codeSpan.FindAllStringSubmatchIndex(p.line, -1) {
		for i := m[0]; i < m[1]; i++ {
			rest[i] = ' ' // links are not looked for in code
		}
		if skip {
			continue
		}
		p.cd, p.elsewhere = nil, false
		s := p.line[m[4]:m[5]]
		if strings.ContainsAny(strings.TrimSpace(s), " \t") {
			p.commands(m[4], s)
		} else {
			p.path(m[4]+len(s)-len(strings.TrimLeft(s, " \t")), strings.TrimSpace(s))
		}
	}
	for _, re := range []*regexp.Regexp{inline, refLink, imported} {
		for _, m := range re.FindAllSubmatchIndex(rest, -1) {
			p.link(m[2], string(rest[m[2]:m[3]]))
		}
	}
}

func (p *parser) link(from int, target string) {
	if scheme.MatchString(target) || strings.HasPrefix(target, "/") || strings.HasPrefix(target, "#") || strings.ContainsAny(target, "<{$*") || strings.Contains(target, "...") {
		return
	}
	name, _, _ := strings.Cut(target, "#")
	name, _, _ = strings.Cut(name, "?")
	name, err := url.PathUnescape(name)
	if err != nil || name == "" {
		return
	}
	p.add(from, from+len(target), mention{kind: Link, text: target, name: name, dirs: []string{p.dir, "."}})
}

// path adds s if it looks like a path in the repository.
func (p *parser) path(from int, s string) {
	name := position.ReplaceAllString(s, "")
	if !repoPath.MatchString(name) || strings.Contains(name, "..") {
		return
	}
	// Two words with a slash are as often a branch, a repository or a method.
	bare := strings.Count(name, "/") == 1 && !strings.HasPrefix(name, "./") && !strings.HasSuffix(name, "/") && path.Ext(name) == ""
	name = path.Clean(name)
	if bare || !strings.Contains(name, "/") || strings.HasPrefix(name, ".git/") {
		return
	}
	for part := range strings.SplitSeq(name, "/") {
		stem, _, _ := strings.Cut(part, ".")
		if madeUp.MatchString(stem) {
			return
		}
	}
	p.add(from, from+len(s), mention{kind: Path, text: s, name: name, dirs: append([]string{".", p.dir}, p.cd...)})
}

// word is a word of a shell line; end is one that ends a command.
type word struct {
	text string
	from int
	end  bool
}

func words(at int, s string) []word {
	var out []word
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == ' ' || c == '\t':
			i++
		case strings.IndexByte("&|;()", c) >= 0:
			out = append(out, word{end: true})
			i++
		case c == '#':
			return out
		default:
			n := wordEnd(s[i:])
			out = append(out, word{text: s[i : i+n], from: at + i})
			i += n
		}
	}
	return out
}

// wordEnd is the length of the word s starts with; quoted spaces are in it.
func wordEnd(s string) int {
	quote := rune(0)
	for i, c := range s {
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case strings.ContainsRune(" \t&|;()", c):
			return i
		}
	}
	return len(s)
}

// commands adds what the commands of a shell line name.
func (p *parser) commands(at int, s string) {
	all := words(at, s)
	if len(all) > 0 && (all[0].text == "$" || all[0].text == ">" || all[0].text == "%") {
		all = all[1:]
	}
	for start, i := 0, 0; i <= len(all); i++ {
		if i < len(all) && !all[i].end {
			continue
		}
		p.command(all[start:i])
		start = i + 1
	}
}

func (p *parser) command(w []word) {
	for len(w) > 0 && variable.MatchString(w[0].text) {
		w = w[1:]
	}
	if len(w) == 0 || p.elsewhere {
		return
	}
	program, args := w[0], w[1:]
	switch program.text {
	case "cd", "pushd":
		if len(args) != 1 || !goal.MatchString(args[0].text) && !repoPath.MatchString(args[0].text) || strings.Contains(args[0].text, "..") {
			p.elsewhere = true
			return
		}
		p.cd = append(p.cd, path.Clean(args[0].text))
	case "make":
		p.makeGoals(args)
	case "wails3":
		if len(args) > 0 && args[0].text == "task" {
			p.name("task", goal, args[1:])
		}
	case "task":
		if !p.noTask {
			p.name("task", goal, args)
		}
	case "npm", "pnpm", "yarn", "bun":
		switch {
		case len(args) > 1 && (args[0].text == "run" || args[0].text == "run-script"):
			// "bun run" also takes a file.
			if program.text != "bun" || !strings.Contains(args[1].text, ".") {
				p.name("npm", script, args[1:])
			}
		case program.text == "npm" && len(args) == 1 && args[0].text == "test":
			p.name("npm", script, args)
		}
	case "go":
		p.goPackages(args)
	case "bash", "sh", "zsh", "node", "python", "python3":
		if len(args) > 0 {
			p.path(args[0].from, args[0].text)
		}
	default:
		if strings.HasPrefix(program.text, "./") {
			p.path(program.from, program.text)
		}
	}
}

// name adds the first argument as a name the runner should know.
func (p *parser) name(runner string, valid *regexp.Regexp, args []word) {
	if len(args) == 0 || !valid.MatchString(args[0].text) {
		return
	}
	a := args[0]
	p.add(a.from, a.from+len(a.text), mention{kind: Command, text: a.text, name: a.text, runner: runner})
}

func (p *parser) makeGoals(args []word) {
	for _, a := range args {
		switch {
		case strings.HasPrefix(a.text, "-j") || a.text == "-B" || a.text == "-s" || a.text == "-k" || a.text == "-n":
		case strings.HasPrefix(a.text, "-"):
			return // -C and -f name another Makefile, and others take a value
		default:
			p.name("make", goal, []word{a})
		}
	}
}

// goPackages adds the packages of a go command that are written as folders.
func (p *parser) goPackages(args []word) {
	if len(args) == 0 {
		return
	}
	sub := args[0].text
	switch sub {
	case "run", "build", "test", "vet", "install":
	default:
		return
	}
	for i, a := range args[1:] {
		if strings.HasPrefix(a.text, "-C") {
			return
		}
		before := args[i].text
		if !strings.HasPrefix(a.text, "./") || before == "-o" || strings.HasSuffix(before, "profile") {
			continue
		}
		p.path(a.from, strings.TrimSuffix(a.text, "/..."))
		if sub == "run" {
			return // the rest are the program's
		}
	}
}
