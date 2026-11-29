package conpty

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func decode(block []uint16) []string {
	var out []string
	start := 0
	for i, c := range block {
		if c == 0 {
			if i == start {
				break
			}
			out = append(out, string(utf16.Decode(block[start:i])))
			start = i + 1
		}
	}
	return out
}

func TestEnvironmentBlock(t *testing.T) {
	tests := []struct {
		name string
		env  []string
		want []string
	}{
		{"sorted", []string{"b=2", "A=1"}, []string{"A=1", "b=2"}},
		{"case-insensitive, last wins", []string{"Path=C:\\a", "PATH=C:\\b"}, []string{"PATH=C:\\b"}},
		{"value may hold =", []string{"X=a=b"}, []string{"X=a=b"}},
		{"drive entry", []string{"=C:=C:\\x", "A=1"}, []string{"=C:=C:\\x", "A=1"}},
		{"not an entry", []string{"novalue", "A=1"}, []string{"A=1"}},
		{"unicode", []string{"N=ł"}, []string{"N=ł"}},
	}
	for _, tt := range tests {
		block, err := environmentBlock(tt.env)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if n := len(block); n < 2 || block[n-1] != 0 || block[n-2] != 0 {
			t.Errorf("%s: block is not double-NUL-terminated", tt.name)
		}
		if got := decode(block); strings.Join(got, "\x00") != strings.Join(tt.want, "\x00") {
			t.Errorf("%s: block = %q, want %q", tt.name, got, tt.want)
		}
	}
	if _, err := environmentBlock([]string{"A=1\x00B=2"}); err == nil {
		t.Error("a NUL must be refused")
	}
	if block, _ := environmentBlock(nil); len(block) != 2 {
		t.Errorf("empty block = %v, want two NULs", block)
	}
}
