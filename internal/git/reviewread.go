package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"flint/internal/proctree"
	"flint/internal/redact"
)

// Review reads run the git commands of a reviewer chat (a workflow's review
// step) for it, with typed arguments: Flint's MCP server offers them as
// review_status, review_diff, review_log, review_show and review_blame
// (docs/design/unattended-runs.md, "Review tools"). The repository was
// written by the agent under review, so nothing in it may make git run a
// program, write a file or reach the network:
//
//   - git sees no system or global configuration, and command-line
//     overrides (GIT_CONFIG_COUNT) switch off what a repository's own
//     configuration could start: hooks, fsmonitor, external diffs, GPG,
//     pagers, transports (a partial clone's lazy fetch), submodules;
//   - a repository whose configuration defines a clean, smudge or process
//     filter is refused, since no override can switch off every filter name;
//   - GIT_DIR, GIT_COMMON_DIR and GIT_WORK_TREE are the locations the caller
//     verified (ReviewRepo), never what the worktree's .git file says now;
//   - every command gets --no-optional-locks, --no-ext-diff, --no-textconv
//     and --no-show-signature where it reads them, and an explicit format,
//     so no pretty alias or format.pretty applies;
//   - revisions, paths and numbers are checked here, paths of secret files
//     are refused, and the patches of secret files are left out of output.

// ReviewRepo is where a review's git runs: locations its caller verified.
type ReviewRepo struct {
	// WorkTree is the worktree under review (absolute).
	WorkTree string
	// GitDir is its git folder (<common>/worktrees/<name> for a linked
	// worktree, the common folder for a main checkout).
	GitDir string
	// CommonDir holds the shared configuration, refs and objects.
	CommonDir string
}

// Bounds of a review read.
const (
	maxReviewOutput = 1 << 20 // bytes of git's output kept
	maxReviewRev    = 200
	maxReviewPath   = 1024
	maxReviewPaths  = 32
	// MaxReviewLog is the most commits review_log lists.
	MaxReviewLog = 200
	// MaxReviewContext is the most context lines of a diff.
	MaxReviewContext = 50
)

// reviewOverrides are the configuration overrides of every review read.
// Command-line configuration wins over every file.
var reviewOverrides = [][2]string{
	{"core.hooksPath", noHooks},
	{"core.fsmonitor", "false"},
	{"core.untrackedCache", "false"},
	{"core.pager", "cat"},
	{"core.attributesFile", "/dev/null"},
	{"core.excludesFile", "/dev/null"},
	{"core.sshCommand", "false"},
	{"core.askPass", ""},
	{"credential.helper", ""},
	{"diff.external", ""},
	{"diff.noprefix", "false"},
	{"diff.mnemonicPrefix", "false"},
	{"diff.relative", "false"},
	{"diff.ignoreSubmodules", "all"},
	{"diff.submodule", "short"},
	{"status.submoduleSummary", "false"},
	{"submodule.recurse", "false"},
	{"log.showSignature", "false"},
	{"log.mailmap", "false"},
	{"mailmap.file", ""},
	{"mailmap.blob", ""},
	{"blame.ignoreRevsFile", ""},
	{"gpg.program", "false"},
	{"gpg.openpgp.program", "false"},
	{"gpg.ssh.program", "false"},
	{"gpg.x509.program", "false"},
	{"protocol.allow", "never"},
	{"color.ui", "false"},
	{"pager.diff", "false"},
	{"pager.log", "false"},
	{"pager.show", "false"},
	{"pager.status", "false"},
	{"pager.blame", "false"},
}

// reviewFormat is the commit header of review_log and review_show: no
// signature placeholder, the message indented so no line of it looks like
// the start of a commit or of a file's patch.
const reviewFormat = "--format=commit %H%nAuthor: %an <%ae>%nDate:   %ad%n%n%w(0,4,4)%B"

// ErrReviewRefused wraps every refusal of a review read's arguments or
// repository.
var ErrReviewRefused = errors.New("refused")

func reviewRefused(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrReviewRefused, fmt.Sprintf(format, args...))
}

// reviewEnv is the whole environment of a review read's git: nothing of
// Flint's own (GIT_* variables, GIT_CONFIG_PARAMETERS, pagers) is passed on.
func (r ReviewRepo) reviewEnv() []string {
	env := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.DevNull,
		"LC_ALL=C",
		"GIT_DIR=" + r.GitDir,
		"GIT_COMMON_DIR=" + r.CommonDir,
		"GIT_WORK_TREE=" + r.WorkTree,
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(r.WorkTree),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_OPTIONAL_LOCKS=0",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_LITERAL_PATHSPECS=1",
		"GIT_PAGER=cat",
		"PAGER=cat",
		"GIT_EDITOR=false",
		"GIT_CONFIG_COUNT=" + strconv.Itoa(len(reviewOverrides)),
	}
	for i, kv := range reviewOverrides {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
	}
	return env
}

// capped keeps the first max bytes written and counts the rest.
type capped struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := max(c.max-c.buf.Len(), 0)
	if len(p) > room {
		c.over = true
	}
	c.buf.Write(p[:min(room, len(p))])
	return len(p), nil
}

// git runs one git command of a review read. It runs nothing but git.
func (r ReviewRepo) git(ctx context.Context, args ...string) (string, bool, error) {
	if !filepath.IsAbs(r.WorkTree) || !filepath.IsAbs(r.GitDir) || !filepath.IsAbs(r.CommonDir) {
		return "", false, errors.New("the review's repository is not known")
	}
	full := append([]string{"--no-pager", "--no-optional-locks", "--literal-pathspecs"}, args...)
	cmd := exec.CommandContext(ctx, gitBinary(), full...)
	proctree.NoWindow(cmd)
	cmd.Dir = r.WorkTree
	cmd.Env = r.reviewEnv()
	stdout := &capped{max: maxReviewOutput}
	stderr := &capped{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.buf.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", false, &Error{Args: args, Msg: msg, Err: err}
	}
	return stdout.buf.String(), stdout.over, nil
}

// checkConfig refuses a repository whose configuration (the repository's
// and the worktree's files, and what they include) defines a filter
// program: .gitattributes chooses which paths it runs for, so git status,
// diff and blame would start it.
func (r ReviewRepo) checkConfig(ctx context.Context) error {
	out, _, err := r.git(ctx, "config", "--null", "--includes", "--list")
	if err != nil {
		return fmt.Errorf("read the repository's git configuration: %w", err)
	}
	for _, entry := range strings.Split(out, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		key = strings.ToLower(key)
		if !strings.HasPrefix(key, "filter.") || value == "" {
			continue
		}
		if strings.HasSuffix(key, ".clean") || strings.HasSuffix(key, ".smudge") || strings.HasSuffix(key, ".process") {
			return reviewRefused("the repository's git configuration defines a filter program (%s): Flint runs no git command for a review there; review the files by reading them", key)
		}
	}
	return nil
}

// checkRev checks a revision: a name, an id or a relative revision
// (HEAD~2, main^, v1.0^{}), never an option, a path (rev:path) or a range.
func checkRev(rev string) error {
	switch {
	case rev == "":
		return reviewRefused("empty revision")
	case len(rev) > maxReviewRev:
		return reviewRefused("revision longer than %d bytes", maxReviewRev)
	case strings.Contains(rev, ".."):
		return reviewRefused("revision %q: give a range as base and head", rev)
	}
	first := rev[0]
	if !(isAlnum(first) || first == '@') {
		return reviewRefused("revision %q must start with a letter, a digit or @", rev)
	}
	for i := 0; i < len(rev); i++ {
		if c := rev[i]; !isAlnum(c) && !strings.ContainsRune("._/@^~{}+-", rune(c)) {
			return reviewRefused("revision %q: %q is not allowed", rev, string(c))
		}
	}
	return nil
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// CheckReviewPath checks a path of the worktree as a review read takes it:
// relative, inside the worktree, not in .git, not a secret file. It returns
// the path with forward slashes.
func CheckReviewPath(p string) (string, error) {
	switch {
	case p == "":
		return "", reviewRefused("empty path")
	case len(p) > maxReviewPath:
		return "", reviewRefused("path longer than %d bytes", maxReviewPath)
	case !utf8.ValidString(p):
		return "", reviewRefused("path is not UTF-8")
	}
	for _, c := range p {
		if c < 0x20 || c == 0x7f || c == '\\' {
			return "", reviewRefused("path %q has a control character or a backslash", p)
		}
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") || strings.HasPrefix(p, "-") || strings.HasPrefix(p, ":") {
		return "", reviewRefused("path %q: give a path relative to the worktree", p)
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	for _, part := range strings.Split(clean, "/") {
		switch {
		case part == "..":
			return "", reviewRefused("path %q leaves the worktree", p)
		case strings.EqualFold(part, ".git"):
			return "", reviewRefused("path %q is in git's own folder", p)
		}
	}
	if redact.SecretFile(clean) {
		return "", reviewRefused("%s is a secret file: a reviewer does not read it", clean)
	}
	return clean, nil
}

func checkPaths(paths []string) ([]string, error) {
	if len(paths) > maxReviewPaths {
		return nil, reviewRefused("more than %d paths", maxReviewPaths)
	}
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		c, err := CheckReviewPath(p)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

// verifyCommit checks that rev names a commit (or a tag of one), so a diff
// or log never shows a blob by its id.
func (r ReviewRepo) verifyCommit(ctx context.Context, rev string) error {
	if _, _, err := r.git(ctx, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}"); err != nil {
		return reviewRefused("%s is not a commit", rev)
	}
	return nil
}

// objectType is the type of what rev names once tags are peeled.
func (r ReviewRepo) objectType(ctx context.Context, rev string) (string, error) {
	out, _, err := r.git(ctx, "cat-file", "-t", "--end-of-options", rev+"^{}")
	if err != nil {
		return "", reviewRefused("%s names no object", rev)
	}
	return strings.TrimSpace(out), nil
}

// finish leaves the patches of secret files out of out, redacts it and
// notes a cut.
func finish(out string, over bool) string {
	out = redact.Secrets(OmitSecretPatches(out))
	if over {
		out += "\n… (output cut at " + strconv.Itoa(maxReviewOutput>>10) + " KiB: name paths or a shorter range)"
	}
	if strings.TrimSpace(out) == "" {
		return "(no output)"
	}
	return out
}

// ReviewStatus is review_status: the branch and the changed and untracked
// files of the worktree.
func (r ReviewRepo) ReviewStatus(ctx context.Context) (string, error) {
	if err := r.checkConfig(ctx); err != nil {
		return "", err
	}
	out, over, err := r.git(ctx, "status", "--porcelain=v1", "--branch", "--untracked-files=normal", "--ignore-submodules=all", "--no-renames")
	if err != nil {
		return "", err
	}
	return finish(out, over), nil
}

// ReviewDiffArgs are review_diff's arguments.
type ReviewDiffArgs struct {
	// Base and Head are commits; with neither, the worktree's uncommitted
	// changes; with Base only, the worktree (or the index, Staged) against
	// it; with both, the commits' difference.
	Base, Head string
	// MergeBase compares Head (or the worktree) with the merge base of Base.
	MergeBase bool
	// Staged compares the index instead of the worktree.
	Staged bool
	// Stat lists files and counts instead of the patch.
	Stat bool
	// Context lines around each change; nil is git's default.
	Context *int
	Paths   []string
}

// ReviewDiff is review_diff.
func (r ReviewRepo) ReviewDiff(ctx context.Context, a ReviewDiffArgs) (string, error) {
	paths, err := checkPaths(a.Paths)
	if err != nil {
		return "", err
	}
	if a.Head != "" && a.Base == "" {
		return "", reviewRefused("head needs a base")
	}
	if a.Head != "" && a.Staged {
		return "", reviewRefused("staged compares the index: leave head out")
	}
	if a.MergeBase && a.Base == "" {
		return "", reviewRefused("merge_base needs a base")
	}
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--ignore-submodules=all", "--src-prefix=a/", "--dst-prefix=b/"}
	if a.Context != nil {
		if *a.Context < 0 || *a.Context > MaxReviewContext {
			return "", reviewRefused("context must be 0 to %d lines", MaxReviewContext)
		}
		args = append(args, "--unified="+strconv.Itoa(*a.Context))
	}
	if a.Stat {
		args = append(args, "--stat")
	}
	if a.Staged {
		args = append(args, "--cached")
	}
	if a.MergeBase {
		args = append(args, "--merge-base")
	}
	if err := r.checkConfig(ctx); err != nil {
		return "", err
	}
	for _, rev := range []string{a.Base, a.Head} {
		if rev == "" {
			continue
		}
		if err := checkRev(rev); err != nil {
			return "", err
		}
		if err := r.verifyCommit(ctx, rev); err != nil {
			return "", err
		}
		args = append(args, rev)
	}
	args = append(append(args, "--"), paths...)
	out, over, err := r.git(ctx, args...)
	if err != nil {
		return "", err
	}
	return finish(out, over), nil
}

// ReviewLogArgs are review_log's arguments.
type ReviewLogArgs struct {
	// Base and Head make the range base..head; Head alone (or neither:
	// HEAD) lists its history.
	Base, Head string
	// Max is the most commits (default 30, at most MaxReviewLog).
	Max int
	// Patch adds each commit's patch, Stat its changed files.
	Patch, Stat bool
	Paths       []string
}

// ReviewLog is review_log.
func (r ReviewRepo) ReviewLog(ctx context.Context, a ReviewLogArgs) (string, error) {
	paths, err := checkPaths(a.Paths)
	if err != nil {
		return "", err
	}
	n := a.Max
	switch {
	case n == 0:
		n = 30
	case n < 0 || n > MaxReviewLog:
		return "", reviewRefused("max must be 1 to %d", MaxReviewLog)
	}
	args := []string{"log", "--no-show-signature", "--no-ext-diff", "--no-textconv", "--no-color", "--no-mailmap",
		"--src-prefix=a/", "--dst-prefix=b/", "--date=iso", reviewFormat, "--max-count=" + strconv.Itoa(n)}
	if a.Patch {
		args = append(args, "--patch")
	}
	if a.Stat {
		args = append(args, "--stat")
	}
	if err := r.checkConfig(ctx); err != nil {
		return "", err
	}
	head := a.Head
	if head == "" {
		head = "HEAD"
	}
	for _, rev := range []string{a.Base, head} {
		if rev == "" {
			continue
		}
		if err := checkRev(rev); err != nil {
			return "", err
		}
		if err := r.verifyCommit(ctx, rev); err != nil {
			return "", err
		}
	}
	if a.Base != "" {
		args = append(args, a.Base+".."+head)
	} else {
		args = append(args, head)
	}
	args = append(append(args, "--"), paths...)
	out, over, err := r.git(ctx, args...)
	if err != nil {
		return "", err
	}
	return finish(out, over), nil
}

// ReviewShowArgs are review_show's arguments.
type ReviewShowArgs struct {
	// Rev is a commit (its message and patch), a tag or a tree (its
	// files); with Path, the file at that revision.
	Rev  string
	Path string
	// Stat shows a commit's changed files instead of its patch.
	Stat bool
}

// ReviewShow is review_show.
func (r ReviewRepo) ReviewShow(ctx context.Context, a ReviewShowArgs) (string, error) {
	rev := a.Rev
	if rev == "" {
		rev = "HEAD"
	}
	if err := checkRev(rev); err != nil {
		return "", err
	}
	var path string
	if a.Path != "" {
		p, err := CheckReviewPath(a.Path)
		if err != nil {
			return "", err
		}
		path = p
	}
	if err := r.checkConfig(ctx); err != nil {
		return "", err
	}
	args := []string{"show", "--no-show-signature", "--no-ext-diff", "--no-textconv", "--no-color", "--no-mailmap",
		"--src-prefix=a/", "--dst-prefix=b/", "--date=iso", reviewFormat}
	if path != "" {
		if err := r.verifyCommit(ctx, rev); err != nil {
			return "", err
		}
		args = append(args, "--end-of-options", rev+":"+path)
	} else {
		t, err := r.objectType(ctx, rev)
		if err != nil {
			return "", err
		}
		if t != "commit" && t != "tree" {
			return "", reviewRefused("%s is a %s: give a commit and a path", rev, t)
		}
		if a.Stat {
			args = append(args, "--stat")
		}
		args = append(args, "--end-of-options", rev)
	}
	out, over, err := r.git(ctx, args...)
	if err != nil {
		return "", err
	}
	return finish(out, over), nil
}

// ReviewBlameArgs are review_blame's arguments.
type ReviewBlameArgs struct {
	Path string
	// Rev is the commit to blame at; "" the worktree's file.
	Rev string
	// Start and End limit the lines (1-based, inclusive); 0 is open.
	Start, End int
}

// ReviewBlame is review_blame.
func (r ReviewRepo) ReviewBlame(ctx context.Context, a ReviewBlameArgs) (string, error) {
	path, err := CheckReviewPath(a.Path)
	if err != nil {
		return "", err
	}
	if a.Start < 0 || a.End < 0 || a.End != 0 && a.End < max(a.Start, 1) {
		return "", reviewRefused("start and end are line numbers, start ≤ end")
	}
	if err := r.checkConfig(ctx); err != nil {
		return "", err
	}
	args := []string{"blame", "--no-textconv", "--date=short"}
	if a.Start > 0 || a.End > 0 {
		lines := strconv.Itoa(max(a.Start, 1)) + ","
		if a.End > 0 {
			lines += strconv.Itoa(a.End)
		}
		args = append(args, "-L", lines)
	}
	if a.Rev != "" {
		if err := checkRev(a.Rev); err != nil {
			return "", err
		}
		if err := r.verifyCommit(ctx, a.Rev); err != nil {
			return "", err
		}
		args = append(args, a.Rev)
	}
	args = append(args, "--", path)
	out, over, err := r.git(ctx, args...)
	if err != nil {
		return "", err
	}
	return finish(out, over), nil
}

// secretPatchNote replaces the patch of a secret file.
const secretPatchNote = "(the patch of a secret file is not shown to a reviewer)"

// OmitSecretPatches leaves out of git output (diff, log --patch, show) the
// patch of every file whose name is a secret file's (redact.SecretFile):
// its header line stays, followed by a note. A patch ends at the next
// file's header or at the next commit's header (reviewFormat), the only
// lines of git's output there that do not start with a patch's prefixes.
func OmitSecretPatches(out string) string {
	if !strings.Contains(out, "diff --") {
		return out
	}
	var b strings.Builder
	skipping := false
	for _, line := range strings.SplitAfter(out, "\n") {
		header := strings.HasPrefix(line, "diff --git ") || strings.HasPrefix(line, "diff --cc ") || strings.HasPrefix(line, "diff --combined ")
		switch {
		case header:
			skipping = secretHeader(line)
			b.WriteString(line)
			if skipping {
				b.WriteString(secretPatchNote + "\n")
			}
		case skipping && strings.HasPrefix(line, "commit "):
			skipping = false
			b.WriteString(line)
		case !skipping:
			b.WriteString(line)
		}
	}
	return b.String()
}

// secretHeader reports whether a patch's header line names a secret file.
// It errs on the side of leaving a patch out: every word of the line, with
// quotes and the a/ b/ prefixes taken off, is checked, so a name with
// spaces is caught by its last part.
func secretHeader(line string) bool {
	line = strings.TrimRight(line, "\n")
	for _, prefix := range []string{"diff --git ", "diff --cc ", "diff --combined "} {
		line = strings.TrimPrefix(line, prefix)
	}
	candidates := strings.Fields(line)
	candidates = append(candidates, line)
	for _, w := range candidates {
		w = strings.Trim(w, `"`)
		if u, err := strconv.Unquote(`"` + w + `"`); err == nil {
			w = u
		}
		w = strings.TrimPrefix(strings.TrimPrefix(w, "a/"), "b/")
		if w != "" && redact.SecretFile(w) {
			return true
		}
	}
	return false
}
