package remoteproto

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Stage (b) of remote workspaces (docs/design/remote-workspaces-files.md):
// the methods that serve a folder's files, search and git, their limits, the
// path rules and the checks of what comes back. Everything here is additive
// within protocol 1.

// The stage (b) methods, listed in HelloResult.Methods by a daemon that serves
// them.
const (
	MethodList      = "fs.list"
	MethodStat      = "fs.stat"
	MethodRead      = "fs.read"
	MethodWrite     = "fs.write"
	MethodSearch    = "search"
	MethodGitStatus = "git.status"
	MethodGitShow   = "git.show"
	MethodGitCommit = "git.commit"
	// NotifySearchBatch carries the matches of a search in flight.
	NotifySearchBatch = "search.batch"
)

// Methods are the stage (b) methods a daemon serves, in hello.
var Methods = []string{MethodList, MethodStat, MethodRead, MethodWrite, MethodSearch, MethodGitStatus, MethodGitShow, MethodGitCommit}

// Error codes of the stage (b) methods.
const (
	// CodeConflict: fs.write's expect is not the file's version; Data is a
	// Version of the file now.
	CodeConflict = -32010
	// CodeRefused: outside the folder, not a regular file, inside .git,
	// read-only on the machine, Restricted Mode, not a repository's top.
	CodeRefused = -32011
	// CodeTooLarge: a write over MaxEdit, or to a file now over MaxEdit.
	CodeTooLarge = -32012
)

// Limits of the stage (b) methods.
const (
	// MaxEdit is a file's bytes in one read, write or git.show.
	MaxEdit = 512 << 10
	// MaxEntries bounds the entries of one fs.list.
	MaxEntries = 5000
	// MaxPath, MaxName and MaxDepth bound a relative path.
	MaxPath  = 4096
	MaxName  = 255
	MaxDepth = 128
	// MaxSearchResults and MaxSearchBytes bound one search's matches.
	MaxSearchResults = 2000
	MaxSearchBytes   = 4 << 20
	// SearchWait bounds one search.
	SearchWait = 30 * time.Second
	// MaxBatchMatches and MaxBatchBytes bound one search.batch.
	MaxBatchMatches = 200
	MaxBatchBytes   = 256 << 10
	// MaxQuery bounds the query; MaxGlobBytes and MaxGlobs each of include
	// and exclude.
	MaxQuery     = 1000
	MaxGlobBytes = 1000
	MaxGlobs     = 32
	// MaxStatusFiles bounds git.status's files.
	MaxStatusFiles = 5000
	// MaxCommitPaths bounds a commit's paths; MaxCommitMessage its message.
	MaxCommitPaths   = 1000
	MaxCommitMessage = 64 << 10
	// CommitWait bounds git.commit (hooks included); ReadWait every other
	// stage (b) method.
	CommitWait = 3 * time.Minute
	ReadWait   = 30 * time.Second
	// MaxMatchText bounds a match's text in bytes (search keeps 400 runes).
	MaxMatchText = 4000
	// MaxToken bounds a search token.
	MaxToken = 64
)

// Entry kinds of fs.list and fs.stat.
const (
	KindFile    = "file"
	KindDir     = "dir"
	KindOutside = "outside" // a link whose target is outside the folder
	KindOther   = "other"   // a device, socket, pipe or anything else
)

var entryKinds = []string{KindFile, KindDir, KindOutside, KindOther}

// CheckPath is the rule for a path relative to a hello folder, used by both
// sides. "" is the folder itself. It refuses absolute paths, drive letters,
// UNC paths and any backslash (Windows-style paths are refused, not
// translated), empty, "." and ".." elements, a trailing slash, NUL, control
// and bidi characters, invalid UTF-8, a path over MaxPath, a name over
// MaxName, more than MaxDepth names, and any ".git" element (any case).
func CheckPath(path string) error {
	if path == "" {
		return nil
	}
	switch {
	case len(path) > MaxPath:
		return errors.New("path too long")
	case !utf8.ValidString(path):
		return errors.New("path is not valid UTF-8")
	case strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`):
		return errors.New("path must be relative to the folder")
	case strings.Contains(path, `\`):
		return errors.New("backslashes are not allowed in a path")
	case len(path) >= 2 && path[1] == ':' && unicode.IsLetter(rune(path[0])):
		return errors.New("a drive letter is not allowed in a path")
	}
	for _, r := range path {
		if r == 0 || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == ' ' || r == ' ' {
			return errors.New("path has a control character")
		}
	}
	names := strings.Split(path, "/")
	if len(names) > MaxDepth {
		return errors.New("path too deep")
	}
	for _, n := range names {
		if err := CheckName(n); err != nil {
			return err
		}
	}
	return nil
}

// CheckName checks one element of a path.
func CheckName(n string) error {
	switch {
	case n == "" || n == "." || n == "..":
		return errors.New("path has an empty, . or .. element")
	case len(n) > MaxName:
		return errors.New("a name in the path is too long")
	case strings.EqualFold(n, ".git"):
		return errors.New("the repository's internals are not files of the folder")
	}
	return nil
}

// checkEntryName is CheckName for a listed entry: one element, no separator,
// control or bidi character. (".git" is hidden by the daemon, never listed.)
func CheckEntryName(n string) error {
	if strings.ContainsAny(n, `/\`) || !utf8.ValidString(n) {
		return errors.New("entry name")
	}
	return CheckPath(n)
}

// Join appends name to a relative path.
func Join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "/" + name
}

// versionPattern is a file's version: the SHA-256 of its bytes.
var versionPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// CheckVersion checks a version.
func CheckVersion(v string) error {
	if !versionPattern.MatchString(v) {
		return errors.New("version")
	}
	return nil
}

// Target is the folder and path every file method names.
type Target struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
}

// Check checks the path shape (the folder is checked against hello).
func (t Target) Check() error { return CheckPath(t.Path) }

// ListParams is fs.list's and fs.stat's and fs.read's.
type ListParams = Target

// Entry is one entry of a listed directory.
type Entry struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}

// ListResult is fs.list's.
type ListResult struct {
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
	// Dropped counts entries the daemon did not list (invalid names).
	Dropped int `json:"dropped,omitempty"`
}

// Check validates a list reply and drops invalid entries, counting them.
func (r *ListResult) Check() error {
	if len(r.Entries) > MaxEntries {
		return errors.New("too many entries")
	}
	kept := r.Entries[:0]
	for _, e := range r.Entries {
		if CheckEntryName(e.Name) != nil || !slices.Contains(entryKinds, e.Kind) || e.Size < 0 {
			r.Dropped++
			continue
		}
		kept = append(kept, e)
	}
	r.Entries = kept
	return nil
}

// StatResult is fs.stat's.
type StatResult struct {
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"` // Unix seconds
	Version string `json:"version,omitempty"`
}

// Check validates a stat reply.
func (r StatResult) Check() error {
	if !slices.Contains(entryKinds, r.Kind) || r.Size < 0 {
		return errors.New("stat")
	}
	if r.Version != "" {
		return CheckVersion(r.Version)
	}
	return nil
}

// ReadResult is fs.read's and git.show's: Data is the base64 of at most
// MaxEdit bytes; Version only when the file is whole.
type ReadResult struct {
	Data      string `json:"data"`
	Size      int64  `json:"size"`
	Version   string `json:"version,omitempty"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	// Exists is git.show's: the path exists at the revision.
	Exists bool `json:"exists,omitempty"`
}

// Decode checks the reply and returns its bytes.
func (r ReadResult) Decode() ([]byte, error) {
	if base64.StdEncoding.DecodedLen(len(r.Data)) > MaxEdit+3 {
		return nil, errors.New("data too large")
	}
	b, err := base64.StdEncoding.DecodeString(r.Data)
	if err != nil {
		return nil, errors.New("data is not base64")
	}
	if len(b) > MaxEdit || r.Size < 0 {
		return nil, errors.New("data too large")
	}
	if r.Version != "" {
		if err := CheckVersion(r.Version); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// WriteParams is fs.write's: Data is base64, Expect the version the buffer is
// based on.
type WriteParams struct {
	Target
	Data   string `json:"data"`
	Expect string `json:"expect"`
}

// Check checks a write request's shape and size.
func (p WriteParams) Check() error {
	if err := p.Target.Check(); err != nil {
		return err
	}
	if p.Path == "" {
		return errors.New("a file is needed")
	}
	if err := CheckVersion(p.Expect); err != nil {
		return errors.New("expect must be a version")
	}
	if base64.StdEncoding.DecodedLen(len(p.Data)) > MaxEdit+3 {
		return errors.New("data too large")
	}
	if b, err := base64.StdEncoding.DecodeString(p.Data); err != nil || len(b) > MaxEdit {
		return errors.New("data is not base64 or too large")
	}
	return nil
}

// Version is fs.write's reply and a conflict's data.
type Version struct {
	Version string `json:"version"`
	Size    int64  `json:"size"`
}

// Check validates a version reply.
func (v Version) Check() error {
	if v.Size < 0 {
		return errors.New("size")
	}
	return CheckVersion(v.Version)
}

// SearchParams is the search request. Include and Exclude are comma-separated
// globs, as the local search has them.
type SearchParams struct {
	Folder        string `json:"folder"`
	Token         string `json:"token"`
	Query         string `json:"query"`
	Regex         bool   `json:"regex"`
	CaseSensitive bool   `json:"caseSensitive"`
	WholeWord     bool   `json:"wholeWord"`
	Include       string `json:"include"`
	Exclude       string `json:"exclude"`
	MaxResults    int    `json:"maxResults"`
}

var tokenPattern = regexp.MustCompile(`^[0-9a-f]{8,64}$`)

// Check checks a search request.
func (p SearchParams) Check() error {
	switch {
	case !tokenPattern.MatchString(p.Token):
		return errors.New("token")
	case strings.TrimSpace(p.Query) == "":
		return errors.New("the query is empty")
	case len(p.Query) > MaxQuery || !utf8.ValidString(p.Query):
		return errors.New("the query is too long")
	case p.MaxResults < 0 || p.MaxResults > MaxSearchResults:
		return errors.New("maxResults")
	}
	for _, g := range []string{p.Include, p.Exclude} {
		if err := checkGlobs(g); err != nil {
			return err
		}
	}
	return nil
}

func checkGlobs(s string) error {
	if len(s) > MaxGlobBytes || !utf8.ValidString(s) {
		return errors.New("globs are too long")
	}
	if strings.Count(s, ",")+1 > MaxGlobs && s != "" {
		return errors.New("too many globs")
	}
	for _, r := range s {
		if r == 0 || unicode.IsControl(r) {
			return errors.New("globs have a control character")
		}
	}
	return nil
}

// Range is a match span in UTF-16 code units.
type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Match is one matching line.
type Match struct {
	Path   string  `json:"path"`
	Line   int     `json:"line"`
	Text   string  `json:"text"`
	Ranges []Range `json:"ranges"`
}

// utf16Len counts UTF-16 code units.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// CalmText replaces what CleanText would remove (control and bidi characters,
// line separators) with spaces of the same UTF-16 width, so a match's ranges
// still fit and the text needs no escaping on the wire. A newline cannot be
// in a match's line.
func CalmText(s string) string {
	clean := true
	for _, r := range s {
		if r == '\n' || bad(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		if r == '\n' || bad(r) {
			b.WriteString(strings.Repeat(" ", utf16Len(string(r))))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Check validates a match: a valid relative path of a file, a positive line,
// a bounded text without control characters, ranges inside it.
func (m Match) Check() error {
	if m.Path == "" || CheckPath(m.Path) != nil {
		return errors.New("match path")
	}
	if m.Line <= 0 || len(m.Text) > MaxMatchText || !utf8.ValidString(m.Text) || len(m.Ranges) > 256 || CalmText(m.Text) != m.Text {
		return errors.New("match")
	}
	n := utf16Len(m.Text)
	for _, r := range m.Ranges {
		if r.Start < 0 || r.End < r.Start || r.End > n {
			return errors.New("match range")
		}
	}
	return nil
}

// Size is what a match counts against MaxSearchBytes.
func (m Match) Size() int { return len(m.Path) + len(m.Text) + 16*len(m.Ranges) + 32 }

// SearchBatch is search.batch's parameters.
type SearchBatch struct {
	Token   string  `json:"token"`
	Matches []Match `json:"matches"`
}

// SearchSummary is the search request's reply.
type SearchSummary struct {
	Matches   int    `json:"matches"`
	Files     int    `json:"files"`
	Truncated bool   `json:"truncated"`
	Engine    string `json:"engine"`
	ElapsedMs int64  `json:"elapsedMs"`
}

// Check validates a summary.
func (s SearchSummary) Check() error {
	if s.Matches < 0 || s.Files < 0 || s.ElapsedMs < 0 || len(s.Engine) > 32 {
		return errors.New("summary")
	}
	return nil
}

// Git states.
var gitKinds = []string{"modified", "added", "deleted", "renamed", "copied", "typechange", "untracked", "conflicted"}

// GitFile is one changed file of git.status.
type GitFile struct {
	Path     string `json:"path"`
	OrigPath string `json:"origPath"`
	Kind     string `json:"kind"`
	Index    string `json:"index"`
	Worktree string `json:"worktree"`
}

// GitStatus is git.status's reply.
type GitStatus struct {
	Branch    string    `json:"branch"`
	Head      string    `json:"head"`
	Upstream  string    `json:"upstream"`
	Ahead     int       `json:"ahead"`
	Behind    int       `json:"behind"`
	Operation string    `json:"operation"`
	Files     []GitFile `json:"files"`
	Truncated bool      `json:"truncated"`
}

var (
	hashPattern = regexp.MustCompile(`^[0-9a-f]{4,64}$|^$`)
	opKinds     = []string{"", "merging", "rebasing", "cherry-picking", "reverting", "bisecting"}
)

// Check validates a status: paths, kinds, bounded names. Branch and upstream
// are cleaned and cut here too.
func (s *GitStatus) Check() error {
	if len(s.Files) > MaxStatusFiles {
		return errors.New("too many files")
	}
	s.Branch, s.Upstream = Cut(CleanText(s.Branch), 256), Cut(CleanText(s.Upstream), 256)
	if !hashPattern.MatchString(s.Head) || s.Ahead < 0 || s.Behind < 0 {
		return errors.New("status")
	}
	if !slices.Contains(opKinds, s.Operation) {
		s.Operation = ""
	}
	for _, f := range s.Files {
		if CheckPath(f.Path) != nil || f.Path == "" || (f.OrigPath != "" && CheckPath(f.OrigPath) != nil) ||
			!slices.Contains(gitKinds, f.Kind) || len(f.Index) > 1 || len(f.Worktree) > 1 {
			return errors.New("status file")
		}
	}
	return nil
}

// GitShowParams is git.show's: Rev is "HEAD" or ":" (the index).
type GitShowParams struct {
	Target
	Rev string `json:"rev"`
}

// Check checks a git.show request.
func (p GitShowParams) Check() error {
	if p.Rev != "HEAD" && p.Rev != ":" {
		return errors.New("rev must be HEAD or :")
	}
	if p.Path == "" {
		return errors.New("a file is needed")
	}
	return p.Target.Check()
}

// GitCommitParams is git.commit's.
type GitCommitParams struct {
	Folder  string   `json:"folder"`
	Message string   `json:"message"`
	Paths   []string `json:"paths"`
}

// Check checks a commit request.
func (p GitCommitParams) Check() error {
	switch {
	case strings.TrimSpace(p.Message) == "":
		return errors.New("the commit message is empty")
	case len(p.Message) > MaxCommitMessage || !utf8.ValidString(p.Message) || strings.ContainsRune(p.Message, 0):
		return errors.New("the commit message is invalid or too long")
	case len(p.Paths) == 0:
		return errors.New("no files selected")
	case len(p.Paths) > MaxCommitPaths:
		return errors.New("too many files")
	}
	for _, f := range p.Paths {
		if f == "" || CheckPath(f) != nil {
			return errors.New("a path of the commit is invalid")
		}
	}
	return nil
}

// GitCommitResult is git.commit's reply.
type GitCommitResult struct {
	Hash string `json:"hash"`
}

// Check validates a commit's reply.
func (r GitCommitResult) Check() error {
	if !hashPattern.MatchString(r.Hash) || r.Hash == "" {
		return errors.New("commit hash")
	}
	return nil
}

// Refusal is a stage (b) JSON-RPC error as the desktop sees it: the code and
// its cleaned message, and a conflict's current version.
type Refusal struct {
	Code    int
	Message string
	Version *Version
}

func (r *Refusal) Error() string { return r.Message }

// HasFiles reports that the daemon lists every stage (b) method in hello.
func (h HelloResult) HasFiles() bool {
	for _, m := range Methods {
		if !slices.Contains(h.Methods, m) {
			return false
		}
	}
	return true
}

// checkMethods validates hello's list.
func checkMethods(h HelloResult) error {
	if len(h.Methods) > 64 {
		return fmt.Errorf("the daemon listed too many methods")
	}
	return nil
}
