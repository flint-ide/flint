// Package pathcmp decides whether two absolute paths are the same folder and
// whether one is inside another, for allow checks (trust, task worktrees,
// workspace file operations). On Windows `C:\Src\App` and `c:/src/app` are one
// folder and filepath.Rel reports `..\x`, which checks written for "../" miss;
// elsewhere paths compare as bytes after cleaning, as before
// (docs/design/windows.md, stage c).
//
// The comparison is lexical: a spelling it cannot fold (an 8.3 short name,
// trailing dots) compares as different, which refuses. Deny-lists must ask
// the system for the final path first.
package pathcmp

import (
	"path/filepath"
	"runtime"
	"strings"
)

// Same reports whether a and b are the same absolute path after cleaning.
func Same(a, b string) bool { return same(runtime.GOOS, a, b) }

// Within reports whether p is root or inside it.
func Within(root, p string) bool { return within(runtime.GOOS, root, p) }

// Escapes reports whether rel (from filepath.Rel) leaves its base: "..",
// "..<sep>…", or an absolute path.
func Escapes(rel string) bool { return escapes(runtime.GOOS, rel) }

func same(goos, a, b string) bool {
	if goos != "windows" {
		return a != "" && b != "" && filepath.Clean(a) == filepath.Clean(b)
	}
	va, ca, oka := winSplit(a)
	vb, cb, okb := winSplit(b)
	if !oka || !okb {
		return a != "" && a == b
	}
	return strings.EqualFold(va, vb) && equalFoldSlices(ca, cb)
}

func within(goos, root, p string) bool {
	if goos != "windows" {
		if root == "" || p == "" {
			return false
		}
		root, p = filepath.Clean(root), filepath.Clean(p)
		if root == p {
			return true
		}
		if !strings.HasSuffix(root, "/") {
			root += "/"
		}
		return strings.HasPrefix(p, root)
	}
	vr, cr, okr := winSplit(root)
	vp, cp, okp := winSplit(p)
	if !okr || !okp || !strings.EqualFold(vr, vp) || len(cp) < len(cr) {
		return false
	}
	return equalFoldSlices(cr, cp[:len(cr)])
}

func escapes(goos, rel string) bool {
	if goos != "windows" {
		return rel == ".." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/")
	}
	rel = strings.ReplaceAll(rel, "/", `\`)
	return rel == ".." || strings.HasPrefix(rel, `..\`) || strings.HasPrefix(rel, `\`) || len(rel) >= 2 && rel[1] == ':'
}

func equalFoldSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

// winSplit reads an absolute Windows path as its volume and its cleaned
// components. Relative, drive-relative, rooted-without-volume and device
// paths are not ok.
func winSplit(p string) (vol string, comps []string, ok bool) {
	p = strings.ReplaceAll(p, "/", `\`)
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`):
		p = `\\` + p[len(`\\?\UNC\`):]
	case strings.HasPrefix(p, `\\?\`) && len(p) >= 6 && isLetter(p[4]) && p[5] == ':':
		p = p[4:]
	case strings.HasPrefix(p, `\\.\`), strings.HasPrefix(p, `\\?\`):
		return "", nil, false
	}
	var rest string
	switch {
	case strings.HasPrefix(p, `\\`):
		parts := strings.SplitN(p[2:], `\`, 3)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", nil, false
		}
		vol = `\\` + parts[0] + `\` + parts[1]
		if len(parts) == 3 {
			rest = parts[2]
		}
	case len(p) >= 3 && isLetter(p[0]) && p[1] == ':' && p[2] == '\\':
		vol, rest = p[:2], p[3:]
	default:
		return "", nil, false
	}
	for _, c := range strings.Split(rest, `\`) {
		switch c {
		case "", ".":
		case "..":
			if len(comps) > 0 { // never climbs above the volume
				comps = comps[:len(comps)-1]
			}
		default:
			comps = append(comps, c)
		}
	}
	return vol, comps, true
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
