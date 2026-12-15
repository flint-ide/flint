package diff

import (
	"image"
	"image/color"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/internal/git"
	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/theme"
)

func rgba(r, g, b, a uint8) color.NRGBA { return color.NRGBA{R: r, G: g, B: b, A: a} }

var (
	testFace   = editor.GoMono()
	testShaper = sync.OnceValue(func() *text.Shaper {
		return text.NewShaper(text.NoSystemFonts(), text.WithCollection(append([]giofont.FontFace{testFace}, gofont.Collection()...)))
	})
)

func testConfig() Config {
	th := theme.Default(true)
	th.UIFont = []string{"Go"}
	return Config{Theme: th, Face: testFace, Shaper: testShaper()}
}

// harness runs a widget through Gio's real input.Router at 1 px per dp.
type harness struct {
	r    input.Router
	ops  op.Ops
	size image.Point
	now  time.Time
	w    func(gtx layout.Context) layout.Dimensions
}

func newHarness(w func(gtx layout.Context) layout.Dimensions) *harness {
	return &harness{size: image.Pt(1000, 600), now: time.Unix(1000, 0), w: w}
}

func (h *harness) frame() {
	h.ops.Reset()
	h.now = h.now.Add(20 * time.Millisecond)
	gtx := layout.Context{Ops: &h.ops, Source: h.r.Source(), Constraints: layout.Exact(h.size), Now: h.now,
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	h.w(gtx)
	h.r.Frame(&h.ops)
}

func (h *harness) click(x, y int) {
	p := f32.Pt(float32(x), float32(y))
	h.r.Queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p, Time: time.Duration(h.now.UnixNano())},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p, Time: time.Duration(h.now.UnixNano())},
	)
	h.frame()
	h.frame()
}

func (h *harness) key(name key.Name, mods key.Modifiers) {
	h.r.Queue(key.Event{Name: name, Modifiers: mods, State: key.Press})
	h.frame()
}

func (h *harness) scroll(x, y int, dy float32) {
	h.r.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(float32(x), float32(y)), Scroll: f32.Pt(0, dy)})
	h.frame()
}

func numberedText(n int, change map[int]string) string {
	var ls []string
	for i := range n {
		if s, ok := change[i]; ok {
			ls = append(ls, s)
			continue
		}
		ls = append(ls, "line "+itoa(i))
	}
	return strings.Join(ls, "\n")
}

func loadedDiff(t *testing.T) (*DiffView, *harness) {
	t.Helper()
	base := numberedText(200, nil)
	cur := numberedText(200, map[int]string{20: "changed 20", 100: "changed 100", 180: "changed 180"})
	f := &fakeDiff{
		revs:    map[string]git.Revision{"HEAD:/r/a.go": {Exists: true, Content: base}},
		working: map[string]workspace.FileContent{"/r/a.go": {Content: cur}},
	}
	v := NewDiffView(testConfig(), f)
	v.Open(Request{RepoRoot: "/r", Path: "/r/a.go"})
	v.load.wait()
	h := newHarness(v.Layout)
	h.frame()
	if v.Model() == nil || len(v.Model().Hunks) != 3 {
		t.Fatalf("model not loaded: %+v err %v", v.Model(), v.err)
	}
	return v, h
}

func TestDiffViewNavigation(t *testing.T) {
	v, h := loadedDiff(t)
	h.click(500, 300) // focus
	var seen []int
	for range 4 {
		h.key(key.NameF7, 0)
		seen = append(seen, v.CurrentChange())
	}
	if want := []int{0, 1, 2, 0}; !equalInts(seen, want) {
		t.Fatalf("F7 went %v, want %v", seen, want)
	}
	h.key(key.NameF7, key.ModShift)
	if v.CurrentChange() != 2 {
		t.Errorf("Shift+F7 from the first change wraps to the last, got %d", v.CurrentChange())
	}
	// The change's first row is in view.
	row := v.Model().HunkStarts(v.Mode)[2]
	if y := float32(row)*v.lineH() - v.ScrollY(); y < 0 || y > float32(v.body.Dy()) {
		t.Errorf("change 3 at y %v, outside the view", y)
	}
	// The toolbar's Prev button.
	findClick(t, h, &v.prev, 16)
	if v.CurrentChange() != 1 {
		t.Errorf("Prev from change 3: %d", v.CurrentChange())
	}
}

// findClick moves the pointer along the line y until c is hovered, then
// clicks there.
func findClick(t *testing.T, h *harness, c *widget.Clickable, y int) {
	t.Helper()
	for x := h.size.X - 4; x > 0; x -= 6 {
		h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x), float32(y))})
		h.frame()
		if c.Hovered() {
			h.click(x, y)
			return
		}
	}
	t.Fatal("button not found")
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDiffViewFoldClickAndScroll(t *testing.T) {
	v, h := loadedDiff(t)
	rows := v.Model().Rows(SideBySide)
	if rows[0].Kind != RowFold {
		t.Fatalf("first row %+v", rows[0])
	}
	n := len(rows)
	lh := int(v.lineH())
	h.click(300, v.body.Min.Y+lh/2) // the first row: a fold
	if got := len(v.Model().Rows(SideBySide)); got <= n {
		t.Fatalf("clicking the fold didn't expand it: %d rows", got)
	}
	h.scroll(300, 300, 10) // an X11 wheel notch: three lines (package wheel)
	want := float32(10)
	if runtime.GOOS == "linux" {
		want = 3 * v.lineH()
	}
	if v.ScrollY() != want {
		t.Errorf("scrolled to %v, want %v", v.ScrollY(), want)
	}
	h.scroll(300, 300, 4) // a touchpad step: its own distance
	if v.ScrollY() != want+4 {
		t.Errorf("a touchpad step scrolled to %v, want %v", v.ScrollY(), want+4)
	}
	h.key(key.NameEnd, 0)
	end := v.ScrollY()
	h.scroll(300, 300, 1000)
	if v.ScrollY() != end {
		t.Errorf("scrolling stops at the end: %v vs %v", v.ScrollY(), end)
	}
}

func TestDiffViewModeToggleKeepsChange(t *testing.T) {
	v, h := loadedDiff(t)
	opened := ""
	v.OnOpenFile = func(p string) { opened = p }
	h.frame()
	v.NextChange(1)
	v.NextChange(1)
	h.frame()
	v.SetMode(Unified)
	h.frame()
	if v.Mode != Unified || v.CurrentChange() != 1 {
		t.Fatalf("mode %v change %d", v.Mode, v.CurrentChange())
	}
	findClick(t, h, &v.open, 16)
	if opened != "/r/a.go" {
		t.Errorf("Open file: %q", opened)
	}
}

func TestDiffViewNoteAndError(t *testing.T) {
	f := &fakeDiff{revs: map[string]git.Revision{"HEAD:/r/b": {Exists: true, Binary: true}}}
	v := NewDiffView(testConfig(), f)
	v.Open(Request{RepoRoot: "/r", Path: "/r/b"})
	v.load.wait()
	h := newHarness(v.Layout)
	h.frame()
	if v.note != BinaryNote || v.Model() != nil {
		t.Errorf("note %q", v.note)
	}
	v.Open(Request{RepoRoot: "/r", Path: "/r/b", BaseRev: "bad"})
	v.load.wait()
	h.frame()
	if v.err == nil {
		t.Error("error not shown")
	}
}

// fakeMerge is a MergeSource with a file on "disk".
type fakeMerge struct {
	mu       sync.Mutex
	file     git.ConflictFile
	disk     string
	writes   []string // "save|resolve overwrite allowMarkers"
	resolved bool
}

func (f *fakeMerge) Conflict(string) (git.ConflictFile, error) { return f.file, nil }

func (f *fakeMerge) write(kind, content, expected string, allow, overwrite bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, kind+" "+boolStr(overwrite)+" "+boolStr(allow))
	if !overwrite && f.disk != expected {
		return git.ErrChangedOnDisk
	}
	f.disk = content
	return nil
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (f *fakeMerge) SaveMergeResult(_, content, expected string, overwrite bool) error {
	return f.write("save", content, expected, false, overwrite)
}

func (f *fakeMerge) MarkResolved(_, content, expected string, allow, overwrite bool) error {
	return f.write("resolve", content, expected, allow, overwrite)
}

const conflicted = "package x\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\nmid\n<<<<<<< HEAD\na\n=======\nb\n>>>>>>> feature\nend\n"

func loadedMerge(t *testing.T) (*MergeView, *fakeMerge, *harness) {
	t.Helper()
	f := &fakeMerge{disk: conflicted, file: git.ConflictFile{
		Base: git.Revision{Exists: true}, Current: git.Revision{Exists: true}, Incoming: git.Revision{Exists: true},
		Working: git.Revision{Exists: true, Content: conflicted},
		Sides:   git.ConflictSides{Operation: "merging", Current: git.ConflictSide{Label: "main", Detail: "HEAD"}, Incoming: git.ConflictSide{Label: "feature", Detail: "MERGE_HEAD"}},
	}}
	v := NewMergeView(testConfig(), f, "/r", "/r/x.go")
	v.load.wait()
	h := newHarness(v.Layout)
	h.frame()
	h.frame()
	if !v.Editable() || len(v.Conflicts()) != 2 {
		t.Fatalf("not loaded: %+v", v.Conflicts())
	}
	return v, f, h
}

// barButton returns the centre of conflict i's action button k, found by
// clicking along the opening marker's line (the bar is right-aligned).
func barButton(t *testing.T, v *MergeView, h *harness, i, k int) {
	t.Helper()
	y, ok := v.lineTop(v.Conflicts()[i].Open)
	if !ok {
		t.Fatal("conflict not visible")
	}
	top := h.size.Y - v.area.Y
	before := len(v.Conflicts())
	for x := h.size.X - 20; x > 0; x -= 8 {
		h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x), float32(top+y+5))})
		h.frame()
		if v.bars[i].b[k].Hovered() {
			h.click(x, top+y+5)
			if len(v.Conflicts()) != before-1 {
				t.Fatalf("clicking %q left %d conflicts", actionLabels[k], len(v.Conflicts()))
			}
			return
		}
	}
	t.Fatalf("button %q of conflict %d not found", actionLabels[k], i)
}

func TestMergeViewAcceptFromBar(t *testing.T) {
	v, _, h := loadedMerge(t)
	barButton(t, v, h, 0, int(AcceptIncoming))
	if got := v.Editor().Text(); !strings.HasPrefix(got, "package x\ntheirs\nmid\n") {
		t.Fatalf("after Accept Incoming: %q", got)
	}
	if !v.Dirty() {
		t.Error("not dirty after resolving")
	}
	if total, _ := v.Position(); total != 1 {
		t.Errorf("total %d", total)
	}
	barButton(t, v, h, 0, int(AcceptBoth))
	if got := v.Editor().Text(); got != "package x\ntheirs\nmid\na\nb\nend\n" {
		t.Fatalf("after Accept Both: %q", got)
	}
	// One undo brings the second conflict back.
	v.Editor().Undo()
	h.frame()
	if len(v.Conflicts()) != 1 {
		t.Errorf("undo: %d conflicts", len(v.Conflicts()))
	}
}

func TestMergeViewCommandsAndSave(t *testing.T) {
	v, f, h := loadedMerge(t)
	v.GoConflict(1)
	if _, idx := v.Position(); idx != 0 {
		t.Fatalf("GoConflict: index %d", idx)
	}
	v.GoConflict(1)
	v.ResolveAtCursor(AcceptBothIncomingFirst)
	h.frame()
	if !strings.Contains(v.Editor().Text(), "mid\nb\na\nend") {
		t.Fatalf("resolve at cursor: %q", v.Editor().Text())
	}
	// Mod+S saves through the editor's focus.
	h.key("S", key.ModShortcut)
	v.write.wait()
	h.frame()
	if len(f.writes) != 1 || f.writes[0] != "save 0 0" || v.Dirty() {
		t.Fatalf("writes %v dirty %v", f.writes, v.Dirty())
	}
	// Mark as Resolved with a conflict left asks first.
	v.MarkResolved()
	h.frame()
	if v.ask == nil || !strings.Contains(v.ask.msg, "1 conflict in x.go still has markers") {
		t.Fatalf("no question: %+v", v.ask)
	}
	resolved := false
	v.OnResolved = func() { resolved = true }
	clickConfirm(t, v, h, true)
	v.write.wait()
	h.frame()
	if !resolved || f.writes[1] != "resolve 0 1" {
		t.Errorf("writes %v resolved %v", f.writes, resolved)
	}
}

// clickConfirm presses the confirmation bar's action (yes) or Cancel.
func clickConfirm(t *testing.T, v *MergeView, h *harness, yes bool) {
	t.Helper()
	c := &v.no
	if yes {
		c = &v.yes
	}
	for y := 32; y < 140; y += 4 {
		for x := h.size.X - 10; x > h.size.X-300; x -= 6 {
			h.r.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x), float32(y))})
			h.frame()
			if c.Hovered() {
				h.click(x, y)
				return
			}
		}
	}
	t.Fatal("confirmation button not found")
}

func TestMergeViewChangedOnDisk(t *testing.T) {
	v, f, h := loadedMerge(t)
	v.Resolve(0, AcceptCurrent)
	f.disk = "someone else's\n"
	v.Save()
	v.write.wait()
	h.frame()
	if v.ask == nil || v.ask.action != "Overwrite" {
		t.Fatalf("no overwrite question: %+v", v.ask)
	}
	clickConfirm(t, v, h, true)
	v.write.wait()
	h.frame()
	if len(f.writes) != 2 || f.writes[1] != "save 1 0" || f.disk != v.text() {
		t.Errorf("writes %v", f.writes)
	}
}

func TestMergeViewFollowsDisk(t *testing.T) {
	v, _, h := loadedMerge(t)
	fresh := strings.Replace(conflicted, "mid", "middle", 1)
	v.FileChanged(fresh)
	h.frame()
	if v.Editor().Text() != fresh || v.Dirty() {
		t.Fatalf("not followed: %q dirty %v", v.Editor().Text(), v.Dirty())
	}
	v.Resolve(0, AcceptCurrent)
	v.FileChanged(conflicted)
	if msg, isErr := v.Notice(); !isErr || !strings.Contains(msg, "unsaved edits") {
		t.Errorf("notice %q", msg)
	}
}

func TestMergeViewNotEditable(t *testing.T) {
	f := &fakeMerge{file: git.ConflictFile{Current: git.Revision{Exists: true}, Sides: git.ConflictSides{
		Current: git.ConflictSide{Label: "main"}, Incoming: git.ConflictSide{Label: "feature"}}}}
	v := NewMergeView(testConfig(), f, "/r", "/r/x.go")
	v.load.wait()
	h := newHarness(v.Layout)
	h.frame()
	if v.Editable() {
		t.Fatal("a missing working file can't be edited")
	}
	if got := notEditable(v.data); !strings.Contains(got, "changed in current (main), deleted in incoming (feature)") {
		t.Errorf("message %q", got)
	}
	v.Save()
	v.MarkResolved()
	if len(f.writes) != 0 {
		t.Error("wrote a file it can't edit")
	}
}

// fakeHistory is a HistorySource.
type fakeHistory struct {
	fakeDiff
	commits []git.FileCommit
}

func (f *fakeHistory) FileHistory(string, int) (string, []git.FileCommit, error) {
	return "/r", f.commits, nil
}

func TestHistoryView(t *testing.T) {
	f := &fakeHistory{commits: []git.FileCommit{
		{Commit: git.Commit{Hash: "cccccccccc", Subject: "third", Author: "A", Time: 3}, Path: "a.go", Kind: git.Modified},
		{Commit: git.Commit{Hash: "bbbbbbbbbb", Subject: "second", Author: "B", Time: 2}, Path: "a.go", OrigPath: "old.go", Kind: git.Renamed},
		{Commit: git.Commit{Hash: "aaaaaaaaaa", Subject: "first", Author: "C", Time: 1}, Path: "old.go", Kind: git.Added},
	}}
	f.revs = map[string]git.Revision{
		"bbbbbbbbbb^:/r/old.go": {Exists: true, Content: "x"}, "bbbbbbbbbb:/r/a.go": {Exists: true, Content: "y"},
	}
	v := NewHistoryView(testConfig(), f, "/r/a.go")
	var opened []Request
	v.OnOpenDiff = func(r Request) { opened = append(opened, r) }
	v.load.wait()
	h := newHarness(v.Layout)
	h.frame()
	if len(v.Commits()) != 3 || v.Selected() != 0 || v.Diff().Request().Rev != "cccccccccc" {
		t.Fatalf("loaded %d, selected %d, diff %+v", len(v.Commits()), v.Selected(), v.Diff().Request())
	}
	h.click(300, 32+2+22+11) // the second row
	if v.Selected() != 1 {
		t.Fatalf("click selected %d", v.Selected())
	}
	v.Diff().load.wait()
	h.frame()
	if r := v.Diff().Request(); r.BasePath != "/r/old.go" || r.BaseRev != "bbbbbbbbbb^" {
		t.Errorf("diff of a rename: %+v", r)
	}
	if m := v.Diff().Model(); m == nil || len(m.Hunks) != 1 {
		t.Errorf("diff model %+v", m)
	}
	h.key(key.NameDownArrow, 0)
	if v.Selected() != 2 {
		t.Errorf("Down: %d", v.Selected())
	}
	h.key(key.NameDownArrow, 0)
	if v.Selected() != 2 {
		t.Errorf("Down at the end: %d", v.Selected())
	}
	h.key(key.NameReturn, 0)
	if len(opened) != 1 || opened[0].Rev != "aaaaaaaaaa" {
		t.Fatalf("Enter opened %+v", opened)
	}
	v.CompareSelected()
	if opened[1].Rev != "" || opened[1].BaseRev != "aaaaaaaaaa" || opened[1].BasePath != "/r/old.go" || opened[1].Path != "/r/a.go" {
		t.Errorf("compare with current %+v", opened[1])
	}
	h.key(key.NameUpArrow, 0)
	if v.Selected() != 1 {
		t.Errorf("Up: %d", v.Selected())
	}
}
