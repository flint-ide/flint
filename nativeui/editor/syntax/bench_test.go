package syntax

import (
	"strings"
	"testing"

	"flint/nativeui/editor/buffer"
)

// bigSource repeats a language's sample until it has about n lines.
func bigSource(lang string, n int) string {
	s := samples[lang]
	per := strings.Count(s, "\n")
	return strings.Repeat(s, n/per+1)
}

// BenchmarkTokenize tokenizes a 50,000-line file of each language line by
// line (the per-line cost the editor pays), reporting lines per second.
func BenchmarkTokenize(b *testing.B) {
	for _, lang := range allLangs {
		b.Run(lang, func(b *testing.B) {
			src := bigSource(lang, 50000)
			lines := strings.Split(src, "\n")
			tok := TokenizerFor(lang)
			var spans []Span
			b.SetBytes(int64(len(src)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				st := State(0)
				for _, ln := range lines {
					spans, st = tok.TokenizeLine(ln, st, spans[:0])
				}
			}
			b.ReportMetric(float64(len(lines))*float64(b.N)/b.Elapsed().Seconds(), "lines/s")
		})
	}
}

// BenchmarkHighlightAll runs the incremental highlighter over a whole
// 50,000-line document (Reset, then Update to the end), as when a file opens.
func BenchmarkHighlightAll(b *testing.B) {
	for _, lang := range allLangs {
		b.Run(lang, func(b *testing.B) {
			buf := buffer.New(bigSource(lang, 50000))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				h := NewIncremental(TokenizerFor(lang))
				h.Reset(buf)
				h.Update(buf.LineCount())
			}
		})
	}
}
