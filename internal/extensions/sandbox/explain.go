package sandbox

import (
	"path"
	"regexp"
	"strings"
)

// What a sandboxed process's failure most likely ran into, read from what it
// printed: the hint after a failed script step names it and the setting that
// allows it (docs/design/script-sandbox.md, "The failure hint").

// The kinds of Cause.
const (
	// CauseTerminal: it could not open a pseudo-terminal (Policy.Terminals).
	CauseTerminal = "terminal"
	// CauseUnixSocket: it could not open a Unix socket (Policy.LocalSockets).
	CauseUnixSocket = "unixSocket"
	// CauseSocket: it could not open a network socket at all (no network,
	// no loopback).
	CauseSocket = "socket"
	// CauseNetwork: it tried to reach past its own loopback.
	CauseNetwork = "network"
	// CauseWrite: it could not write Path, outside Policy.Write.
	CauseWrite = "write"
	// CauseProtected: it could not use Path, inside Policy.Protected.
	CauseProtected = "protected"
)

// Cause is one likely reason a sandboxed process failed.
type Cause struct {
	Kind string
	// Path is the refused path (CauseWrite, CauseProtected).
	Path string
}

// maxCauses bounds what Explain returns; maxExplained how much of the end of
// the output it reads.
const (
	maxCauses    = 3
	maxExplained = 64 << 10
)

var (
	refusedText = regexp.MustCompile(`(?i)permission denied|operation not permitted|\bEACCES\b|\bEPERM\b`)
	ptyText     = regexp.MustCompile(`/dev/(ptmx|pts\b)`)
	ptyPython   = regexp.MustCompile(`(?i)out of pty devices`)
	socketText  = regexp.MustCompile(`(?i)\bsocket: (permission denied|operation not permitted)|\b(listen|connect|bind) EACCES\b|\b(bind|connect|dial \w+|listen \w+)[^\n]*: (permission denied|operation not permitted)`)
	unixText    = regexp.MustCompile(`(?i)\bunix\b|\.sock\b|\.socket\b`)
	unreachable = regexp.MustCompile(`(?i)network is unreachable|no such host|temporary failure in name resolution|getaddrinfo (ENOTFOUND|EAI_AGAIN)|name or service not known|could not resolve host`)
	refusedConn = regexp.MustCompile(`(?i)connection refused`)
	loopbackIP  = regexp.MustCompile(`(?i)\b(127\.\d+\.\d+\.\d+|localhost)\b|\[::1\]`)
	// The forms of a refused path: Go's *PathError, Python's, Node's,
	// coreutils' and the BSD tools'.
	pathForms = []*regexp.Regexp{
		regexp.MustCompile(`\b(?:open|openat|mkdir|mkdirat|create|creat|remove|unlinkat|rename|symlink|link|chmod|lstat|stat|mkdirall|truncate) (/[^\s:'"]*): (?:permission denied|operation not permitted)`),
		regexp.MustCompile(`(?i)Permission denied: '(/[^']*)'`),
		regexp.MustCompile(`(?:EACCES|EPERM): (?:permission denied|operation not permitted), \w+ '(/[^']*)'`),
		regexp.MustCompile(`(?i)cannot [^\n]*?['‘"](/[^'’"]*)['’"]: (?:permission denied|operation not permitted)`),
		// BSD tools (macOS touch, mkdir, cp…): "touch: /path: Operation not permitted".
		regexp.MustCompile(`(?mi)^[A-Za-z][\w.+-]*: (/[^\n]*?): (?:permission denied|operation not permitted)\s*$`),
	}
)

// Explain reads output, the end of what a process confined by p printed, and
// returns what it most likely ran into: at most three causes, the first seen
// first, each once. A pure function of its arguments.
func Explain(p Policy, output string) []Cause {
	if len(output) > maxExplained {
		output = output[len(output)-maxExplained:]
	}
	var out []Cause
	add := func(c Cause) {
		for _, o := range out {
			if o == c {
				return
			}
		}
		if len(out) < maxCauses {
			out = append(out, c)
		}
	}
	for _, line := range strings.Split(output, "\n") {
		if len(out) == maxCauses {
			break
		}
		for _, c := range explainLine(p, line) {
			add(c)
		}
	}
	return out
}

// explainLine is what one line of output says.
func explainLine(p Policy, line string) []Cause {
	var out []Cause
	refused := refusedText.MatchString(line)
	if !p.Terminals && (refused && ptyText.MatchString(line) || ptyPython.MatchString(line)) {
		return []Cause{{Kind: CauseTerminal}}
	}
	if socketText.MatchString(line) {
		switch {
		case unixText.MatchString(line):
			if !p.LocalSockets {
				out = append(out, Cause{Kind: CauseUnixSocket})
			}
		case !p.Network && !p.Loopback:
			out = append(out, Cause{Kind: CauseSocket})
		}
		if len(out) > 0 {
			return out
		}
	}
	if p.Loopback && !p.Network && (unreachable.MatchString(line) || refusedConn.MatchString(line) && !loopbackIP.MatchString(line) && !unixText.MatchString(line)) {
		return []Cause{{Kind: CauseNetwork}}
	}
	if !refused {
		return nil
	}
	for _, form := range pathForms {
		for _, m := range form.FindAllStringSubmatch(line, -1) {
			target := path.Clean(m[1])
			switch {
			case containsPath(p.Protected, target):
				out = append(out, Cause{Kind: CauseProtected, Path: target})
			case !containsPath(p.Write, target) && !strings.HasPrefix(target, "/dev/"):
				out = append(out, Cause{Kind: CauseWrite, Path: target})
			}
		}
	}
	return out
}
