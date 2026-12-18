package agenttask

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestSplitExpected(t *testing.T) {
	for in, want := range map[string][]string{
		"":                           nil,
		" , \n":                      nil,
		"src/**":                     {"src/**"},
		"src/**, *.go":               {"src/**", "*.go"},
		"src\r\ndocs/**\n\n  go.mod": {"src", "docs/**", "go.mod"},
		"a,a":                        {"a", "a"}, // CheckExpected drops duplicates
	} {
		if got := SplitExpected(in); !slices.Equal(got, want) {
			t.Errorf("SplitExpected(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckExpected(t *testing.T) {
	many := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("d%d/**", i)
		}
		return out
	}
	for name, tc := range map[string]struct {
		in   []string
		want []string
		err  string
	}{
		"none":                       {nil, nil, ""},
		"only blanks":                {[]string{" ", ""}, nil, ""},
		"trim and dedupe":            {[]string{" src/** ", "src/**", "*.go"}, []string{"src/**", "*.go"}, ""},
		"limit":                      {many(MaxExpected), many(MaxExpected), ""},
		"over the limit":             {many(MaxExpected + 1), nil, "at most"},
		"duplicates are not counted": {append(many(MaxExpected), "d0/**"), many(MaxExpected), ""},
		"absolute":                   {[]string{"/etc"}, nil, "relative"},
		"parent":                     {[]string{"src/../x"}, nil, `".." is not allowed`},
		"class":                      {[]string{"src/[ab]"}, nil, "not allowed"},
		"too long":                   {[]string{strings.Repeat("a", 201)}, nil, "longer than"},
	} {
		got, err := CheckExpected(tc.in)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) || !strings.HasPrefix(err.Error(), "expected paths: ") {
				t.Errorf("%s: err = %v, want %q", name, err, tc.err)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("%s: = %q, %v; want %q", name, got, err, tc.want)
		}
	}
}

// Stored tasks without expected paths load unchanged and write none; with
// them, they survive a round trip.
func TestExpectedPathsJSON(t *testing.T) {
	b, err := json.Marshal(Task{ID: "x"})
	if err != nil || strings.Contains(string(b), "expectedPaths") {
		t.Errorf("no expected paths written as %s (%v)", b, err)
	}
	var old Task
	if err := json.Unmarshal([]byte(`{"id":"x","agent":"claude"}`), &old); err != nil || old.ExpectedPaths != nil {
		t.Errorf("old task: %+v, %v", old, err)
	}
	b, _ = json.Marshal(Task{ID: "x", ExpectedPaths: []string{"src/**", "*.go"}})
	var back Task
	if err := json.Unmarshal(b, &back); err != nil || !slices.Equal(back.ExpectedPaths, []string{"src/**", "*.go"}) {
		t.Errorf("round trip: %s → %+v, %v", b, back, err)
	}
}
