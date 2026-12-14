package platform

import (
	"strings"
	"testing"
)

func TestFilterExtensions(t *testing.T) {
	for _, tc := range []struct {
		filters []FileFilter
		want    string
	}{
		{nil, ""},
		{[]FileFilter{{Pattern: "*.png; *.jpg"}, {Pattern: "*.gif"}}, "png,jpg,gif"},
		{[]FileFilter{{Pattern: "*.png"}, {Pattern: "*"}}, ""},
		{[]FileFilter{{Pattern: "Makefile"}}, ""},
		{[]FileFilter{{Pattern: "*.tar.gz"}}, ""},
	} {
		if got := strings.Join(filterExtensions(tc.filters), ","); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.filters, got, tc.want)
		}
	}
}

func TestSplitSuggested(t *testing.T) {
	for _, tc := range [][3]string{
		{"", "", ""},
		{"a.csv", "", "a.csv"},
		{"/x/y/a.csv", "/x/y", "a.csv"},
	} {
		if d, n := splitSuggested(tc[0]); d != tc[1] || n != tc[2] {
			t.Errorf("%q: %q %q", tc[0], d, n)
		}
	}
}
