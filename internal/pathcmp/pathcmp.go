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
	"path"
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

// WithinFor, EscapesFor and RelFor are Within, Escapes and Rel for the system
// goos, so a caller's check can be tested for Windows paths on any system.
func WithinFor(goos, root, p string) bool { return within(goos, root, p) }

// EscapesFor is Escapes for the system goos.
func EscapesFor(goos, rel string) bool { return escapes(goos, rel) }

// RelFor is Rel for the system goos.
func RelFor(goos, root, p string) (string, bool) { return relInside(goos, root, p) }

// Rel returns p relative to root, with "/" separators ("." for root itself),
// when p is root or inside it; otherwise ok is false. It replaces
// filepath.Rel followed by a "../" check, which on Windows sees `..\x`.
func Rel(root, p string) (rel string, ok bool) { return relInside(runtime.GOOS, root, p) }

func relInside(goos, root, p string) (string, bool) {
	if goos != "windows" {
		rel, ok := unixRel(root, p)
		if !ok || escapes(goos, rel) {
			return "", false
		}
		return rel, true
	}
	vr, cr, okr := winSplit(root)
	vp, cp, okp := winSplit(p)
	if !okr || !okp || !strings.EqualFold(vr, vp) || len(cp) < len(cr) || !equalFoldSlices(cr, cp[:len(cr)]) {
		return "", false
	}
	if len(cp) == len(cr) {
		return ".", true
	}
	return strings.Join(cp[len(cr):], "/"), true
}

func same(goos, a, b string) bool {
	if goos != "windows" {
		return a != "" && b != "" && path.Clean(a) == path.Clean(b)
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
		root, p = path.Clean(root), path.Clean(p)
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

// unixRel is filepath.Rel with "/" semantics on every host: both paths are
// cleaned, must be both absolute or both relative, and the result is lexical.
func unixRel(base, targ string) (string, bool) {
	base, targ = path.Clean(base), path.Clean(targ)
	if base == targ {
		return ".", true
	}
	if base == "." {
		base = ""
	}
	if path.IsAbs(base) != path.IsAbs(targ) {
		return "", false
	}
	bs, ts := strings.Split(strings.Trim(base, "/"), "/"), strings.Split(strings.Trim(targ, "/"), "/")
	if bs[0] == "" {
		bs = nil
	}
	if ts[0] == "" {
		ts = nil
	}
	i := 0
	for i < len(bs) && i < len(ts) && bs[i] == ts[i] {
		i++
	}
	for _, c := range bs[i:] {
		if c == ".." {
			return "", false
		}
	}
	out := make([]string, 0, len(bs)-i+len(ts)-i)
	for range bs[i:] {
		out = append(out, "..")
	}
	out = append(out, ts[i:]...)
	if len(out) == 0 {
		return ".", true
	}
	return strings.Join(out, "/"), true
}

// DeviceName reports whether Windows opens name as a device or changes it: a
// reserved name (CON, PRN, AUX, NUL, COM0-9, LPT0-9, with or without an
// extension, in any case), or one ending in "." or a space, which it drops.
func DeviceName(name string) bool {
	stem, _, _ := strings.Cut(name, ".")
	switch up := strings.ToUpper(strings.TrimRight(stem, " ")); {
	case up == "CON", up == "PRN", up == "AUX", up == "NUL",
		len(up) == 4 && (strings.HasPrefix(up, "COM") || strings.HasPrefix(up, "LPT")) && up[3] >= '0' && up[3] <= '9',
		strings.HasSuffix(name, "."), strings.HasSuffix(name, " "):
		return true
	}
	return false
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
