package index

import (
	"strings"
	"testing"

	"flint/internal/extensions/manifest"
)

func TestEntryLanguagesParse(t *testing.T) {
	first := func(doc map[string]any) map[string]any { return doc["extensions"].([]any)[0].(map[string]any) }
	d := validIndex()
	first(d)["languages"] = []any{map[string]any{"id": "c", "extensions": []string{".c", ".h"}, "filenames": []string{"Makefile.c"}}}
	ix, err := Parse(encode(t, d))
	if err != nil {
		t.Fatal(err)
	}
	colors, _ := ix.Find("me.colors")
	if len(colors.Languages) != 1 || colors.Languages[0].ID != "c" || len(colors.Languages[0].Extensions) != 2 || colors.Languages[0].Filenames[0] != "Makefile.c" {
		t.Errorf("languages = %+v", colors.Languages)
	}
	// An index from before the field has none, and still parses.
	if tool, _ := ix.Find("me.tool"); len(tool.Languages) != 0 {
		t.Errorf("an entry without languages: %+v", tool.Languages)
	}
	tooMany := make([]any, maxEntryLanguages+1)
	for i := range tooMany {
		tooMany[i] = map[string]any{"id": "c"}
	}
	for name, languages := range map[string]any{
		"control characters": []any{map[string]any{"id": "c", "extensions": []string{".c\x1b"}}},
		"missing id":         []any{map[string]any{"extensions": []string{".c"}}},
		"too many":           tooMany,
	} {
		d := validIndex()
		first(d)["languages"] = languages
		if _, err := Parse(encode(t, d)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestEntryOfListsLanguagesWithAServer(t *testing.T) {
	m, err := manifest.Parse([]byte(`{"contract":1,"id":"acme.c","name":"C","version":"1.0.0","run":{},
"contributes":{"languages":[
 {"id":"c","label":"C","extensions":[".c",".h"],"server":{"candidates":[["clangd"]]}},
 {"id":"cfg","label":"Cfg","extensions":[".cfg"]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	e := EntryOf(m)
	if len(e.Languages) != 1 || e.Languages[0].ID != "c" || strings.Join(e.Languages[0].Extensions, " ") != ".c .h" {
		t.Errorf("Languages = %+v (only a language with a server is offered)", e.Languages)
	}
}
