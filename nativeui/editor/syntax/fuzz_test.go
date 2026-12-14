package syntax

import (
	"math/rand"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// checkSpans reports what is wrong with the spans of one line: out of range,
// empty, unsorted, overlapping, an unknown kind, or (for valid UTF-8) a
// boundary inside a character.
func checkSpans(line string, spans []Span) string {
	prev := int32(0)
	valid := utf8.ValidString(line)
	for _, s := range spans {
		switch {
		case s.Start < 0 || int(s.End) > len(line):
			return "out of range"
		case s.Start >= s.End:
			return "empty or reversed span"
		case s.Start < prev:
			return "unsorted or overlapping"
		case s.Kind >= NumKinds:
			return "bad kind"
		case valid && ((int(s.Start) < len(line) && !utf8.RuneStart(line[s.Start])) || (int(s.End) < len(line) && !utf8.RuneStart(line[s.End]))):
			return "boundary inside a character"
		}
		prev = s.End
	}
	return ""
}

// tokenizeAll runs the tokenizer over the lines of src from start state st,
// checking every line's spans.
func tokenizeAll(t testing.TB, tok Tokenizer, src string, st State) State {
	var spans []Span
	for _, ln := range strings.Split(src, "\n") {
		spans, st = tok.TokenizeLine(ln, st, spans[:0])
		if msg := checkSpans(ln, spans); msg != "" {
			t.Fatalf("%T: %s on %q: %v", tok, msg, ln, spans)
		}
	}
	return st
}

// FuzzTokenizers: no tokenizer panics or loops on any text, from any start
// state (an editor may hand over a state from a different edit), and its
// spans are in range, sorted, non-overlapping and on character boundaries.
func FuzzTokenizers(f *testing.F) {
	for i, lang := range allLangs {
		f.Add(uint8(i), samples[lang], uint32(0))
	}
	f.Add(uint8(2), "`${`${", uint32(0x5555))
	f.Add(uint8(7), "a: |\n  x", uint32(0xffffffff))
	f.Add(uint8(9), "<script>", uint32(0xffffff0f))
	f.Add(uint8(0), "é\\é\"\\", uint32(2))
	f.Fuzz(func(t *testing.T, lang uint8, src string, st uint32) {
		tok := TokenizerFor(allLangs[int(lang)%len(allLangs)])
		tokenizeAll(t, tok, src, State(st))
	})
}

// A deterministic run of the same checks on random lines made of the
// characters that matter to the tokenizers, so `go test` (without -fuzz)
// exercises them broadly.
func TestTokenizersRandom(t *testing.T) {
	frags := []string{"/*", "*/", "//", "#", "`", "${", "}", "{", "(", ")", "[", "]", "'", "\"", "\\", "\"\"\"", "'''", "<", ">", "</", "/>", "<!--",
		"-->", "=", ":", "- ", "?", "|", "$$", "$", "&", ";", ",", ".", "0x", "1e5", "1_0", "e", "x", "é", "名", "\t", "  ", " ", "r#\"", "\"#",
		"<<", "EOF", "```", "~~~", "[l](u)", "<script>", "</script>", "<style>", "type", "function", "class", "def", "fn", "SELECT", "@", "!", "-", "+", "*", "%", "\x00", "\xff", "---"}
	rng := rand.New(rand.NewSource(7))
	for _, lang := range allLangs {
		tok := TokenizerFor(lang)
		for n := 0; n < 3000; n++ {
			var sb strings.Builder
			for k := rng.Intn(14); k >= 0; k-- {
				if rng.Intn(4) == 0 {
					sb.WriteString(frags[rng.Intn(len(frags))])
				}
				sb.WriteString(frags[rng.Intn(len(frags))])
			}
			st := State(0)
			if rng.Intn(3) == 0 {
				st = State(rng.Uint32())
			}
			tokenizeAll(t, tok, sb.String(), st)
		}
	}
}

// Truncating every sample at every length (and starting every sample line in
// the state the previous one ended in) never breaks the invariants, and
// documents end in state 0 once their constructs are closed.
func TestSamplesAndPrefixes(t *testing.T) {
	for _, lang := range allLangs {
		tok := TokenizerFor(lang)
		src := samples[lang]
		for n := 0; n <= len(src); n++ {
			tokenizeAll(t, tok, src[:n], 0)
		}
	}
}

// A closed document ends in the start state, except where a construct runs
// to the end of the text by design.
func TestSamplesEndInStartState(t *testing.T) {
	for _, lang := range allLangs {
		if lang == LangProperties || lang == LangHTTP { // a key line; the body phase has no end
			continue
		}
		src := strings.TrimSuffix(samples[lang], "\n")
		if st := tokenizeAll(t, TokenizerFor(lang), src, 0); st != 0 {
			t.Errorf("%s: sample ends in state %#x", lang, st)
		}
	}
}

// Very long lines of one repeated token (a minified file, a data blob) are
// tokenized in roughly linear time: no tokenizer rescans the rest of the
// line for every opening character. The bound is generous (a quadratic
// scan of 50,000 bytes takes seconds).
func TestLongLinesStayFast(t *testing.T) {
	unit := []string{"[", "`", "/", "<", "'", "\"", "(", "{", "\\", "a:", "- ", "<a ", "&a", "$", "1.", "<!--", "e1", "[a](", "x/", "{{", "${"}
	for _, lang := range allLangs {
		tok := TokenizerFor(lang)
		start := time.Now()
		for _, u := range unit {
			tokenizeAll(t, tok, strings.Repeat(u, 50000/len(u)), 0)
		}
		if d := time.Since(start); d > 3*time.Second {
			t.Errorf("%s: %v for %d long lines", lang, d, len(unit))
		}
	}
}
