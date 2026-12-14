package markdown

import (
	"net/url"
	"regexp"
	"strings"
)

// Ports of frontend/src/lib/previewFiles.ts (and `inside` of
// lib/sessionSnapshot.ts). Paths use "/" like the web UI does (TODO: Windows
// drive paths, which the web helpers don't handle either).

var (
	imageExt    = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|svg|ico|bmp)$`)
	markdownExt = regexp.MustCompile(`(?i)\.(md|markdown|mdx)$`)
	schemeRe    = regexp.MustCompile(`(?i)^[a-z][a-z0-9+.-]*:`)
)

// IsImage reports whether path is a file the image tab opens.
func IsImage(path string) bool { return imageExt.MatchString(path) }

// IsMarkdown reports whether path is a Markdown file.
func IsMarkdown(path string) bool { return markdownExt.MatchString(path) }

// ResolveRelative resolves a link or image reference of a file to an
// absolute path; "" for URLs, anchors, mail links and empty references.
func ResolveRelative(fromFile, ref string) string {
	if ref == "" || strings.HasPrefix(ref, "#") || schemeRe.MatchString(ref) || strings.HasPrefix(ref, "//") {
		return ""
	}
	clean := ref
	if i := strings.IndexAny(clean, "?#"); i >= 0 {
		clean = clean[:i]
	}
	clean, err := url.PathUnescape(clean)
	if err != nil || clean == "" {
		return ""
	}
	full := clean
	if !strings.HasPrefix(clean, "/") {
		dir := ""
		if i := strings.LastIndex(fromFile, "/"); i >= 0 {
			dir = fromFile[:i]
		}
		full = dir + "/" + clean
	}
	var out []string
	for _, p := range strings.Split(full, "/") {
		switch p {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, p)
		}
	}
	return "/" + strings.Join(out, "/")
}

// Inside reports whether path is root or lies under it.
func Inside(path, root string) bool {
	if path == root {
		return true
	}
	if !strings.HasSuffix(root, "/") {
		root += "/"
	}
	return strings.HasPrefix(path, root)
}

// headingAt returns the index of the last heading at or above line (-1 when
// none): port of headingAt in previewFiles.ts, over the headings the parser
// found (the web UI guesses them from the source with a regular expression).
func headingAt(headings []*Heading, line int) int {
	lo, hi, found := 0, len(headings)-1, -1
	for lo <= hi {
		mid := (lo + hi) >> 1
		if headings[mid].Line <= line {
			found = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return found
}
