package workflows

import "testing"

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
	}
	for _, c := range cases {
		if got := matchPath(c.pattern, c.path); got != c.want {
			t.Errorf("matchPath(%q, %q) = %v, want %v", c.pattern, c.path, got, c.want)
		}
	}
	if ok, p := anyMatch([]string{"docs/**", "*.md"}, []string{"main.go", "x/README.md"}); !ok || p != "x/README.md" {
		t.Errorf("anyMatch = %v, %q", ok, p)
	}
}
