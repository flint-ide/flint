package workflows

import "strings"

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
	return matchParts(strings.Split(strings.TrimPrefix(pattern, "/"), "/"), strings.Split(path, "/"))
}

// matchParts matches the parts of a pattern against the parts of a path.
func matchParts(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			pat = pat[1:]
			if len(pat) == 0 {
				return len(name) > 0 // "docs/**" is what is inside docs
			}
			for i := 0; i <= len(name); i++ {
				if matchParts(pat, name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 || !matchName(pat[0], name[0]) {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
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
func anyMatch(patterns, paths []string) (bool, string) {
	for _, path := range paths {
		for _, p := range patterns {
			if matchPath(p, path) {
				return true, path
			}
		}
	}
	return false, ""
}
