package testrun

import (
	"testing"

	"flint/internal/shellenv"
)

func TestQuoteAllForShells(t *testing.T) {
	tests := []struct {
		name    string
		kind    shellenv.Kind
		in      []string
		want    string
		wantErr bool
	}{
		{"posix", shellenv.KindPOSIX, []string{"--test-reporter=tap", "a b.test.js"}, "--test-reporter=tap 'a b.test.js'", false},
		{"cmd plain", shellenv.KindCmd, []string{"--test-reporter=tap", `C:\p\a.test.js`}, `"--test-reporter=tap" C:\p\a.test.js`, false},
		{"cmd space", shellenv.KindCmd, []string{`C:\my p\a.test.js`}, `"C:\my p\a.test.js"`, false},
		{"cmd percent is refused", shellenv.KindCmd, []string{"100%.test.js"}, "", true},
		{"cmd quote is refused", shellenv.KindCmd, []string{`a".js`}, "", true},
	}
	for _, tt := range tests {
		got, err := quoteAllFor(tt.kind, tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("%s: quoteAllFor = %q, %v; want %q (error %v)", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}
