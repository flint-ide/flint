package workflows

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestParseCriteria(t *testing.T) {
	many := "## Acceptance criteria\n"
	for i := range MaxCriteria + 3 {
		many += fmt.Sprintf("- c%d\n", i+1)
	}
	for _, c := range []struct {
		name, text string
		want       []string
		cut        int
	}{
		{"no section", "Limit it.\n\nDone when:\n- 429\n", nil, 0},
		{"a plain list", "Limit it\n\n## Acceptance criteria\n- one\n- two\n", []string{"one", "two"}, 0},
		{"every marker, any level and case", "# ACCEPTANCE criteria:\r\n* a\r\n+ b\r\n1. c\r\n2) d\r\n", []string{"a", "b", "c", "d"}, 0},
		{"checkboxes prove nothing", "## Acceptance criteria\n- [ ] open\n- [x] ticked\n- [ ]\n", []string{"open", "ticked"}, 0},
		{"wrapped and nested lines belong to the item", "## Acceptance criteria\n- first\n  goes on\nand on\n  - nested\n\n  a paragraph of it\n- second\n", []string{"first goes on and on nested a paragraph of it", "second"}, 0},
		{"text around the list", "## Acceptance criteria\nAll of these:\n\n- one\n\nThis work item spans the repositories api, web.\n", []string{"one"}, 0},
		{"the next heading ends it", "## Acceptance criteria\n- one\n### Notes\n- not this\n## Acceptance criteria\n- nor this\n", []string{"one"}, 0},
		{"a heading in a code block", "```md\n## Acceptance criteria\n- quoted\n```\n~~~\n## Acceptance criteria\n~~~\n- text\n", nil, 0},
		{"a code block in the list", "## Acceptance criteria\n- one\n```\n- code\n```\n- two\n", []string{"one", "two"}, 0},
		{"only like the heading", "## Acceptance criteria for later\n- one\n#Acceptance criteria\n- two\n", nil, 0},
		{"the empty template", "What to do.\n\n## Acceptance criteria\n- \n", nil, 0},
		{"hidden characters go", "## Acceptance criteria\n- a\u202eb\u200bc\n", []string{"a b c"}, 0},
		{"long ones are cut", "## Acceptance criteria\n- " + strings.Repeat("é", MaxCriterion+9), []string{strings.Repeat("é", MaxCriterion-1) + "…"}, 0},
	} {
		got, cut := parseCriteria(c.text)
		if !slices.Equal(got, c.want) || cut != c.cut {
			t.Errorf("%s: %q, cut %d", c.name, got, cut)
		}
	}
	if got, cut := parseCriteria(many); len(got) != MaxCriteria || got[MaxCriteria-1] != "c20" || cut != 3 {
		t.Errorf("too many: %q, cut %d", got, cut)
	}
}
