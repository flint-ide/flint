package workflows

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMatchPath(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"*.md", "README.md", true},
		{"*.md", "docs/guide/intro.md", true},
		{"*.md", "README.mdx", false},
		{"*.md", ".md", true},
		{"README.md", "docs/README.md", true},
		{"?.go", "a.go", true},
		{"?.go", "ab.go", false},
		{"docs/**", "docs/a.md", true},
		{"docs/**", "docs/a/b/c.md", true},
		{"docs/**", "docs", false},
		{"docs/**", "src/docs/a.md", false},
		{"docs/", "docs/a.md", true},
		{"/docs/*.md", "docs/a.md", true},
		{"docs/*.md", "docs/a/b.md", false},
		{"**/test/*.go", "test/a.go", true},
		{"**/test/*.go", "x/y/test/a.go", true},
		{"src/**/*.ts", "src/a.ts", true},
		{"src/**/*.ts", "src/a/b/c.ts", true},
		{"src/**/*.ts", "lib/a.ts", false},
		{"*", ".github", true},
		{".github/**", ".github/workflows/ci.yml", true},
		{"internal/*/api_*.go", "internal/git/api_x.go", true},
		{"a*b*c", "aXbYc", true},
		{"a*b*c", "aXbY", false},
		{"**", "anything/at/all", true},
		{"a/**/**/b", "a/b", true},
		{"a/**/**/b", "a/x/y/b", true},
		{"a/**/b/**/c", "a/b/c", true},
		{"a/**/b/**/c", "a/x/b/y/z/c", true},
		{"a/**/b/**/c", "a/x/c", false},
		{"**/**", "x", true},
		{"a/**/**", "a", false},
		{"a/**/**", "a/x", true},
	}
	for _, c := range cases {
		if got := matchPath(c.pattern, c.path); got != c.want {
			t.Errorf("matchPath(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
	if ok, p, err := anyMatch(t.Context(), []string{"docs/**", "*.md"}, []string{"main.go", "x/README.md"}); !ok || p != "x/README.md" || err != nil {
		t.Errorf("anyMatch = %v, %q, %v", ok, p, err)
	}
}

// A pattern of many ** against a deep path that does not match takes
// polynomial time, not exponential: the format accepts ~66 ** in 200 bytes.
func TestMatchPathBoundedTime(t *testing.T) {
	cases := []struct{ pattern, path string }{
		{strings.Repeat("**/a/", 12) + "zz", strings.Repeat("a/", 15) + "b"},
		{strings.Repeat("**/", 66) + "zz", strings.Repeat("a/", 15) + "b"},
		{strings.Repeat("*a", 30) + "z", strings.Repeat("a", 60)},
	}
	for _, c := range cases {
		start := time.Now()
		for range 1000 {
			if matchPath(c.pattern, c.path) {
				t.Fatalf("%q matched %q", c.pattern, c.path)
			}
		}
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%q: 1000 matches took %v", c.pattern, d)
		}
	}
}

// anyMatch ends when its context does (Stop).
func TestAnyMatchStops(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	paths := make([]string, 20000)
	for i := range paths {
		paths[i] = "src/a.go"
	}
	if ok, _, err := anyMatch(ctx, []string{"*.md"}, paths); ok || err == nil {
		t.Errorf("anyMatch after cancel = %v, %v", ok, err)
	}
}
