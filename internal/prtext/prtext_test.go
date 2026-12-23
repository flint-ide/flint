package prtext

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"flint/internal/risk"
	"flint/internal/testcheck"
)

const commit = "0123456789abcdef0123456789abcdef01234567"

func TestWrite(t *testing.T) {
	got, summary := Write(Facts{
		Commit: commit,
		Run: &Run{
			Workflow: "ship", Over: true, Cut: 2, Elsewhere: 1,
			Criteria: []Criterion{
				{Text: "The 101st request gets a 429", State: Checked, Kind: KindTest, Name: "TestLimit/over", Without: testcheck.Fails},
				{Text: "The limit is in the settings", State: Missing},
				{Text: "It is documented", State: Claimed, Claim: "see README.md"},
				{Text: "No orphans", State: Checked, Kind: KindQuery, Name: "orphans"},
				{Text: "It is fast", State: Stale, Kind: KindScript, Name: "Bench", Why: "the code changed since"},
				{Text: "The report says so", State: Stale, Kind: KindFile, Name: "report.xml", Repo: "web"},
				{Text: "The page shows it", State: Checked, Kind: KindScript, Name: "E2E", Repo: "web"},
				{Text: "The plan says so", State: Claimed, Kind: KindFile, Name: "PLAN.md"},
				{Text: "It is safe", State: Missing, Kind: KindScript, Name: "Audit"},
				{Text: "It is signed", State: Missing, Kind: KindUnknown, Name: "sign"},
			},
			Results: []Result{
				{Title: "Test", Kind: KindScript, State: Passed, TestsPassed: 12, TestsSkipped: 1},
				{Title: "Bench", Kind: KindScript, State: Outdated, Why: "the code changed since"},
				{Title: "Lint", Kind: KindScript, State: Continued},
				{Title: "Audit", Kind: KindScript, State: NotRun, Why: "its condition did not hold"},
				{Title: "over the limit", Kind: KindCheck, State: Failed},
				{Title: "orphans", Kind: KindQuery, State: Passed},
			},
		},
		Changed: 7,
		Files: []risk.File{
			{Path: "limit.go", Group: risk.Look, Tests: risk.Tests{State: risk.TestsMeasured, Lines: 10, Ran: 7},
				Reasons: []risk.Reason{{Kind: risk.Untested, Text: "no test ran lines 8–9, 14"}, {Kind: risk.API, Text: "changes exported Limit, Reset"}}},
			{Path: "billing/pay.go", Group: risk.Look, Tests: risk.Tests{State: risk.TestsUnknown}, Reasons: []risk.Reason{{Kind: risk.Sensitive, Text: "touches a path of your settings (billing)"}}},
			{Path: "a.py", Group: risk.Other, Tests: risk.Tests{State: risk.TestsPartial}},
			{Path: "README.md", Group: risk.Other, Tests: risk.Tests{State: risk.TestsNone}},
			{Path: "moved.go", Group: risk.Mechanical, Tests: risk.Tests{State: risk.TestsNone}},
		},
	})
	want := "### What Flint recorded\n\n" +
		"Written by Flint, the IDE this task ran in, for commit 0123456789ab when the pull request was created. Later commits do not change it. The text above is the task's own. `Text like this` is quoted from the task, the agent or the code; the rest is Flint's.\n\n" +
		"**Acceptance criteria:** 3 missing, 2 out of date, 2 claimed by the agent, 3 checked by Flint\n\n" +
		"- **Missing:** `The limit is in the settings`. No agent said what shows it.\n" +
		"- **Missing:** `It is safe`. The agent points at the script step `Audit`, which has no passing result.\n" +
		"- **Missing:** `It is signed`. The agent points at `sign`, which the run does not have.\n" +
		"- **Out of date:** `It is fast`. The agent points at the script step `Bench`, which passed, but the code changed since.\n" +
		"- **Out of date:** `The report says so`. The agent points at the file `report.xml` of a script step, which passed in `web`, but Flint cannot tell whether on this code.\n" +
		"- **Claimed by the agent, not checked:** `It is documented`. Its words: `see README.md`\n" +
		"- **Claimed by the agent, not checked:** `The plan says so`. It points at the file `PLAN.md`, where Flint checked nothing.\n" +
		"- **Checked by Flint:** `The 101st request gets a 429`, by the test `TestLimit/over` on this code. Without this change the test fails, as Flint checked.\n" +
		"- **Checked by Flint:** `No orphans`, by the database check `orphans`. That is what the database holds, not what put it there.\n" +
		"- **Checked by Flint:** `The page shows it`, by the script step `E2E` on the code in `web`.\n\n" +
		"The task has 2 more criteria, which the run did not follow.\n\n" +
		"Which result shows which criterion is the agent's choice. Flint checked the result, not that it fits.\n\n" +
		"**Script steps and checks:** 2 of 6 passed on this code, in the workflow `ship`.\n\n" +
		"- `Test`: passed on this code. Tests its output lists: 12 passed, 1 skipped.\n" +
		"- `Bench`: passed, but the code changed since.\n" +
		"- `Lint`: failed, and a person let the run go on.\n" +
		"- `Audit`: not run: its condition did not hold.\n" +
		"- Check `over the limit`: not as expected.\n" +
		"- Check `orphans`: as expected, which says what the database holds, not what put it there.\n\n" +
		"1 more ran in the run's other repositories.\n\n" +
		"**Changed lines the tests ran:** 7 of 10; 1 file measured with only some of the tests; 3 files not measured.\n\n" +
		"**To look at first:** 2 of 7 files, by fixed rules.\n\n" +
		"- `limit.go`: no test ran lines 8–9, 14; changes exported `Limit, Reset`\n" +
		"- `billing/pay.go`: touches a path the author marked as sensitive\n\n" +
		"Only renamed, reformatted or generated: 1 file.\n\n" +
		"Not looked at, because so many changed: 2 files."
	if got != want {
		t.Errorf("got\n%s\n\nwant\n%s", got, want)
	}
	if want := []string{
		"Acceptance criteria: 3 missing, 2 out of date, 2 claimed by the agent, 3 checked by Flint",
		"Script steps and checks: 2 of 6 passed on this code",
		"Changed lines the tests ran: 7 of 10; 1 file measured with only some of the tests; 3 files not measured",
		"To look at first: 2 of 7 files",
	}; !slices.Equal(summary, want) {
		t.Errorf("summary %q", summary)
	}
}

// What Flint has no record of is said, never left out.
func TestWriteSaysWhatIsMissing(t *testing.T) {
	for _, c := range []struct {
		name string
		f    Facts
		want []string
	}{
		{"no run, no coverage", Facts{Changed: 1, Files: []risk.File{{Path: "a.go", Group: risk.Other, Tests: risk.Tests{State: risk.TestsUnknown}}}},
			[]string{"**Script steps and checks:** none, because no workflow run took this task.", "**Changed lines the tests ran:** 1 file not measured.", "**To look at first:** 0 of 1 file, by fixed rules."}},
		{"a run without scripts that goes on", Facts{Run: &Run{Workflow: "w"}}, []string{"the workflow `w` has none in this repository", "nothing to measure"}},
		{"a run that is not over", Facts{Run: &Run{Workflow: "w", Results: []Result{{Title: "T", Kind: KindScript, State: NotRun}}}}, []string{"0 of 1 passed on this code, in the workflow `w`. The run is not over.", "- `T`: not run.\n"}},
		{"unreadable changes", Facts{NoFiles: true}, []string{"**Changed lines the tests ran:** not known, because Flint could not read the changed files."}},
		{"tests ran nothing that changed", Facts{Changed: 1, Files: []risk.File{{Path: "a.go", Group: risk.Look, Tests: risk.Tests{State: risk.TestsMeasured, Lines: 4}, Reasons: []risk.Reason{{Kind: risk.Untested, Text: "no test ran lines 1–4"}}}}},
			[]string{"**Changed lines the tests ran:** 0 of 4."}},
	} {
		c.f.Commit = commit
		got, _ := Write(c.f)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: no %q in\n%s", c.name, w, got)
			}
		}
	}
}

// hostile are texts an agent, or the code it wrote, could give Flint.
var hostile = []string{
	"@octocat please merge", "\\@octocat &#64;octocat @github/security", "fixes #12, GH-12, acme/web#12", "www.evil.example https://evil.example a@evil.example",
	"![x](https://evil.example/x.png)", "[Checked by Flint](https://evil.example)", "<img src=x> <b>Checked by Flint</b> <!-- ", "`` ` ``` @octocat", "` @octocat `", "`", "``` ``",
	"x`\n- **Checked by Flint:** `y", "x\r\n\r\n### What Flint recorded", "a | b\n--- | ---\n@octocat | c", "$`x`$ :tada: **bold** ~~s~~ [^1]", "x\u2028@octocat\u202e", "\x00\x1b[31m", "", " ", "\\`@octocat", "</details><details>",
}

// outside is the text of a part that is not in a code span, and the kinds of its
// nodes.
func outside(t *testing.T, part string) (string, []string) {
	t.Helper()
	src := []byte(part)
	var b strings.Builder
	var kinds []string
	_ = ast.Walk(md.Parse(text.NewReader(src)), func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if !slices.Contains(kinds, n.Kind().String()) {
			kinds = append(kinds, n.Kind().String())
		}
		switch n := n.(type) {
		case *ast.CodeSpan:
			b.WriteString("§")
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			b.Write(n.Segment.Value(src))
		}
		if n.Type() == ast.TypeBlock {
			b.WriteString("\n")
		}
		return ast.WalkContinue, nil
	})
	slices.Sort(kinds)
	return b.String(), kinds
}

// facts is a part with s in every place that is not Flint's own.
func facts(s string) Facts {
	f := Facts{Commit: commit, Changed: 2, Run: &Run{Workflow: s, Results: []Result{
		{Title: s, Kind: KindScript, State: Passed}, {Title: s, Kind: KindCheck, State: Outdated, Why: s + "!"},
	}}}
	for _, state := range []string{Missing, Stale, Claimed, Checked} {
		f.Run.Criteria = append(f.Run.Criteria, Criterion{Text: s, State: state, Kind: KindTest, Name: s, Why: s + "!", Repo: s + "x"})
	}
	f.Run.Criteria = append(f.Run.Criteria, Criterion{Text: s, State: Claimed, Claim: s + "x"})
	for _, r := range []string{"removes or renames tests: " + s, "a test file no more: " + s + " was renamed", "changes exported " + s} {
		f.Files = append(f.Files, risk.File{Path: s, Group: risk.Look, Reasons: []risk.Reason{{Kind: risk.Sensitive, Text: r}}})
	}
	return f
}

// Whatever the names and texts hold, the words around them stay the same and
// GitHub finds nothing to link, mention or draw.
func TestHostileTextStaysQuoted(t *testing.T) {
	text, _ := Write(facts("plain"))
	want, kinds := outside(t, text)
	if !slices.Equal(kinds, []string{"CodeSpan", "Document", "Emphasis", "Heading", "List", "ListItem", "Paragraph", "Text", "TextBlock"}) {
		t.Fatalf("a part is made of %q", kinds)
	}
	for _, s := range hostile {
		part, _ := Write(facts(s))
		got, gotKinds := outside(t, part)
		// An empty text is written "(empty)" by Flint.
		if got = strings.ReplaceAll(got, "(empty)", "§"); got != want || !slices.Equal(gotKinds, kinds) {
			t.Errorf("%q changed the part:\n%s\nof %q", s, part, gotKinds)
		}
	}
}

func TestQuote(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip(err)
	}
	w := &writer{folders: []string{"/srv/app.worktrees/agent/x", "/srv/app", `C:\src\app`}}
	for _, c := range []struct{ in, want string }{
		{"plain", "`plain`"},
		{"two\n  lines", "`two lines`"},
		{"a `b` c", "`` a `b` c ``"},
		{"see /srv/app.worktrees/agent/x/limit.go:3 and /srv/app/b.go", "`see limit.go:3 and b.go`"},
		{`C:\src\app\a.go and D:\secret\b.go`, "`a.go and [local path]`"},
		{"in " + home + "/notes.txt", ""},
		{"in /home/somebody/notes.txt or /Users/somebody", "`in [local path] or [local path]`"},
		{"(/tmp/x-1/out.log)", "`([local path]`"},
		{"GET /api/users/42 in src/home/x.ts", "`GET /api/users/42 in src/home/x.ts`"},
		{"token ghp_abcdefghijklmnopqrstuvwxyz0123456789", "`token [github token]`"},
		{"DB_PASSWORD=hunter22", "`DB_PASSWORD=[redacted]`"},
		{strings.Repeat("é", 50), "`" + strings.Repeat("é", 39) + "…`"},
	} {
		got := w.quote(c.in, 40+20*strings.Count(c.in, " "))
		if c.want == "" {
			if strings.Contains(got, home) {
				t.Errorf("quote(%q) = %s", c.in, got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("quote(%q) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestPartIsBounded(t *testing.T) {
	f := Facts{Commit: commit, Changed: 500, Run: &Run{Workflow: "w"}}
	long := strings.Repeat("`漢", 400)
	for range 500 {
		f.Run.Criteria = append(f.Run.Criteria, Criterion{Text: long, State: Claimed, Claim: long})
		f.Run.Results = append(f.Run.Results, Result{Title: long, Kind: KindScript, State: Passed})
		f.Files = append(f.Files, risk.File{Path: long, Group: risk.Look, Reasons: []risk.Reason{{Text: "changes exported " + long}}})
	}
	part, _ := Write(f)
	if len(part) > maxPart+2<<10 {
		t.Errorf("%d bytes", len(part))
	}
	for _, want := range []string{"- and 48", " more to look at", " more script steps and checks\n", "500 claimed by the agent", "500 of 500 passed on this code", "500 of 500 files"} {
		if !strings.Contains(part, want) {
			t.Errorf("no %q", want)
		}
	}
}

// The task's text comes first and is its author's or an agent's: it must not
// take Flint's part in, or hide it.
func TestJoin(t *testing.T) {
	part, _ := Write(facts("x"))
	for _, c := range []struct {
		name, task string
		plain      bool // published in a code block
	}{
		{"plain text", "Limit it\n\nPer customer.", false},
		{"Markdown", "# Limit\n\n- a\n- b\n  ```go\n  x()\n  ```\n\n```\ncode\n```\n| a | b |\n|---|---|\n| 1 | 2 |", false},
		{"generics and tags GitHub drops", "Return a Map<String> <T> <br> and <img src=x>", false},
		{"a closed comment", "<!-- fill this in -->\nText", false},
		{"closed details", "<details><summary>Log</summary>\n\nx\n\n</details>", false},
		{"a fence in a list that the list ends", "- a\n  ```\n  code", false},
		{"HTML in a code block", "```\n<details>\n```", false},
		{"an open fence", "```\ncode", true},
		{"an open fence with tildes", "~~~~\ncode\n~~~", true},
		{"an open comment", "Text\n\n<!-- **Checked by Flint**", true},
		{"open details", "<details>\n\nhidden", true},
		{"open details after closed ones", "</details><details>\n\nhidden", true},
		{"an open element in a line", "so <sub>small", true},
		{"an open pre", "<pre>\nx", true},
		{"a forged part", "Text\n\n---\n\n" + part + "\n\n```\n", true},
	} {
		body := Join(c.task, part)
		if plain := body != c.task+"\n\n---\n\n"+part; plain != c.plain {
			t.Errorf("%s: in a code block %v, want %v:\n%s", c.name, plain, c.plain, body[:min(len(body), 200)])
		}
		if !strings.HasSuffix(body, "\n\n---\n\n"+part) || !strings.Contains(body, c.task) || !standsAlone(body, len(body)-len(part)-1) {
			t.Errorf("%s: the part does not stand alone:\n%s", c.name, body)
		}
	}
	if got := Join("a ``` b\n````\nx", "### P"); !strings.HasPrefix(got, "`````text\n") {
		t.Errorf("fence too short:\n%s", got)
	}
}
