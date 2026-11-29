package agentsession

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// The read-only git commands a reviewer chat runs without anyone answering
// (docs/design/unattended-runs.md, "Read-only git commands"). The command is
// the text the agent's shell would run, so it is parsed as that shell would,
// and accepted only when it is exactly one git command of a small allowlist
// whose every word is understood: no pipes, redirections, substitutions,
// globs, assignments, configuration overrides or options that write files or
// run programs.

// Bounds of a reviewer's git command.
const (
	maxReviewGitWords = 64
	maxReviewGitBytes = 4000
)

// ReviewGitCommands are the git subcommands a reviewer may run.
var ReviewGitCommands = []string{"diff", "log", "show", "status", "blame"}

// reviewGitGlobals are the global options allowed before the subcommand.
var reviewGitGlobals = map[string]bool{"--no-pager": true, "-P": true, "--no-optional-locks": true, "--literal-pathspecs": true}

// An option spec says how an option takes its value:
//
//	"--stat"     no value
//	"--stat=?"   an optional "=value"
//	"--format="  a required "=value"
//	"-U#"        a required value attached to the flag (-U3)
//	"-M#?"       an optional attached value (-M, -M50%)
//	"-n "        a value in the next word
//
// Values are words too, checked like every other word.
var diffOptions = []string{
	"-p", "-u", "--patch", "-s", "--no-patch", "--raw", "--stat=?", "--numstat", "--shortstat", "--dirstat=?",
	"--summary", "--compact-summary", "--name-only", "--name-status", "-U#", "--unified=", "-W", "--function-context",
	"-z", "--abbrev=?", "--full-index", "-M#?", "-C#?", "--find-renames=?", "--find-copies=?", "--no-renames", "-B",
	"--diff-filter=", "-w", "-b", "--ignore-all-space", "--ignore-space-change", "--ignore-blank-lines",
	"--ignore-cr-at-eol", "--word-diff=?", "--color=?", "--no-color", "--relative=?", "--minimal", "--patience",
	"--histogram", "--diff-algorithm=", "--check", "--exit-code", "--quiet", "--no-prefix", "--no-ext-diff", "--no-textconv",
}

var logOptions = []string{
	"-#", "-n ", "--max-count=", "--skip=", "--since=", "--after=", "--until=", "--before=", "--author=", "--committer=",
	"--grep=", "-i", "--all-match", "--invert-grep", "-E", "-F", "-S#", "-G#", "--oneline", "--format=", "--pretty=?",
	"--graph", "--decorate=?", "--no-decorate", "--abbrev-commit", "--date=", "--no-merges", "--merges", "--first-parent",
	"--reverse", "--follow", "--all", "--branches", "--tags", "--left-right", "--cherry-pick", "--boundary",
	"--ancestry-path", "--topo-order", "--date-order", "-L#", "--no-show-signature",
}

// reviewGitOptions are the options each subcommand accepts (tests pin them).
var reviewGitOptions = map[string][]string{
	"diff": append(append([]string(nil), diffOptions...), "--cached", "--staged", "--merge-base", "-R"),
	"log":  append(append([]string(nil), diffOptions...), logOptions...),
	"show": append(append([]string(nil), diffOptions...), logOptions...),
	"status": {"-s", "--short", "--porcelain=?", "-b", "--branch", "--long", "-v", "-u#?", "--untracked-files=?",
		"--ignored=?", "-z", "--ahead-behind", "--no-ahead-behind", "--renames", "--no-renames", "--show-stash"},
	"blame": {"-L ", "-L#", "-l", "-t", "-s", "-e", "-n", "-f", "-w", "-M#?", "-C#?", "--porcelain", "--line-porcelain",
		"--root", "--show-stats", "--date=", "--abbrev=", "--no-textconv"},
}

// ErrReviewGit is what every refused command wraps.
var ErrReviewGit = errors.New("a reviewer runs only git diff, log, show, status and blame, as one command without pipes")

func reviewGitErr(format string, args ...any) error {
	return fmt.Errorf("%w (%s)", ErrReviewGit, fmt.Sprintf(format, args...))
}

// ReviewGit parses command as the agent's shell would and returns its words
// when it is one read-only git command of the allowlist; otherwise an error
// wrapping ErrReviewGit that says what was refused.
func ReviewGit(command string) ([]string, error) {
	words, err := shellWords(command)
	if err != nil {
		return nil, reviewGitErr("%v", err)
	}
	if len(words) == 0 {
		return nil, reviewGitErr("empty command")
	}
	if words[0] != "git" {
		return nil, reviewGitErr("%q is not git", words[0])
	}
	i := 1
	for ; i < len(words) && strings.HasPrefix(words[i], "-"); i++ {
		if !reviewGitGlobals[words[i]] {
			return nil, reviewGitErr("git option %s is not allowed", words[i])
		}
	}
	if i == len(words) {
		return nil, reviewGitErr("no git subcommand")
	}
	sub := words[i]
	specs, ok := reviewGitOptions[sub]
	if !ok {
		return nil, reviewGitErr("git %s is not allowed", sub)
	}
	paths := false
	for i++; i < len(words); i++ {
		w := words[i]
		switch {
		case paths:
			if err := checkReviewPath(w); err != nil {
				return nil, err
			}
		case w == "--":
			paths = true
		case strings.HasPrefix(w, "-"):
			next, err := checkReviewOption(sub, specs, w, words[i+1:])
			if err != nil {
				return nil, err
			}
			i += next
		default:
			if err := checkReviewPath(w); err != nil {
				return nil, err
			}
		}
	}
	return words, nil
}

// checkReviewOption checks option w of subcommand sub against specs; rest
// are the words after it. It returns how many of them the option took.
func checkReviewOption(sub string, specs []string, w string, rest []string) (int, error) {
	name, value, hasValue := strings.Cut(w, "=")
	for _, spec := range specs {
		switch {
		case strings.HasSuffix(spec, "=?") && strings.HasPrefix(spec, "--"):
			if name == strings.TrimSuffix(spec, "=?") {
				return 0, checkReviewValue(name, value)
			}
		case strings.HasSuffix(spec, "=") && strings.HasPrefix(spec, "--"):
			if name == strings.TrimSuffix(spec, "=") {
				if !hasValue || value == "" {
					return 0, reviewGitErr("%s needs a value: %s=…", name, name)
				}
				return 0, checkReviewValue(name, value)
			}
		case spec == "-#":
			if len(w) > 1 && allDigits(w[1:]) {
				return 0, nil
			}
		case strings.HasSuffix(spec, "#?"):
			flag := strings.TrimSuffix(spec, "#?")
			if strings.HasPrefix(w, flag) && !strings.HasPrefix(w, "--") {
				return 0, checkReviewValue(flag, w[len(flag):])
			}
		case strings.HasSuffix(spec, "#"):
			flag := strings.TrimSuffix(spec, "#")
			if len(w) > len(flag) && strings.HasPrefix(w, flag) && !strings.HasPrefix(w, "--") {
				return 0, checkReviewValue(flag, w[len(flag):])
			}
		case strings.HasSuffix(spec, " "):
			if w == strings.TrimSuffix(spec, " ") {
				switch {
				case len(rest) == 0 || strings.HasPrefix(rest[0], "-"):
					return 0, reviewGitErr("%s needs a value", w)
				case w == "-n" && !allDigits(rest[0]):
					return 0, reviewGitErr("-n needs a number")
				}
				return 1, checkReviewValue(w, rest[0])
			}
		default:
			if w == spec {
				return 0, nil
			}
		}
	}
	return 0, reviewGitErr("git %s option %s is not allowed", sub, name)
}

// checkReviewValue checks the value of option name: a format may not show
// signatures (that runs GPG), a path may not leave the folder.
func checkReviewValue(name, value string) error {
	switch name {
	case "--format", "--pretty":
		if strings.Contains(value, "%G") {
			return reviewGitErr("signature placeholders (%%G) are not allowed")
		}
	case "--relative":
		if value != "" {
			return checkReviewPath(value)
		}
	case "-L":
		// <start>,<end>:<file> or :<funcname>:<file>: the file is last.
		if i := strings.LastIndexByte(value, ':'); i >= 0 && i < len(value)-1 {
			return checkReviewPath(value[i+1:])
		}
	}
	return nil
}

// checkReviewPath checks a revision or a path: not an option, not absolute,
// and no ".." that leaves the folder.
func checkReviewPath(w string) error {
	switch {
	case strings.HasPrefix(w, "-") || strings.HasPrefix(w, "="):
		return reviewGitErr("%s is not allowed here", w)
	case filepath.IsAbs(w) || strings.HasPrefix(w, "/") || strings.HasPrefix(w, "~"):
		return reviewGitErr("absolute path %s", w)
	case w == ".." || strings.HasPrefix(w, "../") || strings.Contains(w, "/../") || strings.HasSuffix(w, "/.."):
		return reviewGitErr("path %s leaves the folder", w)
	}
	return nil
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// shellWords splits command into words the way a POSIX shell would, for
// the small language a reviewer's git command may use: words of bare
// characters, single-quoted strings and double-quoted strings without
// anything the shell would expand, separated by spaces or tabs. Every other
// character refuses the whole command.
func shellWords(command string) ([]string, error) {
	if len(command) > maxReviewGitBytes {
		return nil, fmt.Errorf("longer than %d bytes", maxReviewGitBytes)
	}
	var words []string
	var cur strings.Builder
	inWord := false
	end := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(command); i++ {
		c := command[i]
		switch {
		case c == ' ' || c == '\t':
			end()
		case bareWordByte(c):
			cur.WriteByte(c)
			inWord = true
		case c == '\'':
			j := strings.IndexByte(command[i+1:], '\'')
			if j < 0 {
				return nil, errors.New("unterminated quote")
			}
			s := command[i+1 : i+1+j]
			if !printable(s) {
				return nil, errors.New("a control or non-ASCII character")
			}
			cur.WriteString(s)
			inWord = true
			i += j + 1
		case c == '"':
			j := strings.IndexByte(command[i+1:], '"')
			if j < 0 {
				return nil, errors.New("unterminated quote")
			}
			s := command[i+1 : i+1+j]
			if !printable(s) || strings.ContainsAny(s, "$`\\!") {
				return nil, errors.New("$, `, \\ or ! inside double quotes")
			}
			cur.WriteString(s)
			inWord = true
			i += j + 1
		default:
			if c < 0x20 || c >= 0x7f {
				return nil, errors.New("a control or non-ASCII character")
			}
			return nil, fmt.Errorf("%q is not allowed", string(c))
		}
		if len(words) > maxReviewGitWords {
			break
		}
	}
	end()
	if len(words) > maxReviewGitWords {
		return nil, fmt.Errorf("more than %d words", maxReviewGitWords)
	}
	return words, nil
}

// bareWordByte reports a character allowed unquoted in a reviewer's command.
func bareWordByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("_./:@^~=+,%-", c) >= 0
}

// printable reports whether s is printable ASCII (no control, invisible or
// non-ASCII character a reader could not see).
func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			return false
		}
	}
	return true
}
