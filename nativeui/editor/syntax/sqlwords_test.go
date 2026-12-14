package syntax

import (
	"slices"
	"testing"
)

func TestSQLWordsListsKeywordsAndTypes(t *testing.T) {
	kw, types := SQLWords()
	if !slices.Contains(kw, "select") && !slices.Contains(kw, "SELECT") {
		t.Errorf("keywords %d, no select", len(kw))
	}
	if len(types) == 0 {
		t.Error("no types")
	}
}
