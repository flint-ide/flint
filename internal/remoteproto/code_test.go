package remoteproto

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCodeMethodsInHello(t *testing.T) {
	for _, tc := range []struct {
		name            string
		methods         []string
		languages, debg bool
	}{
		{"none", nil, false, false},
		{"files only", Methods, false, false},
		{"languages", append(append([]string{}, Methods...), LSPMethods...), true, false},
		{"debug", append(append([]string{}, Methods...), DebugMethods...), false, true},
		{"all", append(append([]string{}, Methods...), CodeMethods...), true, true},
		{"partial languages", LSPMethods[:len(LSPMethods)-1], false, false},
		{"partial debug", DebugMethods[1:], false, false},
	} {
		h := HelloResult{Methods: tc.methods}
		if h.HasLanguages() != tc.languages || h.HasDebug() != tc.debg {
			t.Errorf("%s: HasLanguages = %v, HasDebug = %v", tc.name, h.HasLanguages(), h.HasDebug())
		}
	}
	if h := (HelloResult{Protocol: Protocol, Folders: []Folder{{Path: "/p"}}, Methods: append(append([]string{}, Methods...), CodeMethods...)}); h.Check() != nil {
		t.Errorf("a hello with every method: %v", h.Check())
	}
	for _, m := range CodeMethods {
		if !IsCodeMethod(m) {
			t.Errorf("%s is not a code method", m)
		}
	}
	if IsCodeMethod("lsp.rename") || IsCodeMethod(MethodRead) {
		t.Error("IsCodeMethod accepts what it should not")
	}
}

func rng(sl, sc, el, ec int) LSPRange {
	return LSPRange{Start: LSPPosition{sl, sc}, End: LSPPosition{el, ec}}
}

func TestCodeDecodersRefuse(t *testing.T) {
	bigText := strings.Repeat("x", MaxCodeText+10)
	for _, tc := range []struct {
		name  string
		check func() error
		ok    bool
	}{
		{"location ok", func() error {
			l := LocationsResult{Locations: []Location{{Path: "a/b.go", Range: rng(1, 0, 1, 4)}}}
			return l.Check()
		}, true},
		{"location with ..", func() error { l := LocationsResult{Locations: []Location{{Path: "../b.go"}}}; return l.Check() }, false},
		{"location in .git", func() error { l := LocationsResult{Locations: []Location{{Path: ".git/config"}}}; return l.Check() }, false},
		{"location with a control character", func() error { l := LocationsResult{Locations: []Location{{Path: "a\x07b"}}}; return l.Check() }, false},
		{"location with no path", func() error { l := LocationsResult{Locations: []Location{{}}}; return l.Check() }, false},
		{"location absolute", func() error { l := LocationsResult{Locations: []Location{{Path: "/etc/passwd"}}}; return l.Check() }, false},
		{"location with a reversed range", func() error {
			l := LocationsResult{Locations: []Location{{Path: "a", Range: rng(2, 0, 1, 0)}}}
			return l.Check()
		}, false},
		{"location with a negative range", func() error {
			l := LocationsResult{Locations: []Location{{Path: "a", Range: rng(-1, 0, 1, 0)}}}
			return l.Check()
		}, false},
		{"negative outside", func() error { l := LocationsResult{Outside: -1}; return l.Check() }, false},
		{"diagnostic ok", func() error {
			n := DiagnosticsNotice{Path: "a", Diagnostics: []Diagnostic{{Range: rng(0, 0, 0, 1), Severity: 2, Message: "m"}}}
			return n.Check()
		}, true},
		{"diagnostic with an unknown severity", func() error {
			n := DiagnosticsNotice{Path: "a", Diagnostics: []Diagnostic{{Severity: 5}}}
			return n.Check()
		}, false},
		{"diagnostic with severity 0", func() error { n := DiagnosticsNotice{Path: "a", Diagnostics: []Diagnostic{{}}}; return n.Check() }, false},
		{"diagnostics of a bad path", func() error { n := DiagnosticsNotice{Path: "../a"}; return n.Check() }, false},
		{"status with an unknown state", func() error { n := StatusNotice{Language: "go", State: "exploding"}; return n.Check() }, false},
		{"status ok", func() error {
			n := StatusNotice{Language: "go", State: StateRestricted, Message: "m"}
			return n.Check()
		}, true},
		{"frame outside int32", func() error { r := StackResult{Frames: []Frame{{ID: 1 << 33}}}; return r.Check() }, false},
		{"frame with a bad path", func() error { r := StackResult{Frames: []Frame{{ID: 1, Path: "../x"}}}; return r.Check() }, false},
		{"frame without a path", func() error { r := StackResult{Frames: []Frame{{ID: 1, Name: "runtime"}}}; return r.Check() }, true},
		{"too many frames", func() error { r := StackResult{Frames: make([]Frame, MaxFrames+1)}; return r.Check() }, false},
		{"negative scope ref", func() error { r := ScopesResult{Scopes: []Scope{{Ref: -1}}}; return r.Check() }, false},
		{"variable ref outside int32", func() error { r := VariablesResult{Variables: []Variable{{Ref: 1 << 40}}}; return r.Check() }, false},
		{"edit with a reversed range", func() error { r := FormatResult{Edits: []TextEdit{{Range: rng(1, 5, 1, 2)}}}; return r.Check() }, false},
		{"too many edits", func() error { r := FormatResult{Edits: make([]TextEdit, MaxEdits+1)}; return r.Check() }, false},
		{"edits of too many bytes", func() error {
			r := FormatResult{Edits: []TextEdit{{NewText: strings.Repeat("x", MaxEdit)}, {NewText: "y"}}}
			return r.Check()
		}, false},
		{"completion with a bad edit", func() error {
			r := CompletionResult{Items: []CompletionItem{{Label: "x", Edit: &TextEdit{Range: rng(2, 0, 1, 0)}}}}
			return r.Check()
		}, false},
		{"run configuration with an unknown adapter", func() error {
			r := RunConfigsResult{Configs: []RunConfig{{ID: "a", Debug: "gdb"}}}
			return r.Check()
		}, false},
		{"run configuration ok", func() error {
			r := RunConfigsResult{Configs: []RunConfig{{ID: "a", Debug: AdapterDelve}}}
			return r.Check()
		}, true},
		{"start with a bad session id", func() error { return DebugStartParams{Session: "../x", Config: "c"}.Check() }, false},
		{"start with a breakpoint path outside", func() error {
			return DebugStartParams{Session: "s1", Config: "c", Breakpoints: map[string][]BreakpointLine{"../x": {{Line: 1}}}}.Check()
		}, false},
		{"start with breakpoint line 0", func() error {
			return DebugStartParams{Session: "s1", Config: "c", Breakpoints: map[string][]BreakpointLine{"a.py": {{Line: 0}}}}.Check()
		}, false},
		{"start ok", func() error {
			return DebugStartParams{Session: "s1", Config: "c", Breakpoints: map[string][]BreakpointLine{"a.py": {{Line: 3}}}}.Check()
		}, true},
		{"step with an unknown action", func() error { return StepParams{Session: "s1", Action: "restart"}.Check() }, false},
		{"step ok", func() error { return StepParams{Session: "s1", Action: "stepIn", Thread: 1}.Check() }, true},
		{"expression over the limit", func() error { return EvaluateParams{Session: "s1", Expression: bigText + bigText}.Check() }, false},
		{"position negative", func() error { return DocPos{Path: "a", Line: -1}.Check() }, false},
		{"document with no path", func() error { return DocText{}.Check() }, false},
		{"document too large", func() error { return DocText{Path: "a", Text: strings.Repeat("x", MaxEdit+1)}.Check() }, false},
		{"document not UTF-8", func() error { return DocText{Path: "a", Text: "\xff"}.Check() }, false},
	} {
		if err := tc.check(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v, want ok = %v", tc.name, err, tc.ok)
		}
	}
}

func TestCodeDecodersCutWhatIsTooLong(t *testing.T) {
	items := make([]CompletionItem, MaxCompletionItems+5)
	for i := range items {
		items[i] = CompletionItem{Label: strings.Repeat("l", MaxCodeText+9), Documentation: strings.Repeat("d", MaxCodeDoc+9)}
	}
	r := CompletionResult{Items: items}
	if err := r.Check(); err != nil || len(r.Items) != MaxCompletionItems || !r.Incomplete ||
		len(r.Items[0].Label) != MaxCodeText || len(r.Items[0].Documentation) != MaxCodeDoc {
		t.Errorf("completion = %d items, incomplete %v, err %v", len(r.Items), r.Incomplete, err)
	}
	h := HoverResult{Text: strings.Repeat("é", MaxHover)}
	if err := h.Check(); err != nil || len(h.Text) > MaxHover || !strings.HasSuffix(h.Text, "é") {
		t.Errorf("hover = %d bytes, %v", len(h.Text), err)
	}
	locs := LocationsResult{Locations: make([]Location, MaxLocations+1)}
	for i := range locs.Locations {
		locs.Locations[i].Path = "a"
	}
	if err := locs.Check(); err != nil || len(locs.Locations) != MaxLocations || !locs.Truncated {
		t.Errorf("locations = %d, truncated %v, %v", len(locs.Locations), locs.Truncated, err)
	}
	n := DiagnosticsNotice{Path: "a", Diagnostics: make([]Diagnostic, MaxDiagnostics+5)}
	for i := range n.Diagnostics {
		n.Diagnostics[i].Severity = 1
	}
	if err := n.Check(); err != nil || len(n.Diagnostics) != MaxDiagnostics {
		t.Errorf("diagnostics = %d, %v", len(n.Diagnostics), err)
	}
	v := VariablesResult{Variables: make([]Variable, MaxVariables+1)}
	if err := v.Check(); err != nil || len(v.Variables) != MaxVariables || !v.Truncated {
		t.Errorf("variables = %d, truncated %v, %v", len(v.Variables), v.Truncated, err)
	}
	// Control characters are removed from text shown as text, newlines kept.
	st := StatusNotice{Language: "go", State: StateFailed, Message: "a\x1b[31mb\nc"}
	if err := st.Check(); err != nil || st.Message != "a[31mb\nc" {
		t.Errorf("message = %q, %v", st.Message, err)
	}
}

func TestDebugEventClean(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	for _, tc := range []struct {
		name string
		ev   DebugEvent
		want string // the rebuilt body; "-" means refused
	}{
		{"stopped with extra fields", DebugEvent{Session: "s1", Name: "stopped", Body: raw(`{"reason":"breakpoint","threadId":1,"allThreadsStopped":true,"secret":"x","hitBreakpointIds":[1]}`)},
			`{"reason":"breakpoint","threadId":1,"allThreadsStopped":true}`},
		{"output", DebugEvent{Session: "s1", Name: "output", Body: raw(`{"category":"stdout","output":"hi\u001b[0m\n","source":{"path":"/etc/passwd"}}`)},
			`{"category":"stdout","output":"hi[0m\n"}`},
		{"output of an unknown category", DebugEvent{Session: "s1", Name: "output", Body: raw(`{"category":"telemetry","output":"x"}`)}, "-"},
		{"output over a chunk", DebugEvent{Session: "s1", Name: "output", Body: raw(`{"category":"stdout","output":"` + strings.Repeat("x", MaxOutputChunk+1) + `"}`)}, "-"},
		{"terminated", DebugEvent{Session: "s1", Name: "terminated", Body: raw(`{"restart":true}`)}, ""},
		{"exited", DebugEvent{Session: "s1", Name: "exited", Body: raw(`{"exitCode":2,"x":1}`)}, `{"exitCode":2}`},
		{"ended", DebugEvent{Session: "s1", Name: "ended", Body: raw(`{"reason":"r"}`)}, `{"reason":"r"}`},
		{"breakpoint", DebugEvent{Session: "s1", Name: "breakpoint", Body: raw(`{"reason":"changed","breakpoint":{"id":3,"verified":true,"line":9,"source":{"path":"/x"}}}`)},
			`{"reason":"changed","breakpoint":{"id":3,"verified":true,"line":9}}`},
		{"breakpoint with a negative id", DebugEvent{Session: "s1", Name: "breakpoint", Body: raw(`{"breakpoint":{"id":-3}}`)}, "-"},
		{"an unknown event", DebugEvent{Session: "s1", Name: "module", Body: raw(`{}`)}, "-"},
		{"a bad session id", DebugEvent{Session: "../s", Name: "terminated"}, "-"},
		{"a body that is not JSON for its type", DebugEvent{Session: "s1", Name: "stopped", Body: raw(`"x"`)}, "-"},
		{"stopped with a thread outside int32", DebugEvent{Session: "s1", Name: "stopped", Body: raw(`{"threadId":99999999999}`)}, "-"},
	} {
		got, err := tc.ev.Clean()
		if tc.want == "-" {
			if err == nil {
				t.Errorf("%s: accepted: %s", tc.name, got.Body)
			}
			continue
		}
		if err != nil || string(got.Body) != tc.want {
			t.Errorf("%s: body = %s, %v; want %s", tc.name, got.Body, err, tc.want)
		}
	}
}

func TestMethodWait(t *testing.T) {
	if MethodWait(MethodLSPReferences) != ReferencesWait || MethodWait(MethodDapStart) != DebugStartWait || MethodWait(MethodLSPHover) != CodeWait {
		t.Error("MethodWait")
	}
}

// Displayed text and text that reaches the document lose bidi and control
// characters (tab and newline stay).
func TestCodeTextIsCleaned(t *testing.T) {
	const dirty = "a‮b\x1b[31m\x00c\td\ne⁦"
	const clean = "ab[31mc\td\ne"
	c := &CompletionResult{Items: []CompletionItem{{Label: dirty, Detail: dirty, Documentation: dirty, InsertText: dirty, FilterText: dirty, SortText: dirty,
		Edit: &TextEdit{NewText: dirty}}}}
	if err := c.Check(); err != nil {
		t.Fatal(err)
	}
	it := c.Items[0]
	for name, got := range map[string]string{"label": it.Label, "detail": it.Detail, "doc": it.Documentation, "insert": it.InsertText,
		"filter": it.FilterText, "sort": it.SortText, "edit": it.Edit.NewText} {
		if got != clean {
			t.Errorf("%s = %q, want %q", name, got, clean)
		}
	}
	h := &HoverResult{Text: dirty}
	if err := h.Check(); err != nil || h.Text != clean {
		t.Errorf("hover = %q, %v", h.Text, err)
	}
	l := &LocationsResult{Locations: []Location{{Path: "a.go", Preview: dirty}}}
	if err := l.Check(); err != nil || l.Locations[0].Preview != clean {
		t.Errorf("preview = %q, %v", l.Locations[0].Preview, err)
	}
}
