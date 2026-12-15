package git

// Pure helpers, each a port of a web UI function named in its comment; they
// need no window and no backend.

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	igit "flint/internal/git"
	"flint/internal/textdiff"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
)

// kindLetter is the change-kind badge of a Commit panel row
// (CommitPanel.tsx KIND_LETTER).
func kindLetter(kind string) string {
	switch kind {
	case igit.Modified:
		return "M"
	case igit.Added:
		return "A"
	case igit.Deleted:
		return "D"
	case igit.Renamed:
		return "R"
	case igit.Copied:
		return "C"
	case igit.TypeChange:
		return "T"
	case igit.Conflicted:
		return "!"
	}
	return "?"
}

// stashKindLetter is the badge of a stash's file (StashSection.tsx
// KIND_LETTER: untracked is "U" there).
func stashKindLetter(kind string) string {
	if kind == igit.Untracked {
		return "U"
	}
	return kindLetter(kind)
}

// kindColor is the colour of a change kind (style.css .change-kind.*:
// modified and renamed --info, added --ok, deleted --fg-faint, conflicted
// --danger, untracked --untracked; copied and typechange keep --fg).
func kindColor(kind string) string {
	switch kind {
	case igit.Modified, igit.Renamed:
		return "--info"
	case igit.Added:
		return "--ok"
	case igit.Deleted:
		return "--fg-faint"
	case igit.Untracked:
		return "--untracked"
	case igit.Conflicted:
		return "--danger"
	}
	return "--fg"
}

// group is a group of the Commit panel (CommitPanel.tsx Group).
type group struct {
	key, title string
	files      []igit.FileChange
}

// groupsOf splits a status into Merge Conflicts, Changes and Unversioned
// Files, leaving out empty groups (CommitPanel.tsx groupsOf).
func groupsOf(st *igit.Status) []group {
	if st == nil {
		return nil
	}
	gs := []group{{key: "conflicts", title: "Merge Conflicts"}, {key: "changes", title: "Changes"}, {key: "untracked", title: "Unversioned Files"}}
	for _, f := range st.Files {
		switch f.Kind {
		case igit.Conflicted:
			gs[0].files = append(gs[0].files, f)
		case igit.Untracked:
			gs[2].files = append(gs[2].files, f)
		default:
			gs[1].files = append(gs[1].files, f)
		}
	}
	out := gs[:0]
	for _, g := range gs {
		if len(g.files) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// selectionKey keys a file in the commit selection: absolute, so several
// repositories never clash (store/git.ts selectionKey).
func selectionKey(root string, f igit.FileChange) string { return root + "/" + f.Path }

// selection is what the next commit includes (store/git.ts excluded and
// includedUntracked): every change but the unticked ones, and the
// untracked files that were ticked (IntelliJ's defaults).
type selection struct {
	excluded          map[string]bool
	includedUntracked map[string]bool
}

func newSelection() selection {
	return selection{excluded: map[string]bool{}, includedUntracked: map[string]bool{}}
}

func (s selection) included(root string, f igit.FileChange) bool {
	k := selectionKey(root, f)
	if f.Kind == igit.Untracked {
		return s.includedUntracked[k]
	}
	return !s.excluded[k]
}

func (s selection) toggle(root string, f igit.FileChange) {
	k := selectionKey(root, f)
	if f.Kind == igit.Untracked {
		s.includedUntracked[k] = !s.includedUntracked[k]
	} else {
		s.excluded[k] = !s.excluded[k]
	}
}

func (s selection) setGroup(root string, files []igit.FileChange, include bool) {
	for _, f := range files {
		k := selectionKey(root, f)
		if f.Kind == igit.Untracked {
			s.includedUntracked[k] = include
		} else {
			s.excluded[k] = !include
		}
	}
}

// forget drops the ticks of the given repositories (after their commit).
func (s selection) forget(roots []string) {
	for _, m := range []map[string]bool{s.excluded, s.includedUntracked} {
		for k := range m {
			for _, r := range roots {
				if strings.HasPrefix(k, r+"/") {
					delete(m, k)
				}
			}
		}
	}
}

// repoStatus is one repository with its status.
type repoStatus struct {
	root   string
	status igit.Status
}

// repoChanges are the changed files of one repository (store/git.ts RepoChanges).
type repoChanges struct {
	root  string
	files []igit.FileChange
}

// tickedIn are the files of st the next commit includes (no conflicts).
func tickedIn(sel selection, root string, st igit.Status) []igit.FileChange {
	var out []igit.FileChange
	for _, f := range st.Files {
		if f.Kind != igit.Conflicted && sel.included(root, f) {
			out = append(out, f)
		}
	}
	return out
}

// commitTargets is what Commit commits: the ticked files of each repository,
// one commit each; with amend, the shown repository only (store/git.ts
// commitTargets).
func commitTargets(repos []repoStatus, shown string, sel selection, amend bool) []repoChanges {
	if amend {
		if shown == "" {
			return nil
		}
		t := repoChanges{root: shown}
		for _, r := range repos {
			if r.root == shown {
				t.files = tickedIn(sel, r.root, r.status)
			}
		}
		return []repoChanges{t}
	}
	var out []repoChanges
	for _, r := range repos {
		if files := tickedIn(sel, r.root, r.status); len(files) > 0 {
			out = append(out, repoChanges{r.root, files})
		}
	}
	return out
}

// commitPaths are the paths to commit or roll back: a rename's old path too,
// so its deletion is included (store/git.ts commit and rollback).
func commitPaths(files []igit.FileChange) []string {
	var out []string
	seen := map[string]bool{}
	add := func(p string) {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, f := range files {
		add(f.Path)
		if f.OrigPath != "" {
			add(f.OrigPath)
		}
	}
	return out
}

// rollbackPrompt is what the rollback confirmation asks: unversioned files
// alone are a plain delete (store/git.ts rollbackPrompt).
func rollbackPrompt(files []igit.FileChange) (message, label string) {
	one := len(files) == 1
	allUntracked := true
	deletes := 0
	for _, f := range files {
		if f.Kind != igit.Untracked {
			allUntracked = false
		}
		if f.Kind == igit.Untracked || f.Kind == igit.Added {
			deletes++
		}
	}
	if allUntracked {
		what, it := strconv.Itoa(len(files))+" unversioned files", "They are"
		if one {
			what, it = files[0].Path, "It is"
		}
		return "Delete " + what + "? " + it + " removed from disk and cannot be restored.", "Delete"
	}
	what := strconv.Itoa(len(files)) + " files"
	if one {
		what = files[0].Path
	}
	extra := ""
	if deletes > 0 {
		extra = " " + strconv.Itoa(deletes) + " new file(s) will be deleted."
	}
	return "Rollback changes in " + what + "?" + extra, "Rollback"
}

// sameStatus reports whether two statuses show the same (store/git.ts
// sameStatus): most refreshes change nothing.
func sameStatus(a *igit.Status, b igit.Status) bool {
	if a == nil {
		return false
	}
	if a.Head != b.Head || a.Branch != b.Branch || a.Upstream != b.Upstream || a.Ahead != b.Ahead || a.Behind != b.Behind || a.Operation != b.Operation {
		return false
	}
	if len(a.Files) != len(b.Files) {
		return false
	}
	for i, f := range a.Files {
		g := b.Files[i]
		if f.Path != g.Path || f.OrigPath != g.OrigPath || f.Kind != g.Kind || f.Index != g.Index || f.Worktree != g.Worktree {
			return false
		}
	}
	return true
}

// branchName is "main", or "detached 0123abc" (BranchLine, BranchWidget).
func branchName(st igit.Status) string {
	if st.Branch != "" {
		return st.Branch
	}
	return "detached " + short(st.Head)
}

// branchLine is the Commit panel's branch line (CommitPanel.tsx BranchLine):
// "main → origin/main ↑1 ↓2".
func branchLine(st igit.Status) string {
	s := branchName(st)
	if st.Upstream != "" {
		s += " → " + st.Upstream
	}
	if st.Ahead > 0 {
		s += " ↑" + strconv.Itoa(st.Ahead)
	}
	if st.Behind > 0 {
		s += " ↓" + strconv.Itoa(st.Behind)
	}
	return s
}

// branchWidget is the title bar's branch button text (TitleBar.tsx
// BranchWidget): name, ↑ahead, ↓behind, the operation and what is running.
func branchWidget(st igit.Status, busy string) string {
	if x := branchExtra(st, busy); x != "" {
		return branchName(st) + " " + x
	}
	return branchName(st)
}

// branchExtra is what follows the branch's name: ↑ahead ↓behind, the
// operation in progress and what Flint is doing.
func branchExtra(st igit.Status, busy string) string {
	s := ""
	if st.Ahead > 0 {
		s += " ↑" + strconv.Itoa(st.Ahead)
	}
	if st.Behind > 0 {
		s += " ↓" + strconv.Itoa(st.Behind)
	}
	if st.Operation != "" {
		s += " " + st.Operation
	}
	if busy != "" {
		s += " " + busy + "…"
	}
	return strings.TrimPrefix(s, " ")
}

func short(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// baseName is the last element of a slash path (store/git.ts baseName).
func baseName(p string) string { return p[strings.LastIndexByte(p, '/')+1:] }

// dirOf is a repo-relative path's folder, "" at the top (CommitPanel.tsx dirOf).
func dirOf(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return ""
	}
	return p[:i]
}

// dirname is a path's parent (store/git.ts dirname).
func dirname(p string) string {
	i := strings.LastIndexByte(p, '/')
	return p[:max(i, 1)]
}

// joinRoot joins a repo-relative path to root (lib/blame.ts joinRoot).
func joinRoot(root, rel string) string { return strings.TrimRight(root, "/") + "/" + rel }

// within reports whether path is dir or inside it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimRight(dir, "/")+"/")
}

// ---- stashes ----

var stashOn = regexp.MustCompile(`^On ([^:]+): (.*)$`)

// stashLabel turns "On main: wip" into "wip (main)"; git's default "WIP on
// main: abc123 subject" stays (StashSection.tsx stashLabel).
func stashLabel(message string) string {
	if m := stashOn.FindStringSubmatch(message); m != nil {
		return m[2] + " (" + m[1] + ")"
	}
	return message
}

// stashTip is a stash row's tooltip (StashSection.tsx).
func stashTip(s igit.Stash) string {
	t := "stash@{" + strconv.Itoa(s.Index) + "} · " + short(s.Hash) + " · " + formatDateTime(s.Time)
	if s.Untracked {
		t += "\nincludes untracked files"
	}
	return t
}

// ---- pull ----

// pullTarget is a repository the "Update Repository" picker offers
// (lib/pullTargets.ts PullTarget).
type pullTarget struct {
	root, label, branch string
	behind              int
	noUpstream, current bool
}

// repoView is one repository of a workspace of several folders
// (store/git.ts RepoView).
type repoView struct {
	folder, root string
	status       igit.Status
}

// pullTargets are the repositories to choose from, in folder order; fewer
// than two: nothing to ask (lib/pullTargets.ts pullTargets).
func pullTargets(repos []repoView, roots []string, current string) []pullTarget {
	if len(repos) < 2 {
		return nil
	}
	labels := shell.RootLabels(roots)
	out := make([]pullTarget, len(repos))
	for i, r := range repos {
		label := baseName(r.folder)
		for j, f := range roots {
			if f == r.folder && j < len(labels) {
				label = labels[j]
			}
		}
		out[i] = pullTarget{root: r.root, label: label, branch: branchName(r.status), behind: r.status.Behind,
			noUpstream: r.status.Upstream == "", current: r.root == current}
	}
	return out
}

// pullHint is next to a target's name: "main · ↓3", "main · no upstream".
func pullHint(t pullTarget) string {
	if t.noUpstream {
		return t.branch + " · no upstream"
	}
	if t.behind > 0 {
		return t.branch + " · ↓" + strconv.Itoa(t.behind)
	}
	return t.branch
}

// pullFailure is a repository whose pull failed.
type pullFailure struct{ label, err string }

// firstLine is the first non-blank line of git's error, capped at 200.
func firstLine(s string) string {
	line := ""
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			line = strings.TrimSpace(l)
			break
		}
	}
	if r := []rune(line); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return line
}

// pullSummary is the toast after pulling (lib/pullTargets.ts pullSummary).
func pullSummary(updated []string, failed []pullFailure) (string, shell.ToastKind) {
	done := "Updated " + strconv.Itoa(len(updated)) + " repositories"
	if len(updated) == 1 {
		done = "Updated " + updated[0]
	}
	if len(failed) == 0 {
		if len(updated) == 0 {
			return "Nothing to update", shell.ToastInfo
		}
		return done, shell.ToastInfo
	}
	lines := make([]string, len(failed))
	for i, f := range failed {
		lines[i] = f.label + ": " + firstLine(f.err)
	}
	errs := strings.Join(lines, "\n")
	if len(updated) > 0 {
		return done + ". Failed:\n" + errs, shell.ToastError
	}
	return "Update failed.\n" + errs, shell.ToastError
}

// ---- blame (lib/blame.ts) ----

// notCommitted stands in for lines git has no commit for.
var notCommitted = igit.BlameCommit{Hash: strings.Repeat("0", 40), Author: "Not Committed Yet", Summary: "Not committed", Uncommitted: true}

// formatDate is YYYY-MM-DD in local time, "" for 0.
func formatDate(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Local().Format("2006-01-02")
}

// formatDateTime is "YYYY-MM-DD HH:MM" in local time, "" for 0.
func formatDateTime(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Local().Format("2006-01-02 15:04")
}

// shortAuthor is the first name, capped at max runes with "…".
func shortAuthor(name string, maxLen int) string {
	f := strings.Fields(name)
	if len(f) == 0 {
		return ""
	}
	r := []rune(f[0])
	if len(r) > maxLen {
		return string(r[:maxLen-1]) + "…"
	}
	return f[0]
}

// blameLabel is the gutter text: date and short author.
func blameLabel(c igit.BlameCommit) string {
	if c.Uncommitted {
		return "Not committed"
	}
	return formatDate(c.Time) + " " + shortAuthor(c.Author, 12)
}

// blameTooltip is the hover text: full hash, author, date and summary.
func blameTooltip(c igit.BlameCommit) string {
	if c.Uncommitted {
		return "Not committed yet"
	}
	who := c.Author
	if c.Email != "" {
		who += " <" + c.Email + ">"
	}
	return c.Hash + "\n" + who + "\n" + formatDateTime(c.Time) + "\n\n" + c.Summary
}

// lineCommits is the commit of each line 1…lines (index 0 unused); lines
// without a range get notCommitted.
func lineCommits(commits []igit.BlameCommit, ranges []igit.BlameRange, lines int, untracked bool) []igit.BlameCommit {
	out := make([]igit.BlameCommit, lines+1)
	for i := range out {
		out[i] = notCommitted
	}
	if untracked {
		return out
	}
	for _, r := range ranges {
		if r.Commit < 0 || r.Commit >= len(commits) {
			continue
		}
		end := min(r.Line+r.Count, lines+1)
		for n := max(r.Line, 1); n < end; n++ {
			out[n] = commits[r.Commit]
		}
	}
	return out
}

// blameEntries are the editor's blame column for a text of lines lines.
func blameEntries(b igit.Blame, lines int) []editor.BlameEntry {
	per := lineCommits(b.Commits, b.Ranges, lines, b.Untracked)
	out := make([]editor.BlameEntry, lines)
	for i := range out {
		c := per[i+1]
		out[i] = editor.BlameEntry{Label: blameLabel(c), Tooltip: blameTooltip(c), Uncommitted: c.Uncommitted}
	}
	return out
}

// lineCount is the number of lines of a text as the editor counts them.
func lineCount(text string) int { return strings.Count(text, "\n") + 1 }

// gitMarks turns the backend's 1-based line marks into the editor's
// 0-based ones, dropping those outside the text (lib/gitGutter.ts markerSet).
func gitMarks(marks []textdiff.LineMark, lines int) []editor.GitMark {
	out := []editor.GitMark{}
	for _, m := range marks {
		if m.Line < 1 || m.Line > lines {
			continue
		}
		var k editor.LineChange
		switch m.Kind {
		case textdiff.Added:
			k = editor.LineAdded
		case textdiff.Modified:
			k = editor.LineModified
		case textdiff.Deleted:
			k = editor.LineDeleted
		default:
			continue
		}
		out = append(out, editor.GitMark{Line: m.Line - 1, Kind: k})
	}
	return out
}

// ---- tabs (store/editor.ts) ----

// diffTabID is the id of the working-tree diff of a file (diffTabId).
func diffTabID(path string) string { return "diff:" + path }

// revisionDiffTabID is the id of a diff of two revisions (revisionDiffTabId).
func revisionDiffTabID(baseRev, rev, path string) string {
	if baseRev == "" {
		baseRev = "HEAD"
	}
	return "diff:" + baseRev + ".." + rev + ":" + path
}

// mergeTabID and historyTabID (mergeTabId, historyTabId).
func mergeTabID(path string) string   { return "merge:" + path }
func historyTabID(path string) string { return "history:" + path }
