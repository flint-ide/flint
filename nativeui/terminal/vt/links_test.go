package vt

import (
	"reflect"
	"testing"
)

// The cases marked "ui.test.ts" are frontend/src/lib/ui.test.ts's findUrls
// and layoutLine tests. The others were run through the frontend's URL_RE
// and isUrl (new URL) in Node 22 to record what it does; Go offsets are in
// bytes, so non-ASCII cases compare the URLs only.
func TestFindURLs(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		{"ui.test.ts: trims trailing punctuation", "see https://example.com/a?b=1. and (http://x.io/path), done", []string{"https://example.com/a?b=1", "http://x.io/path"}},
		{"ui.test.ts: ignores look-alikes", "ftp://x and https:// alone", nil},
		{"parenthesis ends a URL", "https://example.com/path_(x)", []string{"https://example.com/path_"}},
		{"upper-case scheme", "HTTPS://EXAMPLE.COM/A", []string{"HTTPS://EXAMPLE.COM/A"}},
		{"mixed-case scheme", "Https://x.com", nil},
		{"port out of range", "http://a:99999", nil},
		{"port", "http://a:8080/x", []string{"http://a:8080/x"}},
		{"extra slashes", "https:///foo", []string{"https:///foo"}},
		{"IPv6", "https://[::1]:3000/x", []string{"https://[::1]:3000/x"}},
		{"bad IPv6", "https://[zz]/", nil},
		{"space ends it", "http://a b", []string{"http://a"}},
		{"bad escape in the path", "https://x.com/a%zz", []string{"https://x.com/a%zz"}},
		{"trailing tilde", "http://x.com/~user~", []string{"http://x.com/~user"}},
		{"inside a word", "xhttps://a.b", []string{"https://a.b"}},
		{"semicolon", "https://a.b/c;d", []string{"https://a.b/c;d"}},
		{"quote", `https://a.b/"q"`, []string{"https://a.b/"}},
		{"apostrophe", "it's https://a.b/c's", []string{"https://a.b/c"}},
		{"no-break space ends it", "https://a.b/\u00a0x", []string{"https://a.b/"}},
		{"em space ends it", "https://a.b/\u2003x", []string{"https://a.b/"}},
		{"zero-width space does not", "https://a.b/\u200bx", []string{"https://a.b/\u200bx"}},
		{"BOM ends it", "https://a.b/\ufeffx", []string{"https://a.b/"}},
		{"non-ASCII host and path", "https://例え.jp/パス", []string{"https://例え.jp/パス"}},
		{"fragment", "http://a.b/c#frag!", []string{"http://a.b/c#frag"}},
		{"empty port", "https://a.b:/x", []string{"https://a.b:/x"}},
		{"empty credentials", "https://@x.com", []string{"https://@x.com"}},
		{"credentials", "https://u:p@x.com/", []string{"https://u:p@x.com/"}},
		{"dash host", "http://-", []string{"http://-"}},
		{"empty label", "http://a..b", []string{"http://a..b"}},
		{"bracket", "https://a.b/c]", []string{"https://a.b/c"}},
		{"escaped host", "http://%41.com", []string{"http://%41.com"}},
		{"escaped slash in host", "http://a%2Fb.com", nil},
		{"five IPv4 parts", "http://1.2.3.4.5", nil},
		{"IPv4 part too large", "http://999.1.1.1", nil},
		{"port zero", "http://x.com:0", []string{"http://x.com:0"}},
		{"underscore host", "http://a_b.com", []string{"http://a_b.com"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, m := range FindURLs(tt.text) {
				got = append(got, m.URL)
				if tt.text[m.Start:m.End] != m.URL {
					t.Errorf("offsets [%d,%d) give %q, not %q", m.Start, m.End, tt.text[m.Start:m.End], m.URL)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FindURLs(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestFindURLsOffsets(t *testing.T) {
	// ui.test.ts: reports string offsets.
	m := FindURLs("go: https://a.b/c")
	if len(m) != 1 || m[0].Start != 4 || m[0].End != 17 {
		t.Fatalf("got %+v, want [4,17)", m)
	}
	// An ASCII case from Node: the match starts inside a word.
	m = FindURLs("xhttps://a.b")
	if len(m) != 1 || m[0].Start != 1 || m[0].End != 12 {
		t.Fatalf("got %+v, want [1,12)", m)
	}
}

// Hosts checked with new URL() in Node 22.
func TestIsURLHosts(t *testing.T) {
	tests := map[string]bool{
		"http://0x7f.1/":     true,
		"http://1.2.3.256":   false,
		"http://1.2.65535":   true,
		"http://1.2.65536":   false,
		"http://0x/":         true,
		"http://09.1.1.1":    false,
		"http://1.2.3.4.":    true,
		"http://a.1":         false,
		"http://u@":          false,
		"https://:80/":       false,
		"https://[1.2.3.4]/": false,
		"http://a%zz.com":    false,
		"http://a%00b.com":   false,
		"http://a:8a":        false,
		"http://a:+80":       false,
		"http://[::1]x":      false,
		"http://4294967295":  true,
		"http://4294967296":  false,
		"http://a.0x":        false,
	}
	for in, want := range tests {
		if got := isURL(in); got != want {
			t.Errorf("isURL(%q) = %v, want %v", in, got, want)
		}
	}
}

func lineCells(s string, cols int) []LineCell {
	row := make([]LineCell, cols)
	for i := range row {
		row[i] = LineCell{Width: 1}
		if i < len(s) {
			row[i].Text = s[i : i+1]
		}
	}
	return row
}

func TestLayoutLine(t *testing.T) {
	// ui.test.ts: maps offsets across wrapped rows and trims the last row.
	// Positions are 0-based here: xterm's {x: 1, y: 11} is {Col: 0, Row: 10}.
	text, cells := LayoutLine([][]LineCell{lineCells("abcd", 4), lineCells("ef", 4)}, 10)
	if text != "abcdef" {
		t.Fatalf("text = %q", text)
	}
	if cells[0] != (CellPos{Col: 0, Row: 10, Width: 1}) || cells[5] != (CellPos{Col: 1, Row: 11, Width: 1}) {
		t.Fatalf("cells[0] = %+v, cells[5] = %+v", cells[0], cells[5])
	}
	if len(cells) != len(text) {
		t.Fatalf("%d cells for %d bytes", len(cells), len(text))
	}

	// ui.test.ts: keeps cells aligned after wide and multi-unit characters.
	// "漢" spans two cells, the second a width-0 placeholder; "😀" is two
	// UTF-16 units there and four bytes here.
	row := []LineCell{{"漢", 2}, {"", 0}, {"😀", 2}, {"", 0}, {"h", 1}}
	text, cells = LayoutLine([][]LineCell{row}, 0)
	if text != "漢😀h" {
		t.Fatalf("text = %q", text)
	}
	h := len("漢😀")
	if cells[h] != (CellPos{Col: 4, Row: 0, Width: 1}) {
		t.Errorf("cell of h = %+v", cells[h])
	}
	if cells[len("漢")] != (CellPos{Col: 2, Row: 0, Width: 2}) {
		t.Errorf("first byte of the emoji = %+v", cells[len("漢")])
	}
}
