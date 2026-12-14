package controls

import (
	"image"
	"testing"
	"time"

	"gioui.org/io/key"
)

func TestCheckbox(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var c Checkbox
	changes := 0
	p := CheckboxProps{Label: "Remember me"}
	f := func(gtx C, k *Kit) {
		c.Layout(gtx, k, p)
		if c.Changed() {
			changes++
		}
	}
	h.frames(2, f)
	// A click on the label toggles.
	h.click(60, 8)
	h.frames(2, f)
	if !c.Checked || changes != 1 {
		t.Errorf("click: checked=%v changes=%d", c.Checked, changes)
	}
	// Space toggles; Enter doesn't (it belongs to the form).
	h.key(key.NameSpace)
	h.frames(2, f)
	if c.Checked || changes != 2 {
		t.Errorf("space: checked=%v changes=%d", c.Checked, changes)
	}
	h.key(key.NameReturn)
	h.frames(2, f)
	if c.Checked || changes != 2 {
		t.Errorf("Enter toggled the checkbox: checked=%v changes=%d", c.Checked, changes)
	}
	// Disabled: no toggling.
	p.Disabled = true
	h.frames(2, f)
	h.click(8, 8)
	h.frames(2, f)
	if c.Checked {
		t.Error("a disabled checkbox toggled")
	}
}

func TestCheckboxSize(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var c Checkbox
	var d D
	h.frame(func(gtx C, k *Kit) { d = c.Layout(gtx, k, CheckboxProps{}) })
	eq(t, "bare box", d.Size, image.Pt(16, 16))
	h.frame(func(gtx C, k *Kit) { d = c.Layout(gtx, k, CheckboxProps{Label: "x", Description: "more"}) })
	if d.Size.X <= 24 || d.Size.Y <= 16 {
		t.Errorf("label+description size %v", d.Size)
	}
}

func TestSwitch(t *testing.T) {
	h := newHarness(image.Pt(200, 100))
	var s Switch
	var d D
	n := 0
	p := SwitchProps{}
	f := func(gtx C, k *Kit) {
		d = s.Layout(gtx, k, p)
		if s.Changed() {
			n++
		}
	}
	h.frames(2, f)
	eq(t, "track", d.Size, image.Pt(32, 18))
	h.click(10, 9)
	h.frames(2, f)
	if !s.On || n != 1 {
		t.Errorf("click: on=%v n=%d", s.On, n)
	}
	h.key(key.NameSpace)
	h.frames(2, f)
	if s.On || n != 2 {
		t.Errorf("space: on=%v n=%d", s.On, n)
	}
	p.Small = true
	h.frames(1, f)
	eq(t, "small track", d.Size, image.Pt(24, 14))
	// Saving ignores input.
	p = SwitchProps{Saving: true}
	h.frames(2, f)
	h.click(10, 9)
	h.frames(2, f)
	if s.On {
		t.Error("a saving switch toggled")
	}
}

func TestSwitchAnimates(t *testing.T) {
	h := newHarness(image.Pt(200, 100))
	var s Switch
	now := time.Unix(1000, 0)
	frame := func() {
		h.Gtx.Now = now
		h.frame(func(gtx C, k *Kit) { s.Layout(gtx, k, SwitchProps{}) })
	}
	frame()
	s.On = true
	now = now.Add(16 * time.Millisecond)
	frame()
	if s.pos <= 0 || s.pos >= 1 {
		t.Errorf("thumb should be mid-way after one frame, pos = %v", s.pos)
	}
	for i := 0; i < 30; i++ {
		now = now.Add(16 * time.Millisecond)
		frame()
	}
	eq(t, "arrived", s.pos, float32(1))
}

func TestSegmentMove(t *testing.T) {
	opts := []SegmentOption{{Value: "a"}, {Value: "b", Disabled: true}, {Value: "c"}, {Value: "d"}}
	cases := []struct {
		cur  int
		name key.Name
		want int
	}{
		{0, key.NameRightArrow, 2}, // skips the disabled option
		{2, key.NameRightArrow, 3},
		{3, key.NameRightArrow, 0}, // wraps
		{0, key.NameLeftArrow, 3},
		{2, key.NameLeftArrow, 0},
		{2, key.NameHome, 0},
		{0, key.NameEnd, 3},
		{2, key.NameUpArrow, 2}, // not a segment key
	}
	for _, c := range cases {
		if got := SegmentMove(opts, c.cur, c.name); got != c.want {
			t.Errorf("SegmentMove(%d, %s) = %d, want %d", c.cur, c.name, got, c.want)
		}
	}
	if got := SegmentMove([]SegmentOption{{Disabled: true}}, 0, key.NameRightArrow); got != 0 {
		t.Errorf("all disabled: %d", got)
	}
}

func TestSegmentClickAndKeys(t *testing.T) {
	h := newHarness(image.Pt(400, 100))
	var s Segment
	s.Value = "day"
	var d D
	p := SegmentProps{Size: SegSM, Options: []SegmentOption{{Value: "day", Label: "Day"}, {Value: "week", Label: "Week"}, {Value: "month", Label: "Month"}}}
	changes := 0
	f := func(gtx C, k *Kit) {
		d = s.Layout(gtx, k, p)
		if s.Changed() {
			changes++
		}
	}
	h.frames(2, f)
	eq(t, "track height", d.Size.Y, 28) // 24 dp options in a 2 dp padded track
	// Click the third option (the track is a few dp wide per label: aim at its right end).
	h.click(d.Size.X-20, 14)
	h.frames(2, f)
	eq(t, "clicked value", s.Value, "month")
	eq(t, "changes", changes, 1)
	if !h.focused(&s) {
		t.Error("click should focus the segment")
	}
	h.key(key.NameLeftArrow)
	h.frames(2, f)
	eq(t, "left", s.Value, "week")
	h.key(key.NameRightArrow)
	h.key(key.NameRightArrow)
	h.frames(3, f)
	eq(t, "right twice wraps", s.Value, "day")
	h.key(key.NameEnd)
	h.frames(2, f)
	eq(t, "end", s.Value, "month")
	// Sizes.
	for sz, want := range map[SegmentSize]int{SegMD: 36, SegLG: 40, SegXS: 32, SegSM: 28} {
		p.Size = sz
		h.frame(f)
		eq(t, "track height", d.Size.Y, want)
	}
	// A disabled option can't be clicked.
	p.Options[1].Disabled = true
	p.Size = SegSM
	s.Value = "day"
	h.frames(2, f)
	changes = 0
	h.click(d.Size.X/2, 14)
	h.frames(2, f)
	if s.Value != "day" || changes != 0 {
		t.Errorf("disabled option chosen: %q, %d changes", s.Value, changes)
	}
}

func TestSelect(t *testing.T) {
	h := newHarness(image.Pt(400, 400))
	var s Select
	s.Value = "b"
	opts := []Option{{Value: "a", Label: "Alpha"}, {Value: "b", Label: "Bravo"}, {Value: "c", Label: "Charlie", Disabled: true}, {Value: "d", Label: "Delta"}}
	var d D
	p := SelectProps{Options: opts, Size: SM}
	changes := 0
	f := func(gtx C, k *Kit) {
		d = s.Layout(gtx, k, p)
		if s.Changed() {
			changes++
		}
	}
	h.frames(2, f)
	eq(t, "height", d.Size.Y, 32)
	// Click opens; the highlight starts on the chosen option.
	h.click(10, 10)
	h.frames(3, f)
	if !s.IsOpen() {
		t.Fatal("click didn't open the select")
	}
	vis := FilterEntries(s.entries(p), "")
	e := s.entries(p)
	eq(t, "cursor starts on the chosen option", e[vis[s.menu.cursor]].Key, "b")
	// Down skips the disabled option; Enter chooses.
	h.key(key.NameDownArrow)
	h.frames(2, f)
	h.key(key.NameReturn)
	h.frames(3, f)
	eq(t, "value", s.Value, "d")
	eq(t, "changes", changes, 1)
	if s.IsOpen() {
		t.Error("choosing should close the popup")
	}
	if !h.focused(&s) {
		t.Error("the trigger should get the focus back")
	}
	// ArrowDown opens it from the keyboard; Escape closes without changing.
	h.key(key.NameDownArrow)
	h.frames(3, f)
	if !s.IsOpen() {
		t.Fatal("ArrowDown didn't open the select")
	}
	h.key(key.NameEscape)
	h.frames(3, f)
	eq(t, "still d", s.Value, "d")
	eq(t, "no more changes", changes, 1)
	// Choosing the current option is not a change.
	h.key(key.NameSpace)
	h.frames(3, f)
	if !s.IsOpen() {
		t.Fatal("Space didn't open the select")
	}
	h.key(key.NameReturn)
	h.frames(3, f)
	eq(t, "no change for the same value", changes, 1)
}

func TestSelectDisabledDoesNotOpen(t *testing.T) {
	h := newHarness(image.Pt(300, 300))
	var s Select
	p := SelectProps{Options: []Option{{Value: "a", Label: "A"}}, Disabled: true}
	f := func(gtx C, k *Kit) { s.Layout(gtx, k, p) }
	h.frames(2, f)
	h.click(10, 10)
	h.frames(3, f)
	if s.IsOpen() {
		t.Error("a disabled select opened")
	}
}

func TestSelectAllowEmptyAndGroups(t *testing.T) {
	var s Select
	p := SelectProps{
		AllowEmpty: true, EmptyLabel: "— none —",
		Options: []Option{{Value: "a", Label: "A", Group: "G1"}, {Value: "b", Label: "B", Group: "G1"}, {Value: "c", Label: "C", Group: "G2"}},
	}
	e := s.entries(p)
	want := []string{"— none —", "G1", "A", "B", "G2", "C"}
	if len(e) != len(want) {
		t.Fatalf("%d entries, want %d", len(e), len(want))
	}
	for i, w := range want {
		if e[i].Label != w {
			t.Errorf("entry %d = %q, want %q", i, e[i].Label, w)
		}
	}
	if !e[0].Checked {
		t.Error("the empty value should be checked when Value is empty")
	}
	if !OpensAsMenu(p.Options, SearchAuto, 4) {
		t.Error("groups should open the menu look")
	}
	if OpensAsMenu([]Option{{Value: "a"}}, SearchAuto, 3) {
		t.Error("a short plain list opens the list look")
	}
	if !OpensAsMenu([]Option{{Value: "a"}}, SearchAuto, 9) || !OpensAsMenu(nil, SearchOn, 1) || OpensAsMenu(nil, SearchOff, 50) {
		t.Error("search rules")
	}
}

func TestSelectSearchesLongLists(t *testing.T) {
	h := newHarness(image.Pt(400, 500))
	var s Select
	var opts []Option
	for _, n := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta", "iota", "kappa"} {
		opts = append(opts, Option{Value: n, Label: n})
	}
	p := SelectProps{Options: opts}
	f := func(gtx C, k *Kit) { s.Layout(gtx, k, p) }
	h.frames(2, f)
	h.click(10, 10)
	h.frames(3, f)
	if !s.menu.withSearch(MenuProps{Entries: s.entries(p), Search: p.Search}) {
		t.Fatal("10 options should get a filter box")
	}
	h.typeText(&s.menu.search.ed, "eta")
	h.frames(3, f)
	h.key(key.NameReturn)
	h.frames(3, f)
	// beta, zeta, eta, theta match "eta" in list order: the first is beta.
	eq(t, "value", s.Value, "beta")
}

func TestKbdAndFormatKeys(t *testing.T) {
	cases := []struct {
		spec string
		mac  bool
		want string
	}{
		{"Mod+Shift+O", true, "⇧⌘O"},
		{"Mod+Shift+O", false, "Ctrl+Shift+O"},
		{"Ctrl+Alt+Shift+Mod+K", true, "⌃⌥⇧⌘K"},
		{"Mod+Enter", true, "⌘↵"},
		{"Mod+Enter", false, "Ctrl+Enter"},
		{"Escape", false, "Esc"},
		{"Mod+Backspace", true, "⌘⌫"},
		{"Mod+ArrowUp", false, "Ctrl+↑"},
		{"Meta+K", false, "Super+K"},
		{"Cmd+K", true, "⌘K"},
		{"Mod++", false, "Ctrl++"},
		{"F5", false, "F5"},
		{"PageDown", false, "PageDown"},
	}
	for _, c := range cases {
		got, ok := FormatKeys(c.spec, c.mac)
		if !ok || got != c.want {
			t.Errorf("FormatKeys(%q, mac=%v) = %q, %v; want %q", c.spec, c.mac, got, ok, c.want)
		}
	}
	if _, ok := FormatKeys("Hyper+K", false); ok {
		t.Error("an unknown modifier should fail")
	}
	h := newHarness(image.Pt(300, 100))
	var d D
	h.frame(func(gtx C, k *Kit) { d = k.Kbd(gtx, "K", KbdProps{}) })
	eq(t, "single key cap", d.Size, image.Pt(22, 22))
	h.frame(func(gtx C, k *Kit) { d = k.Kbd(gtx, "⌘⇧P", KbdProps{}) })
	if d.Size.X <= 22 || d.Size.Y != 22 {
		t.Errorf("symbol cap %v", d.Size)
	}
	h.frame(func(gtx C, k *Kit) { d = k.Keys(gtx, []string{"Ctrl", "K"}, KbdProps{}) })
	if d.Size.X <= 44 {
		t.Errorf("keys group %v", d.Size)
	}
}

func TestBadge(t *testing.T) {
	h := newHarness(image.Pt(300, 100))
	var b Badge
	var d D
	h.frame(func(gtx C, k *Kit) { d = b.Layout(gtx, k, BadgeProps{Text: "open", Color: BadgeGreen}) })
	eq(t, "sm height", d.Size.Y, 20)
	h.frame(func(gtx C, k *Kit) { d = b.Layout(gtx, k, BadgeProps{Text: "open", Large: true}) })
	eq(t, "md height", d.Size.Y, 24)
	// Removable: the close button reports a click.
	p := BadgeProps{Text: "file.go", Removable: true, Style: BadgeLightBorder}
	f := func(gtx C, k *Kit) { d = b.Layout(gtx, k, p) }
	h.frames(2, f)
	h.click(d.Size.X-8, 10)
	h.frames(2, f)
	if !b.Removed() {
		t.Error("click on the × not reported")
	}
	if b.Removed() {
		t.Error("Removed reported twice")
	}
}

func TestTooltipShowsAfterDelay(t *testing.T) {
	h := newHarness(image.Pt(300, 200))
	var tip Tooltip
	var btn IconButton
	clicks := 0
	now := time.Unix(1000, 0)
	shown := func() bool { return tip.inside && !tip.pressed && !now.Before(tip.since.Add(500*time.Millisecond)) }
	frame := func() {
		h.Gtx.Now = now
		h.frame(func(gtx C, k *Kit) {
			tip.Layout(gtx, k, TooltipProps{Text: "Save", Shortcut: "Mod+S"}, func(gtx C) D {
				d := btn.Layout(gtx, k, IconButtonProps{Icon: "check", Variant: Ghost, Size: SM})
				if btn.Clicked() {
					clicks++
				}
				return d
			})
		})
	}
	frame()
	frame()
	h.Move(16, 16)
	frame()
	frame()
	if !tip.inside {
		t.Fatal("hover not detected")
	}
	if shown() {
		t.Error("the tip must wait for its delay")
	}
	now = now.Add(600 * time.Millisecond)
	frame()
	if !shown() {
		t.Error("the tip should show after the delay")
	}
	// The widget below still takes the click (the tooltip's area passes events through).
	h.click(16, 16)
	frame()
	frame()
	if clicks != 1 {
		t.Error("the button under the tooltip didn't get the click")
	}
	// A press hides the tip until the pointer leaves.
	if shown() {
		t.Error("the tip should hide while pressed")
	}
	h.Move(250, 150)
	frame()
	frame()
	if tip.inside {
		t.Error("leave not detected")
	}
}

func TestEmptyAndSpinner(t *testing.T) {
	h := newHarness(image.Pt(400, 300))
	var d D
	h.frame(func(gtx C, k *Kit) {
		d = k.Empty(gtx, EmptyProps{Icon: "database", Title: "No connections yet", Description: "Add one to begin."})
	})
	if d.Size.X != 400 || d.Size.Y < 80+48 {
		t.Errorf("empty state size %v", d.Size)
	}
	// An action wider than the padded width (a narrow sidebar) gets the
	// whole width instead of the padded one.
	narrow := newHarness(image.Pt(220, 300))
	got := 0
	narrow.frame(func(gtx C, k *Kit) {
		k.Empty(gtx, EmptyProps{Title: "T", Action: func(gtx C) D {
			got = gtx.Constraints.Max.X
			return D{Size: image.Pt(gtx.Constraints.Max.X, 10)}
		}})
	})
	eq(t, "action width", got, 220)
	h.frame(func(gtx C, k *Kit) { d = Spinner{}.Layout(gtx, k, 0) })
	eq(t, "spinner", d.Size, image.Pt(16, 16))
	if a := SpinAngle(time.Unix(5, 0)); a != 0 {
		t.Errorf("a whole second is a whole turn: %v", a)
	}
	if a := SpinAngle(time.Unix(5, 500_000_000)); a < 3.1 || a > 3.2 {
		t.Errorf("half a turn: %v", a)
	}
}
