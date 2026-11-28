package workflows

import (
	"context"
	"strings"
)

// matchPath reports whether the slash-separated path matches pattern, with
// the simple part of .gitignore's rules: * and ? stand for characters within
// a name, ** for any number of folders, a pattern without / matches a name in
// any folder (*.md), one with / matches from the top (docs/**; a leading /
// only anchors). A pattern ending in / matches what is inside that folder.
func matchPath(pattern, path string) bool {
	pattern = strings.TrimPrefix(pattern, "./")
	if strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	if !strings.Contains(strings.TrimPrefix(pattern, "/"), "/") {
		// A name: any folder.
		pattern = "**/" + strings.TrimPrefix(pattern, "/")
	}
	return matchParts(splitPattern(strings.TrimPrefix(pattern, "/")), strings.Split(path, "/"))
}

// splitPattern splits a pattern into its parts, a run of ** folded into
// one: they mean the same and each would multiply the work.
func splitPattern(pattern string) []string {
	parts := strings.Split(pattern, "/")
	out := parts[:0:0]
	for _, p := range parts {
		if p == "**" && len(out) > 0 && out[len(out)-1] == "**" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// matchParts matches the parts of a pattern against the parts of a path,
// by dynamic programming over (pattern part, path part): at most
// len(pat)*len(name) name matches, however many ** the pattern has.
func matchParts(pat, name []string) bool {
	// ok[j] reports whether pat[i:] matches name[j:], for the current i
	// (from the end of the pattern back to its start).
	ok := make([]bool, len(name)+1)
	ok[len(name)] = true // the empty pattern matches the empty path
	next := make([]bool, len(name)+1)
	for i := len(pat) - 1; i >= 0; i-- {
		last := i == len(pat)-1
		for j := len(name); j >= 0; j-- {
			switch {
			case pat[i] == "**" && last:
				next[j] = j < len(name) // "docs/**" is what is inside docs
			case pat[i] == "**":
				// No folder (pat[i+1:] at j), or one more (** again at j+1).
				next[j] = ok[j] || (j < len(name) && next[j+1])
			default:
				next[j] = j < len(name) && ok[j+1] && matchName(pat[i], name[j])
			}
		}
		ok, next = next, ok
	}
	return ok[0]
}

// matchName matches one name against a pattern of *, ? and plain
// characters.
func matchName(pat, name string) bool {
	p, n := []rune(pat), []rune(name)
	// Backtracking over the last star: linear in practice for such patterns.
	pi, ni, star, mark := 0, 0, -1, 0
	for ni < len(n) {
		switch {
		case pi < len(p) && p[pi] == '*':
			star, mark = pi, ni
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == n[ni]):
			pi++
			ni++
		case star >= 0:
			pi = star + 1
			mark++
			ni = mark
		default:
			return false
		}
	}
	for pi < len(p) && p[pi] == '*' {
		pi++
	}
	return pi == len(p)
}

// anyMatch reports whether a path of paths matches a pattern of patterns.
// It ends early with ctx's error (Stop, or Flint quits).
func anyMatch(ctx context.Context, patterns, paths []string) (bool, string, error) {
	for n, path := range paths {
		if n%256 == 0 && ctx.Err() != nil {
			return false, "", ctx.Err()
		}
		for _, p := range patterns {
			if matchPath(p, path) {
				return true, path, nil
			}
		}
	}
	return false, "", nil
}
