package buffer

import (
	"strings"
	"testing"
)

// FuzzEdits drives a Doc with a script of edits, undos and redos decoded from
// the fuzzer's bytes, and checks it against a plain string after every step:
// the text, the line index and rune offsets (check), and that undoing
// everything gives back the start and redoing everything the end.
func FuzzEdits(f *testing.F) {
	f.Add("hello\nworld", []byte{0, 3, 1, 'x', 2, 5, 1, 3, 4, 0, 9, 9})
	f.Add("", []byte{0, 0, 0, '\n', 0, 0, 0, '\n', 3, 3, 4, 4})
	f.Add("a\r\nb\r\nc", []byte{5, 1, 2, 'y', 1, 0, 7, 0, 3, 5, 2, 1, 'z'})
	f.Add("héllo 👍🏽\n日本\n\nx", []byte{0, 2, 0, 'q', 1, 1, 9, 0, 2, 0, 1, 2, 3, 4, 5})
	f.Add(strings.Repeat("line\n", 700), []byte{1, 0, 255, 0, 2, 10, 3, 1, 5, 200, 2, '\n', 3, 3, 4})
	f.Fuzz(func(t *testing.T, text string, script []byte) {
		if len(text) > 1<<16 || len(script) > 512 {
			return
		}
		d := NewDoc(text)
		ref := strings.ReplaceAll(text, "\r\n", "\n")
		start := ref
		check(t, d.Buffer(), ref)
		next := func() int {
			if len(script) == 0 {
				return 0
			}
			v := int(script[0])
			script = script[1:]
			return v
		}
		pos := func(v int) Pos {
			b := d.Buffer()
			l := v % b.LineCount()
			s := b.Line(l)
			return b.Clamp(Pos{l, next() % (len(s) + 1)})
		}
		inserts := []string{"", "x", "\n", "é", "👍🏽", "a\nb", "\t", "́", "\xff", "\n\n", "\xa5", "\xe6"}
		for len(script) > 0 {
			switch op := next() % 6; op {
			case 0, 1, 2: // one edit, or one per cursor
				n := 1 + next()%3
				var edits []Edit
				for i := 0; i < n; i++ {
					a, b := pos(next()), pos(next())
					if b.Less(a) {
						a, b = b, a
					}
					edits = append(edits, Edit{a, b, inserts[next()%len(inserts)]})
				}
				kind := EditKind(op)
				bf := d.Buffer()
				refOffsets := make([][2]int, len(edits))
				for i, e := range edits {
					refOffsets[i] = [2]int{byteOffset(ref, e.From), byteOffset(ref, e.To)}
				}
				_, err := d.Apply(edits, kind)
				if err != nil {
					check(t, bf, ref) // unchanged
					continue
				}
				// Apply to the reference from the last edit to the first;
				// equal starts keep their given order.
				order := make([]int, len(edits))
				for i := range order {
					order[i] = i
				}
				for i := 1; i < len(order); i++ {
					for j := i; j > 0 && edits[order[j]].From.Less(edits[order[j-1]].From); j-- {
						order[j], order[j-1] = order[j-1], order[j]
					}
				}
				for k := len(order) - 1; k >= 0; k-- {
					i := order[k]
					ref = ref[:refOffsets[i][0]] + edits[i].Text + ref[refOffsets[i][1]:]
				}
			case 3:
				d.Undo()
				ref = d.Buffer().Text()
			case 4:
				d.Redo()
				ref = d.Buffer().Text()
			case 5:
				d.SetCursors([]Cursor{Caret(pos(next())), {Anchor: pos(next()), Head: pos(next())}}, next())
			}
			check(t, d.Buffer(), ref)
			for _, c := range d.Cursors() {
				if !d.Buffer().Valid(c.Anchor) || !d.Buffer().Valid(c.Head) {
					t.Fatalf("invalid cursor %v", c)
				}
			}
		}
		for d.CanRedo() {
			d.Redo()
		}
		end := d.Buffer().Text()
		for d.CanUndo() {
			d.Undo()
		}
		check(t, d.Buffer(), start)
		for d.CanRedo() {
			d.Redo()
		}
		check(t, d.Buffer(), end)
	})
}

func byteOffset(s string, p Pos) int {
	o := 0
	for l := 0; l < p.Line; l++ {
		o += strings.IndexByte(s[o:], '\n') + 1
	}
	return o + p.Col
}
