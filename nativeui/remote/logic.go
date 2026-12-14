package remote

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	as "flint/internal/agentsession"
	iremote "flint/internal/remote"
	"flint/internal/remoteproto"
	isettings "flint/internal/settings"
	"flint/nativeui/agents"
)

// The pure parts of the area: ports of lib/machines.ts, lib/remoteWorkspace.ts,
// lib/remoteFiles.ts and lib/remoteUri.ts. Go stays the authority for every
// check; these only decide what the views show.

// ---- machines (lib/machines.ts) ---------------------------------------------

// MachineLabel is the name to show for a machine (machineLabel).
func MachineLabel(m isettings.Machine) string {
	if m.Name != "" {
		return m.Name
	}
	return m.ID
}

// MachineAddress is "target" or "target:port", as the picker shows it.
func MachineAddress(m isettings.Machine) string {
	if m.Port != 0 {
		return m.Target + ":" + strconv.Itoa(m.Port)
	}
	return m.Target
}

// RemoteTabTitle is a remote terminal's tab title: "<machine name> ▸ <title>".
func RemoteTabTitle(machineName, title string) string { return machineName + " ▸ " + title }

// MachineBadge is a machine's name cut to fit a badge (machineBadge).
func MachineBadge(name string) string {
	r := []rune(name)
	if len(r) > 12 {
		return string(r[:11]) + "…"
	}
	return name
}

// Tone is how a line looks: busy, error or quiet.
type Tone uint8

const (
	ToneQuiet Tone = iota
	ToneBusy
	ToneError
)

// Summary is what the status bar says about the machines (MachinesSummary).
type Summary struct {
	Label   string
	Tone    Tone
	Details []string
}

func statusName(id, name string) string {
	if name != "" {
		return name
	}
	return id
}

// MachinesSummary is the status bar item's text: nil while no machine is
// connecting, reconnecting or failed (machinesSummary).
func MachinesSummary(statuses []iremote.MachineStatus) *Summary {
	var attention, failed []iremote.MachineStatus
	for _, s := range statuses {
		switch s.State {
		case iremote.StateConnecting, iremote.StateReconnecting, iremote.StateFailed:
			attention = append(attention, s)
			if s.State == iremote.StateFailed {
				failed = append(failed, s)
			}
		}
	}
	if len(attention) == 0 {
		return nil
	}
	details := make([]string, len(attention))
	for i, s := range attention {
		details[i] = MachineLine(s)
	}
	if len(failed) > 0 {
		label := fmt.Sprintf("%d machines failed", len(failed))
		if len(failed) == 1 {
			label = statusName(failed[0].ID, failed[0].Name) + ": connection failed"
		}
		return &Summary{Label: label, Tone: ToneError, Details: details}
	}
	reconnecting := slices.ContainsFunc(attention, func(s iremote.MachineStatus) bool { return s.State == iremote.StateReconnecting })
	label := fmt.Sprintf("%d machines connecting…", len(attention))
	if len(attention) == 1 {
		verb := "connecting"
		if reconnecting {
			verb = "reconnecting"
		}
		label = statusName(attention[0].ID, attention[0].Name) + ": " + verb + "…"
	}
	return &Summary{Label: label, Tone: ToneBusy, Details: details}
}

// MachineLine is one machine's state as a sentence (machineLine).
func MachineLine(s iremote.MachineStatus) string {
	name := statusName(s.ID, s.Name)
	retry := ""
	if s.RetryInSeconds > 0 {
		retry = fmt.Sprintf(" (next try in %d s)", s.RetryInSeconds)
	}
	switch s.State {
	case iremote.StateConnecting:
		return name + ": connecting…"
	case iremote.StateReconnecting:
		e := ""
		if s.Error != "" {
			e = " — " + s.Error
		}
		return name + ": reconnecting…" + retry + e
	case iremote.StateFailed:
		msg := s.Error
		if msg == "" {
			msg = "connection failed"
		}
		if s.Stderr != "" {
			msg += " — " + lastLine(s.Stderr)
		}
		return name + ": " + msg + retry
	}
	return name + ": " + string(s.State)
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}

// WithStatus replaces or adds one machine's status (withStatus).
func WithStatus(list []iremote.MachineStatus, next iremote.MachineStatus) []iremote.MachineStatus {
	out := slices.Clone(list)
	for i, s := range out {
		if s.ID == next.ID {
			out[i] = next
			return out
		}
	}
	return append(out, next)
}

// ---- the workspace link (lib/remoteWorkspace.ts) ------------------------------

// WorkspaceKind is the remote workspace tab kind (REMOTE_WORKSPACE_VIEW).
const WorkspaceKind = "remote-workspace"

// WorkspaceTabID is the tab of a machine and folder ("" machine: the
// machine list; "" folder: the machine's folders). The web UI keys the tab
// with remoteTabKey(machine, folder).
func WorkspaceTabID(machine, folder string) string {
	return WorkspaceKind + ":" + machine + "\x00" + folder
}

// WorkspaceTitle is the tab's title (workspaceTitle).
func WorkspaceTitle(machineName, folder string) string {
	if machineName == "" {
		return "Open Remote Workspace"
	}
	if folder != "" {
		return machineName + " ▸ " + baseName(folder)
	}
	return machineName + " ▸ folders"
}

func baseName(p string) string {
	t := strings.TrimRight(p, "/")
	if i := strings.LastIndex(t, "/"); i >= 0 && i < len(t)-1 {
		return t[i+1:]
	}
	if t == "" {
		return p
	}
	return t
}

// Banner is the line above a workspace tab (workspaceBanner).
type Banner struct {
	Text  string
	Tone  Tone
	Retry bool
}

// WorkspaceBanner is nil while connected.
func WorkspaceBanner(st *iremote.WorkspaceStatus) *Banner {
	state := iremote.StateIdle
	if st != nil {
		state = st.State
	}
	switch state {
	case iremote.StateConnected:
		return nil
	case iremote.StateConnecting:
		return &Banner{Text: "connecting…", Tone: ToneBusy}
	case iremote.StateReconnecting:
		wait, e := "", ""
		if st.RetryInSeconds > 0 {
			wait = fmt.Sprintf(" in %d s", st.RetryInSeconds)
		}
		if st.Error != "" {
			e = " (" + st.Error + ")"
		}
		return &Banner{Text: "reconnecting" + wait + "…" + e, Tone: ToneBusy}
	case iremote.StateFailed:
		msg := st.Error
		if msg == "" {
			msg = "unknown error"
		}
		return &Banner{Text: "connection failed: " + msg, Tone: ToneError, Retry: true}
	}
	return &Banner{Text: "Not connected", Tone: ToneQuiet}
}

// ActionsEnabled: buttons that act work only while connected.
func ActionsEnabled(st *iremote.WorkspaceStatus) bool {
	return st != nil && st.State == iremote.StateConnected
}

// WorkspaceLine is the status bar's line for a workspace that needs
// attention; "" otherwise (workspaceLine).
func WorkspaceLine(st *iremote.WorkspaceStatus) string {
	if st == nil {
		return ""
	}
	name := statusName(st.ID, st.Name)
	switch st.State {
	case iremote.StateConnecting:
		return name + ": connecting…"
	case iremote.StateReconnecting:
		wait := ""
		if st.RetryInSeconds > 0 {
			wait = fmt.Sprintf(" in %d s", st.RetryInSeconds)
		}
		return name + ": reconnecting" + wait + "…"
	case iremote.StateFailed:
		return name + ": connection failed: " + st.Error
	}
	return ""
}

// ErrorTitle is a failure's headline by kind (errorTitle).
func ErrorTitle(kind string) string {
	switch kind {
	case "ssh":
		return "Cannot reach the machine"
	case "no-daemon":
		return "No Flint daemon runs on the machine"
	case "too-old":
		return "Flint on the machine cannot be used"
	case "refused":
		return "The machine refused this window"
	case "protocol":
		return "Flint on the machine and this Flint cannot talk"
	}
	return "The remote workspace could not be opened"
}

// ShowsInstallSteps: the install steps help with this kind of failure.
func ShowsInstallSteps(kind string) bool {
	return kind == "too-old" || kind == "no-daemon" || kind == "refused"
}

// FolderRow is a row of the folder list (folderRows).
type FolderRow struct {
	Path, Name, Detail string
	Trusted            bool
}

// FolderRows lists the folders with the machine's own trust decision.
func FolderRows(folders []Folder, machineName string) []FolderRow {
	out := make([]FolderRow, len(folders))
	for i, f := range folders {
		name := f.Name
		if name == "" {
			name = baseName(f.Path)
		}
		detail := "trusted"
		if !f.Trusted {
			detail = "Restricted Mode on " + machineName
		}
		out[i] = FolderRow{Path: f.Path, Name: name, Detail: detail, Trusted: f.Trusted}
	}
	return out
}

// Reads are what a workspace tab reads again.
type Reads struct {
	Runs, Tasks, Chats, Questions, Transcript bool
}

// ReadsFor is what a remote:changed triggers (readsFor).
func ReadsFor(c remoteproto.Changed, openChat string, shown uint64) Reads {
	seq, has := uint64(0), false
	if openChat != "" && c.ChatSeqs != nil {
		seq, has = c.ChatSeqs[openChat]
	}
	r := Reads{Runs: c.Runs, Tasks: c.Tasks, Questions: c.Questions,
		Chats: c.Chats || (c.ChatSeqs != nil && len(c.ChatSeqs) > 0)}
	if openChat != "" {
		if has {
			r.Transcript = seq > shown
		} else {
			r.Transcript = c.Chats && c.ChatSeqs == nil
		}
	}
	return r
}

// ReadAll is every read, as after a reconnect.
func ReadAll() Reads { return Reads{true, true, true, true, true} }

// Merge is two read sets as one.
func (r Reads) Merge(b Reads) Reads {
	return Reads{r.Runs || b.Runs, r.Tasks || b.Tasks, r.Chats || b.Chats, r.Questions || b.Questions, r.Transcript || b.Transcript}
}

// Any reports whether r reads anything.
func (r Reads) Any() bool { return r.Runs || r.Tasks || r.Chats || r.Questions || r.Transcript }

// RunActions are the buttons a run offers (runActions).
type RunActions struct{ Approve, Retry, SendBack, Stop bool }

// RunActionsOf reads the actions the machine says are possible.
func RunActionsOf(actions []string) RunActions {
	return RunActions{slices.Contains(actions, "approve"), slices.Contains(actions, "retry"),
		slices.Contains(actions, "sendBack"), slices.Contains(actions, "stop")}
}

var runStates = map[string]string{"running": "Running", "waiting": "Waiting for you", "failed": "Failed",
	"paused": "Paused", "done": "Done", "stopped": "Stopped"}

// RunStateLabel is a run's state in the words of the Workflows panel.
func RunStateLabel(state string) string {
	if l, ok := runStates[state]; ok {
		return l
	}
	return state
}

// TaskStoppable: a task's chats work or wait.
func TaskStoppable(state string) bool { return state == "working" || state == "waiting" }

// ChatAcceptsMessages: open, and neither working nor waiting.
func ChatAcceptsMessages(live bool, state string) bool {
	return live && state != "working" && state != "waiting"
}

// QuestionButtons are the only answers a remote question offers.
var QuestionButtons = [2]string{"Allow once…", "Deny"}

// ---- a chat's transcript ------------------------------------------------------

// Transcript is what a tab keeps of a remote chat (Transcript).
type Transcript struct {
	Chat    *agents.Chat
	Last    uint64
	Earlier bool
	Cut     bool
}

// NewTranscript is an empty transcript.
func NewTranscript() *Transcript { return &Transcript{Chat: &agents.Chat{}} }

// The bounds of a transcript (MAX_TRANSCRIPT_ITEMS, MAX_TRANSCRIPT_CHARS).
const (
	MaxTranscriptItems = 2000
	MaxTranscriptChars = 4 << 20
)

// TranscriptCutNote and EarlierNote are the transcript's dividers.
const TranscriptCutNote = "older messages are not shown: this tab keeps only the latest part of the transcript"

// EarlierNote says the machine has nothing older.
func EarlierNote(machineName string) string {
	return "earlier messages are not available on " + machineName
}

func itemSize(it *agents.Item) int {
	switch it.Type {
	case agents.ItemUser, agents.ItemAssistant, agents.ItemThought, agents.ItemError:
		return len(it.Text()) + 16
	case agents.ItemTool:
		c := it.Call
		n := 16 + len(c.Title) + len(c.Input) + len(c.Output)
		for _, p := range c.Paths {
			n += len(p)
		}
		for _, d := range c.Diffs {
			n += len(d.Path) + len(d.OldText) + len(d.NewText)
		}
		return n
	}
	return 64
}

// capTranscript keeps the tail within the bounds (capTranscript). One
// entry larger than the bound is kept whole: the web UI keeps its end, the
// shared reducer's items can't be cut (Open points).
func (t *Transcript) capTranscript() {
	items := t.Chat.Items
	total, from := 0, len(items)
	for from > 0 {
		size := itemSize(items[from-1])
		if len(items)-from >= MaxTranscriptItems || (from < len(items) && total+size > MaxTranscriptChars) {
			break
		}
		total += size
		from--
	}
	if from == 0 {
		return
	}
	t.Chat.Items = slices.Clone(items[from:])
	t.Chat.Version++
	t.Cut = true
}

// applyRemoteEvents applies a remote chat's events: a user_message without
// an origin is a message of the transcript (applyRemoteEvents).
func applyRemoteEvents(c *agents.Chat, events []as.Event) {
	for _, e := range events {
		if e.Kind == as.KindUserMessage && e.Origin == nil {
			c.AddUserMessage(e.Text, nil)
			continue
		}
		c.Apply(e)
	}
}

// Merge applies a read of the transcript (mergeTranscript); it reports
// whether anything new was shown.
func (t *Transcript) Merge(reply remoteproto.ChatEvents) bool {
	events := slices.Clone(reply.Events)
	slices.SortStableFunc(events, func(a, b as.Event) int { return cmpU(a.Seq, b.Seq) })
	if reply.Reset {
		*t = Transcript{Chat: &agents.Chat{}, Earlier: reply.Earlier}
		applyRemoteEvents(t.Chat, events)
		if len(events) > 0 {
			t.Last = events[len(events)-1].Seq
		}
		t.capTranscript()
		return true
	}
	var fresh []as.Event
	for _, e := range events {
		if e.Seq > t.Last {
			fresh = append(fresh, e)
		}
	}
	if len(fresh) == 0 {
		return false
	}
	applyRemoteEvents(t.Chat, fresh)
	t.Last = max(t.Last, fresh[len(fresh)-1].Seq)
	t.Earlier = t.Earlier || reply.Earlier
	t.capTranscript()
	return true
}

// NextAfter is the number a read after reply continues from, and whether the
// reply showed anything new (what readTranscript's loop decides with).
func NextAfter(last uint64, reply remoteproto.ChatEvents) (uint64, bool) {
	if reply.Reset {
		var top uint64
		for _, e := range reply.Events {
			top = max(top, e.Seq)
		}
		return top, true
	}
	progressed := false
	for _, e := range reply.Events {
		if e.Seq > last {
			last, progressed = e.Seq, true
		}
	}
	return last, progressed
}

// MaxTranscriptReads bounds one transcript read (readTranscript's maxReads).
const MaxTranscriptReads = 16

func cmpU(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// ---- files (lib/remoteFiles.ts) -------------------------------------------------

// Limits shared with Go.
const (
	MaxEdit          = 512 << 10
	MaxSearchResults = 2000
	MaxLoadedDirs    = 500
)

// FormatSize is "12 B", "1.5 KiB", "2.0 MiB".
func FormatSize(bytes int64) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/1024/1024)
}

// Conflict is what a tab does when it learns the file's state on the machine.
type Conflict uint8

const (
	ConflictSame Conflict = iota
	ConflictReload
	ConflictAsk
	ConflictGone
	ConflictUnavailable
)

// Reported is what the machine says about the file now.
type Reported struct {
	Missing, Unavailable bool
	Version              string
}

// ReportedFromStat reads a stat reply.
func ReportedFromStat(st Stat) Reported {
	if st.Kind == "file" && st.Version != "" {
		return Reported{Version: st.Version}
	}
	return Reported{Unavailable: true}
}

// ConflictDecision (conflictDecision).
func ConflictDecision(base string, r Reported, dirty bool) Conflict {
	switch {
	case r.Missing:
		return ConflictGone
	case r.Unavailable:
		return ConflictUnavailable
	case r.Version == base:
		return ConflictSame
	case dirty:
		return ConflictAsk
	}
	return ConflictReload
}

// SaveKind classifies a failed save.
type SaveKind uint8

const (
	SaveOther SaveKind = iota
	SaveConflict
	SaveNotConnected
	SaveTooLarge
	SaveRefused
	SaveTooOld
)

// SaveOutcome is what a save's error means (saveOutcome).
type SaveOutcome struct {
	Kind SaveKind
	// Text is the rest of the message; for a conflict the machine's version.
	Text string
}

var savePrefixes = []struct {
	prefix string
	kind   SaveKind
}{
	{"remote-changed: ", SaveConflict},
	{"remote-not-connected: ", SaveNotConnected},
	{"remote-too-large: ", SaveTooLarge},
	{"remote-refused: ", SaveRefused},
	{"remote-too-old: ", SaveTooOld},
}

// SaveOutcomeOf reads an error's message.
func SaveOutcomeOf(message string) SaveOutcome {
	for _, p := range savePrefixes {
		if at := strings.Index(message, p.prefix); at >= 0 {
			return SaveOutcome{Kind: p.kind, Text: strings.TrimSpace(message[at+len(p.prefix):])}
		}
	}
	return SaveOutcome{Kind: SaveOther, Text: message}
}

// SaveFailure is the sentence for a failed save (saveFailure).
func SaveFailure(o SaveOutcome, machine string) string {
	switch o.Kind {
	case SaveNotConnected:
		return "Not connected to " + machine + ": your edits are kept in this tab"
	case SaveConflict:
		return "Changed on " + machine + " since you opened it"
	case SaveTooLarge:
		if o.Text != "" {
			return o.Text
		}
		return "This file is more than a remote workspace can edit (" + FormatSize(MaxEdit) + ")"
	case SaveRefused:
		return machine + " refused the save: " + o.Text
	case SaveTooOld:
		return o.Text
	}
	return "Save failed: " + o.Text
}

// IsNotConnected: the error says the link is down.
func IsNotConnected(message string) bool { return SaveOutcomeOf(message).Kind == SaveNotConnected }

var remotePrefix = regexp.MustCompile(`^remote-[a-z-]+: `)

// CleanError drops Go's "remote-…: " prefix, as the panel does.
func CleanError(err error) string { return remotePrefix.ReplaceAllString(err.Error(), "") }

// The file tab's notices.
func ReadOnlyNotice(size int64, machine string) string {
	return fmt.Sprintf("Read-only: %s is more than a remote workspace can edit (%s). The first %s are shown. (%s)",
		FormatSize(size), FormatSize(MaxEdit), FormatSize(MaxEdit), machine)
}

func BinaryNotice(machine string) string {
	return "Binary or non-UTF-8 file on " + machine + ": not shown"
}
func ChangedNotice(machine string) string {
	return "Changed on " + machine + " since you opened it"
}
func GoneNotice(machine string) string { return "Deleted on " + machine }
func UnavailableNotice(machine string) string {
	return "On " + machine + " this is now too large to edit here, or no longer a file"
}

// TreeState is a remote folder's listed directories (TreeState).
type TreeState struct {
	Dirs     map[string][]Entry
	Order    []string
	Expanded map[string]bool
	Error    string
}

// NewTree is an empty tree.
func NewTree() *TreeState { return &TreeState{Dirs: map[string][]Entry{}, Expanded: map[string]bool{}} }

func joinRel(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// SetListing stores a directory's listing; beyond max the least recently
// opened is dropped and collapsed (setListing).
func (t *TreeState) SetListing(dir string, entries []Entry, maxDirs int) {
	t.Order = append(slices.DeleteFunc(t.Order, func(d string) bool { return d == dir }), dir)
	t.Dirs[dir] = entries
	for len(t.Order) > maxDirs {
		i := 0
		if t.Order[0] == "" {
			i = 1
		}
		drop := t.Order[i]
		t.Order = slices.Delete(t.Order, i, i+1)
		delete(t.Dirs, drop)
		delete(t.Expanded, drop)
	}
}

// TreeRow is a row of the expanded tree.
type TreeRow struct {
	Path, Name string
	Depth      int
	Kind       string
	Size       int64
	Expanded   bool
	Disabled   bool
	Reason     string
}

// VisibleRows lists the expanded part of the tree: directories first, then
// files, by name (visibleRows).
func (t *TreeState) VisibleRows() []TreeRow { return t.rows("", 0) }

func (t *TreeState) rows(dir string, depth int) []TreeRow {
	entries := slices.Clone(t.Dirs[dir])
	slices.SortStableFunc(entries, func(a, b Entry) int {
		ad, bd := a.Kind == "dir", b.Kind == "dir"
		if ad != bd {
			if ad {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	var out []TreeRow
	for _, e := range entries {
		p := joinRel(dir, e.Name)
		r := TreeRow{Path: p, Name: e.Name, Depth: depth, Kind: e.Kind, Size: e.Size, Expanded: e.Kind == "dir" && t.Expanded[p]}
		switch e.Kind {
		case "outside":
			r.Disabled, r.Reason = true, "outside the folder"
		case "other":
			r.Disabled, r.Reason = true, "not a regular file"
		}
		out = append(out, r)
		if r.Expanded {
			out = append(out, t.rows(p, depth+1)...)
		}
	}
	return out
}

// SearchState is a search of a folder (SearchState).
type SearchState struct {
	ID      string
	Matches []remoteproto.Match
	Capped  bool
	Done    bool
	Error   string
	Summary *remoteproto.SearchSummary
}

// MergeBatch adds a batch of the search with this id (mergeBatch).
func (s *SearchState) MergeBatch(id string, matches []remoteproto.Match) {
	if id != s.ID || s.Done {
		return
	}
	room := MaxSearchResults - len(s.Matches)
	if room <= 0 {
		s.Capped = true
		return
	}
	take := matches[:min(room, len(matches))]
	s.Matches = append(s.Matches, take...)
	s.Capped = len(take) < len(matches) || len(s.Matches) >= MaxSearchResults
}

// Finish ends the search with this id (finishSearch).
func (s *SearchState) Finish(id string, summary *remoteproto.SearchSummary, err string) {
	if id == s.ID {
		s.Done, s.Summary, s.Error = true, summary, err
	}
}

// FileMatches are a file's matches.
type FileMatches struct {
	Path    string
	Matches []remoteproto.Match
}

// GroupByFile groups the matches by file, in order of appearance.
func GroupByFile(matches []remoteproto.Match) []FileMatches {
	var out []FileMatches
	at := map[string]int{}
	for _, m := range matches {
		i, ok := at[m.Path]
		if !ok {
			i = len(out)
			at[m.Path] = i
			out = append(out, FileMatches{Path: m.Path})
		}
		out[i].Matches = append(out[i].Matches, m)
	}
	return out
}

// SearchNote is the line under a search (searchNote).
func (s *SearchState) Note() string {
	if s.Error != "" {
		return s.Error
	}
	n := len(s.Matches)
	cut := s.Capped
	if s.Summary != nil {
		n = s.Summary.Matches
		cut = cut || s.Summary.Truncated
	}
	if !s.Done {
		return fmt.Sprintf("%d matches…", len(s.Matches))
	}
	if cut {
		return "First " + thousands(n) + " matches (more were not shown)"
	}
	if n == 0 {
		return "No results"
	}
	files := map[string]bool{}
	for _, m := range s.Matches {
		files[m.Path] = true
	}
	return fmt.Sprintf("%s matches in %d files", thousands(n), len(files))
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ChangeGroup is a group of changed files.
type ChangeGroup struct {
	ID, Title string
	Files     []remoteproto.GitFile
}

// GroupChanges: conflicts, changes, unversioned files (groupChanges).
func GroupChanges(files []remoteproto.GitFile) []ChangeGroup {
	gs := []ChangeGroup{{ID: "conflicts", Title: "Conflicts"}, {ID: "changes", Title: "Changes"}, {ID: "untracked", Title: "Unversioned files"}}
	for _, f := range files {
		switch f.Kind {
		case "conflicted":
			gs[0].Files = append(gs[0].Files, f)
		case "untracked":
			gs[2].Files = append(gs[2].Files, f)
		default:
			gs[1].Files = append(gs[1].Files, f)
		}
	}
	return slices.DeleteFunc(gs, func(g ChangeGroup) bool { return len(g.Files) == 0 })
}

// ToggleIncluded toggles one path.
func ToggleIncluded(included []string, p string) []string {
	if slices.Contains(included, p) {
		return slices.DeleteFunc(slices.Clone(included), func(x string) bool { return x == p })
	}
	return append(slices.Clone(included), p)
}

// GroupIncluded reports whether every file of g is included.
func GroupIncluded(included []string, g ChangeGroup) bool {
	for _, f := range g.Files {
		if !slices.Contains(included, f.Path) {
			return false
		}
	}
	return true
}

// ToggleGroup includes or excludes a whole group.
func ToggleGroup(included []string, g ChangeGroup) []string {
	all := GroupIncluded(included, g)
	rest := slices.DeleteFunc(slices.Clone(included), func(p string) bool {
		return slices.ContainsFunc(g.Files, func(f remoteproto.GitFile) bool { return f.Path == p })
	})
	if all {
		return rest
	}
	for _, f := range g.Files {
		rest = append(rest, f.Path)
	}
	return rest
}

// StillChanged keeps the included paths that are still changed.
func StillChanged(included []string, files []remoteproto.GitFile) []string {
	var out []string
	for _, p := range included {
		if slices.ContainsFunc(files, func(f remoteproto.GitFile) bool { return f.Path == p }) {
			out = append(out, p)
		}
	}
	return out
}

// CommitPaths adds a renamed file's old path (commitPaths).
func CommitPaths(included []string, files []remoteproto.GitFile) []string {
	var out []string
	add := func(p string) {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	for _, p := range included {
		add(p)
		for _, f := range files {
			if f.Path == p && f.OrigPath != "" {
				add(f.OrigPath)
			}
		}
	}
	return out
}

// CommitState says whether Commit can be pressed, and why not.
func CommitState(trusted bool, machine, message string, included int) (bool, string) {
	switch {
	case !trusted:
		return false, "Restricted Mode on " + machine + ": commit is off. A commit runs the repository's hooks; trust the folder on " + machine + " to commit."
	case included == 0:
		return false, "Include at least one file"
	case strings.TrimSpace(message) == "":
		return false, "Write a commit message"
	}
	return true, ""
}

// TrustLine is the panel's trust note.
func TrustLine(trusted bool, machine string) string {
	if trusted {
		return "trusted"
	}
	return "Restricted Mode on " + machine + ": commit is off"
}

// ---- addresses (lib/remoteUri.ts) ------------------------------------------------

// Scheme is the remote URI scheme.
const Scheme = "flint-remote://"

var machinePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)

// Address is a file of a machine's folder.
type Address struct{ Machine, Folder, Path string }

// URI is flint-remote://<machine>/<folder>/<path>; "" when an element is
// not valid (remoteUri). The path is checked with Go's own rule.
func URI(a Address) string {
	if !machinePattern.MatchString(a.Machine) || a.Folder == "" || len(a.Folder) > 4096 || !strings.HasPrefix(a.Folder, "/") {
		return ""
	}
	if a.Path != "" && remoteproto.CheckPath(a.Path) != nil {
		return ""
	}
	p := ""
	if a.Path != "" {
		parts := strings.Split(a.Path, "/")
		for i, s := range parts {
			parts[i] = encodeURIComponent(s)
		}
		p = "/" + strings.Join(parts, "/")
	}
	return Scheme + a.Machine + "/" + encodeURIComponent(a.Folder) + p
}

// encodeURIComponent is JavaScript's: everything but A–Z a–z 0–9 - _ . ! ~ * ' ( ).
func encodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// AddressName is the file name of an address (addressName).
func AddressName(a Address) string {
	from := a.Path
	if from == "" {
		from = a.Folder
	}
	return path.Base("/" + from)
}

// CheckOpenPath is the panel's "Open file" field check: './' dropped, Go's
// rule applied, empty refused. It returns the path or why not.
func CheckOpenPath(input string) (string, string) {
	rel := strings.TrimPrefix(strings.TrimSpace(input), "./")
	if err := remoteproto.CheckPath(rel); err != nil {
		return "", err.Error()
	}
	if rel == "" {
		return "", "A file is needed"
	}
	if !utf8.ValidString(rel) {
		return "", "path is not valid UTF-8"
	}
	return rel, ""
}

// ---- run configurations (lib/remoteCode.ts) ------------------------------------

// DebugWhy is "" when a configuration can be debugged, else why not
// (debugAction).
func DebugWhy(c RunConfig) string {
	if c.Debug != "" {
		return ""
	}
	if c.Why != "" {
		return c.Why
	}
	return "Only Go, Python, npm and node configurations can be debugged"
}

// IsTooOld: the daemon is too old for language servers and debugging.
func IsTooOld(err error) bool { return strings.Contains(err.Error(), "remote-too-old: ") }

// TooOldNotice is what the panel says then.
func TooOldNotice(machine string) string {
	return "Flint on " + machine + " is too old for language servers and debugging: update it"
}

var errorPrefixes = []string{"remote-refused: ", "remote-too-old: ", "remote-busy: ", "remote-not-connected: ", "remote-too-large: ", "remote-changed: "}

// ErrorText is a binding's error without Go's kind prefix (remoteErrorText).
func ErrorText(err error) string {
	msg := err.Error()
	for _, p := range errorPrefixes {
		if at := strings.Index(msg, p); at >= 0 {
			msg = msg[at+len(p):]
			break
		}
	}
	return strings.TrimSpace(msg)
}
