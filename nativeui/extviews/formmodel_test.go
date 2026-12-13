package extviews

import (
	"strings"
	"testing"

	"flint/internal/extensions/manifest"
)

func field(t *testing.T, id, schema string, mod func(*FormField)) FormField {
	t.Helper()
	p, err := manifest.ParseProperty(id, []byte(schema))
	if err != nil {
		t.Fatal(err)
	}
	f := FormField{Property: p, Value: p.Default}
	if mod != nil {
		mod(&f)
	}
	return f
}

func TestInitialDrafts(t *testing.T) {
	v := docForm(t)
	d := initialDrafts(v.Form.Fields)
	if d[0].Text != "" || !d[1].On || d[2].Text != "normal" || d[3].Text != "" {
		t.Errorf("drafts = %+v", d)
	}
	// A secret never shows a value, even one the field carries.
	f := field(t, "s", `{"type":"string"}`, func(f *FormField) { f.Secret, f.Value = true, "leaked" })
	if d := initialDrafts([]FormField{f}); d[0].Text != "" {
		t.Errorf("secret draft = %+v", d[0])
	}
	// A value the rules refuse is replaced by the default.
	g := field(t, "n", `{"type":"integer","default":5,"minimum":1,"maximum":10}`, func(f *FormField) { f.Value = 99.0 })
	if d := initialDrafts([]FormField{g}); d[0].Text != "5" {
		t.Errorf("refused value: %+v", d[0])
	}
}

func TestValidateDocForm(t *testing.T) {
	v := docForm(t)
	drafts := initialDrafts(v.Form.Fields)
	bad := validateForm(v.Form.Fields, drafts)
	if len(bad) != 1 || bad["comment"] != "is required" {
		t.Fatalf("an empty required comment must fail, and nothing else: %v", bad)
	}
	drafts[0].Text = "Fixed in 1.4."
	if bad := validateForm(v.Form.Fields, drafts); len(bad) != 0 {
		t.Fatalf("valid form refused: %v", bad)
	}
	got := submitValues(v.Form.Fields, drafts)
	if got["comment"] != "Fixed in 1.4." || got["notify"] != true || got["priority"] != "normal" || got["token"] != "" || len(got) != 4 {
		t.Errorf("values = %#v", got)
	}
	drafts[0].Text = strings.Repeat("x", 4001)
	if why := validateForm(v.Form.Fields, drafts)["comment"]; !strings.Contains(why, "at most 4000") {
		t.Errorf("maxLength: %q", why)
	}
}

// Ported from the spike's TestFormValidation: required, minimum, maximum,
// pattern, host name and list checks.
func TestFieldRules(t *testing.T) {
	cases := []struct {
		name   string
		schema string
		mod    func(*FormField)
		d      draft
		want   string // "" or a part of the reason
	}{
		{"required text", `{"type":"string"}`, func(f *FormField) { f.Required = true }, draft{}, "is required"},
		{"optional text", `{"type":"string"}`, nil, draft{}, ""},
		{"integer ok", `{"type":"integer","minimum":1,"maximum":10}`, nil, draft{Text: " 5 "}, ""},
		{"integer below minimum", `{"type":"integer","minimum":1,"maximum":10}`, nil, draft{Text: "0"}, "between 1 and 10"},
		{"integer above maximum", `{"type":"integer","minimum":1,"maximum":10}`, nil, draft{Text: "22"}, "between 1 and 10"},
		{"integer fraction", `{"type":"integer"}`, nil, draft{Text: "2.5"}, "whole number"},
		{"not a number", `{"type":"number"}`, nil, draft{Text: "abc"}, "must be a number"},
		{"empty number", `{"type":"number"}`, nil, draft{Text: ""}, "must be a number"},
		{"pattern fails", `{"type":"string","pattern":"[a-z]+"}`, nil, draft{Text: "ABC"}, "must match [a-z]+"},
		{"pattern is anchored", `{"type":"string","pattern":"[a-z]+"}`, nil, draft{Text: "abc1"}, "must match"},
		{"pattern ok", `{"type":"string","pattern":"[a-z]+"}`, nil, draft{Text: "abc"}, ""},
		{"bad host name", `{"type":"string","format":"hostname"}`, nil, draft{Text: "bad_host!"}, "host name"},
		{"host name ok", `{"type":"string","format":"hostname"}`, nil, draft{Text: "example.org"}, ""},
		{"uri ok", `{"type":"string","format":"uri"}`, nil, draft{Text: "https://example.org/x"}, ""},
		{"uri refused", `{"type":"string","format":"uri"}`, nil, draft{Text: "ftp://example.org"}, "http or https"},
		{"enum", `{"type":"string","enum":["a","b"]}`, nil, draft{Text: "c"}, "must be one of"},
		{"list item pattern", `{"type":"array","items":{"type":"string"},"pattern":"[a-z-]+"}`, nil, draft{Text: "ok\nBad"}, `"Bad"`},
		{"list blank lines dropped", `{"type":"array","items":{"type":"string"},"pattern":"[a-z-]+"}`, nil, draft{Text: "ok\n\n  good-one  \n"}, ""},
		{"required list", `{"type":"array","items":{"type":"string"}}`, func(f *FormField) { f.Required = true }, draft{Text: "\n \n"}, "is required"},
		{"boolean", `{"type":"boolean"}`, nil, draft{On: true}, ""},
	}
	for _, c := range cases {
		f := field(t, "x", c.schema, c.mod)
		got := fieldError(f, valueOf(f, c.d))
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: reason = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestValueOfTypes(t *testing.T) {
	num := field(t, "n", `{"type":"integer"}`, nil)
	if v := valueOf(num, draft{Text: "5"}); v != 5.0 {
		t.Errorf("number = %#v", v)
	}
	if v := valueOf(num, draft{Text: "NaN"}); v != "NaN" {
		t.Errorf("a non-number stays text so that the check refuses it: %#v", v)
	}
	list := field(t, "l", `{"type":"array","items":{"type":"string"}}`, nil)
	v, _ := valueOf(list, draft{Text: "a\n\n b "}).([]any)
	if len(v) != 2 || v[0] != "a" || v[1] != "b" {
		t.Errorf("list = %#v", v)
	}
}

func TestCapital(t *testing.T) {
	if capital("is required") != "Is required" || capital("") != "" || capital("éa") != "Éa" {
		t.Error("capital")
	}
}
