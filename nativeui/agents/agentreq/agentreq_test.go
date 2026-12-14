package agentreq

import "testing"

func TestFencedAndCut(t *testing.T) {
	if got := Fenced("a ```` b", "sql"); got != "`````sql\na ```` b\n`````" {
		t.Errorf("%q", got)
	}
	if got := Fenced("x", ""); got != "```\nx\n```" {
		t.Errorf("%q", got)
	}
	if Cut("héllo", 2) != "hé…" || Cut("abc", 3) != "abc" {
		t.Error("Cut")
	}
}
