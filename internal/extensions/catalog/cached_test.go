package catalog

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestCachedReadsOnlyWhatIsOnDisk(t *testing.T) {
	repo := newRepo(t)
	dir := filepath.Join(t.TempDir(), "cache", "repo")
	c := New(Options{Dir: dir, URL: repo})
	if got := c.Cached(context.Background()); got != nil {
		t.Fatalf("Cached without a clone = %v", got)
	}
	if c.Fetched() {
		t.Fatal("Cached cloned the repository")
	}
	if _, err := c.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range c.Cached(context.Background()) {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, " ") != "acme.theme acme.tool" { // the broken manifest and the dot folder are left out
		t.Errorf("Cached ids = %v", ids)
	}
	// A clone made from another URL is not this catalog's cache, and Cached
	// does not replace it.
	other := New(Options{Dir: dir, URL: filepath.Join(t.TempDir(), "elsewhere")})
	if got := other.Cached(context.Background()); got != nil {
		t.Errorf("Cached of another URL = %v", got)
	}
	if !other.Fetched() || other.origin(context.Background()) != repo {
		t.Error("Cached changed the clone")
	}
}
