package vt

import (
	"net"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
)

// Link detection, ported from Flint's frontend (frontend/src/lib/terminalLinks.ts,
// tests in frontend/src/lib/ui.test.ts): clickable http(s) URLs in plain
// terminal text, as @xterm/addon-web-links found them. Differences:
//
//   - Offsets are byte offsets into the Go string, not UTF-16 units, and
//     cell positions are 0-based (xterm's are 1-based).
//   - The frontend checks a candidate with the WHATWG URL parser (new URL).
//     Go has none, so isURL implements the parts of it that decide whether
//     a regexp match of an http(s) URL parses: the authority, the port, the
//     percent-decoded host's forbidden code points, IPv6 literals and the
//     IPv4 parser. TODO(idna): it does not run IDNA (UTS #46) on the host,
//     so hosts that only IDNA rejects, like "xn--.com", count as URLs here
//     and not in the frontend. golang.org/x/net/idna would do it but is not
//     a direct dependency of this module.
//   - The frontend joins soft-wrapped rows into one logical line before
//     matching (URLs printed across rows, e.g. login links). cvt has no
//     soft-wrap flag (see Screen.Resize), so LinkAt matches one row.
//     TODO(soft-wrap): pass the wrapped rows to LayoutLine once they are
//     known; LayoutLine already handles several rows.

// jsSpace lists what JavaScript's \s and String.prototype.trimEnd treat as
// white space (ECMA-262 WhiteSpace and LineTerminator): Go's \s is ASCII only.
const jsSpace = "\t\n\v\f\r \u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// urlRE is terminalLinks.ts's URL_RE with \s spelled out as jsSpace.
var urlRE = regexp.MustCompile(`(https?|HTTPS?):[/]{2}[^` + jsSpace + `"'!*(){}|\\^<>` + "`" + `]*[^` + jsSpace + `"':,.!?{}|\\^~\[\]` + "`" + `()<>]`)

// maxLogicalLine bounds the text searched for links, in cells (the
// frontend's MAX_LOGICAL_LINE).
const maxLogicalLine = 4096

func isJSSpace(r rune) bool {
	switch {
	case r == '\t', r == '\n', r == '\v', r == '\f', r == '\r', r == ' ',
		r == 0xa0, r == 0x1680, r >= 0x2000 && r <= 0x200a,
		r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000, r == 0xfeff:
		return true
	}
	return false
}

// URLMatch is a URL found in a string: bytes [Start, End).
type URLMatch struct {
	Start, End int
	URL        string
}

// FindURLs returns the http(s) URLs in text, trailing punctuation left out.
func FindURLs(text string) []URLMatch {
	var out []URLMatch
	for _, m := range urlRE.FindAllStringIndex(text, -1) {
		if u := text[m[0]:m[1]]; isURL(u) {
			out = append(out, URLMatch{Start: m[0], End: m[1], URL: u})
		}
	}
	return out
}

// isURL reports whether s, a match of urlRE ("http://" or "https://" in
// either case, then at least one character), parses as a URL with the WHATWG
// URL parser's rules for special schemes, IDNA aside (see above).
func isURL(s string) bool {
	_, rest, ok := strings.Cut(s, "://")
	if !ok {
		return false
	}
	// Special schemes skip any further slashes ("https:///x" is https://x/).
	rest = strings.TrimLeft(rest, "/\\")
	authority := rest
	if i := strings.IndexAny(rest, "/?#\\"); i >= 0 {
		authority = rest[:i]
	}
	// The host follows the last '@' (earlier ones become part of the
	// credentials).
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		authority = authority[i+1:]
	}
	host, port := authority, ""
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end < 0 {
			return false
		}
		host, port = authority[:end+1], authority[end+1:]
		if port != "" && port[0] != ':' {
			return false
		}
		port = strings.TrimPrefix(port, ":")
		ip := net.ParseIP(host[1:end])
		if ip == nil || !strings.Contains(host, ":") {
			return false
		}
	} else {
		if i := strings.IndexByte(authority, ':'); i >= 0 {
			host, port = authority[:i], authority[i+1:]
		}
		if !validHost(host) {
			return false
		}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 || strings.ContainsAny(port, "+-") {
			return false
		}
	}
	return true
}

// validHost applies the WHATWG host parser to a non-IPv6 host of a special
// scheme, IDNA aside: percent-decode, refuse forbidden domain code points,
// and parse hosts that end in a number as IPv4.
func validHost(host string) bool {
	if host == "" {
		return false
	}
	h := percentDecode(host)
	if h == "" || !utf8.ValidString(h) {
		// Invalid UTF-8 after decoding fails domain-to-ASCII.
		return false
	}
	for _, r := range h {
		if r <= 0x20 || r == 0x7f || strings.ContainsRune("#%/:<>?@[\\]^|", r) {
			return false
		}
	}
	if endsInNumber(h) {
		return parseIPv4(h)
	}
	return true
}

// percentDecode decodes %XX sequences and leaves malformed ones as they are,
// as the WHATWG percent-decode does.
func percentDecode(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]) {
			v, _ := strconv.ParseUint(s[i+1:i+3], 16, 8)
			b.WriteByte(byte(v))
			i += 2
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isHex(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

// endsInNumber is the WHATWG "ends in a number checker".
func endsInNumber(h string) bool {
	parts := strings.Split(h, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last != "" && strings.Trim(last, "0123456789") == "" {
		return true
	}
	_, ok := ipv4Number(last)
	return ok
}

// parseIPv4 is the WHATWG IPv4 parser; it reports success only.
func parseIPv4(h string) bool {
	parts := strings.Split(h, ".")
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return false
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, ok := ipv4Number(p)
		if !ok {
			return false
		}
		nums[i] = n
	}
	for _, n := range nums[:len(nums)-1] {
		if n > 255 {
			return false
		}
	}
	return nums[len(nums)-1] < 1<<(8*(5-len(nums)))
}

// ipv4Number is the WHATWG IPv4 number parser: decimal, 0x hex or 0 octal.
func ipv4Number(p string) (uint64, bool) {
	if p == "" {
		return 0, false
	}
	base := 10
	switch {
	case len(p) >= 2 && (p[:2] == "0x" || p[:2] == "0X"):
		p, base = p[2:], 16
	case len(p) >= 2 && p[0] == '0':
		p, base = p[1:], 8
	}
	if p == "" {
		return 0, true
	}
	n, err := strconv.ParseUint(p, base, 64)
	if err != nil {
		// Out of range for 64 bits still is a number, just too large.
		if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrRange {
			return 1 << 40, true
		}
		return 0, false
	}
	return n, true
}

// LineCell is one cell given to LayoutLine: its text and how many columns it
// spans (0 for the right half of a wide character).
type LineCell struct {
	Text  string
	Width int
}

// CellPos is the cell a byte of LayoutLine's text came from (0-based).
type CellPos struct {
	Col, Row, Width int
}

// LayoutLine joins rows of cells into one string and records, for every
// byte, the cell it came from, so that links stay aligned with what is drawn
// after wide and multi-byte characters. Trailing white space of the result
// is dropped. firstRow is the row of rows[0].
func LayoutLine(rows [][]LineCell, firstRow int) (text string, cells []CellPos) {
	var b strings.Builder
	for r, row := range rows {
		for x, c := range row {
			if c.Width == 0 {
				continue
			}
			t := c.Text
			if t == "" {
				t = " "
			}
			b.WriteString(t)
			for range len(t) {
				cells = append(cells, CellPos{Col: x, Row: firstRow + r, Width: c.Width})
			}
		}
	}
	text = strings.TrimRightFunc(b.String(), isJSSpace)
	return text, cells[:len(text)]
}

func isContinuation(c *uv.Cell) bool { return c != nil && c.Width == 0 && c.Content == "" }

// Link is a link in the terminal: an OSC 8 hyperlink or a URL in the text,
// on cells [Start, End) of absolute row Row.
type Link struct {
	URL        string
	Row        int
	Start, End int
}

// LinkAt returns the link at p: an OSC 8 hyperlink of the cell, else a URL
// in the row's text that covers the cell.
func (s *Screen) LinkAt(p Pos) (Link, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.cellLocked(p.Row, p.Col)
	if c != nil && c.Link.URL != "" {
		url := c.Link.URL
		a, b := p.Col, p.Col+1
		for a > 0 {
			if l := s.cellLocked(p.Row, a-1); l == nil || l.Link.URL != url {
				break
			}
			a--
		}
		for n := s.rowLenLocked(p.Row); b < n; b++ {
			if l := s.cellLocked(p.Row, b); l == nil || l.Link.URL != url {
				break
			}
		}
		return Link{URL: url, Row: p.Row, Start: a, End: b}, true
	}
	n := min(s.rowLenLocked(p.Row), maxLogicalLine)
	if p.Col >= n {
		return Link{}, false
	}
	row := make([]LineCell, n)
	for x := range row {
		c := s.cellLocked(p.Row, x)
		switch {
		case c == nil:
			row[x] = LineCell{Text: " ", Width: 1}
		default:
			row[x] = LineCell{Text: c.Content, Width: c.Width}
		}
	}
	text, cells := LayoutLine([][]LineCell{row}, p.Row)
	for _, m := range FindURLs(text) {
		start, end := cells[m.Start], cells[m.End-1]
		if p.Col >= start.Col && p.Col < end.Col+end.Width {
			return Link{URL: m.URL, Row: p.Row, Start: start.Col, End: end.Col + end.Width}, true
		}
	}
	return Link{}, false
}
