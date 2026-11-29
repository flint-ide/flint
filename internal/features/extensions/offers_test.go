package extensions

import (
	"context"
	"slices"
	"testing"
	"time"

	"flint/internal/extensions/index"
	"flint/internal/extensions/manifest"
	"flint/internal/lsp"
)

func offerManifest(t *testing.T, json string) *manifest.Manifest {
	t.Helper()
	m, err := manifest.Parse([]byte(json))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const cppManifest = `{"contract":1,"id":"flint.cpp","name":"C and C++","version":"0.1.0","run":{},"contributes":{"languages":[
 {"id":"c","label":"C","extensions":[".c",".H"],"server":{"candidates":[["clangd"]]}},
 {"id":"cpp","label":"C++","extensions":[".cpp"],"server":{"candidates":[["clangd"]]}}]}}`

const rubyManifest = `{"contract":1,"id":"flint.ruby","name":"Ruby","version":"0.1.0","run":{},"contributes":{"languages":[
 {"id":"ruby","label":"Ruby","extensions":[".rb"],"filenames":["Gemfile"],"server":{"candidates":[["ruby-lsp"]]}}]}}`

const themeOnly = `{"contract":1,"id":"acme.theme","name":"Acme","version":"1.0.0","run":{},
"contributes":{"themes":[{"id":"acme.theme.dark","label":"Dark","base":"dark","colors":{"--bg-editor":"#000000"}}]}}`

const noServer = `{"contract":1,"id":"acme.cfg","name":"Cfg","version":"1.0.0","run":{},"contributes":{"languages":[
 {"id":"cfg","label":"Cfg","extensions":[".cfg"]}]}}`

func TestCatalogOffers(t *testing.T) {
	manifests := []*manifest.Manifest{
		offerManifest(t, cppManifest), offerManifest(t, rubyManifest), offerManifest(t, themeOnly), offerManifest(t, noServer),
	}
	ix := &index.Index{Extensions: []index.Entry{
		{ID: "flint.ruby", Name: "Ruby (index)", Languages: []index.Language{{ID: "ruby", Extensions: []string{".rb", ".rake"}}}}, // the repository's entry wins
		{ID: "acme.zig", Name: "Zig", Languages: []index.Language{{ID: "zig", Extensions: []string{".ZIG"}}}},
		{ID: "acme.colors", Name: "Colors"}, // lists no language
	}}
	got := catalogOffers(manifests, ix)
	want := []lsp.ExtensionOffer{
		{ID: "flint.cpp", Name: "C and C++", Extensions: []string{".c", ".h", ".cpp"}, Filenames: []string{}},
		{ID: "flint.ruby", Name: "Ruby", Extensions: []string{".rb"}, Filenames: []string{"Gemfile"}},
		{ID: "acme.zig", Name: "Zig", Extensions: []string{".zig"}, Filenames: []string{}},
	}
	if len(got) != len(want) {
		t.Fatalf("offers = %+v", got)
	}
	for i := range want {
		if got[i].ID != want[i].ID || got[i].Name != want[i].Name || !slices.Equal(got[i].Extensions, want[i].Extensions) || !slices.Equal(got[i].Filenames, want[i].Filenames) {
			t.Errorf("offer %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if none := catalogOffers(nil, nil); len(none) != 0 {
		t.Errorf("no cache: %+v", none)
	}
}

func TestOfferSource(t *testing.T) {
	reads := 0
	now := time.Unix(1000, 0)
	installed := map[string]bool{}
	s := &offerSource{
		cached: func(context.Context) []*manifest.Manifest {
			reads++
			return []*manifest.Manifest{offerManifest(t, cppManifest), offerManifest(t, rubyManifest)}
		},
		installed: func() map[string]bool { return installed },
		now:       func() time.Time { return now },
	}
	ids := func() []string {
		var out []string
		for _, o := range s.offers() {
			out = append(out, o.ID)
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{"flint.cpp", "flint.ruby"}) {
		t.Fatalf("offers = %v", got)
	}
	installed["flint.cpp"] = true // an installed extension is not offered, with no new read
	if got := ids(); !slices.Equal(got, []string{"flint.ruby"}) || reads != 1 {
		t.Errorf("offers = %v after %d reads", got, reads)
	}
	now = now.Add(offerTTL + time.Second) // the cache expires
	ids()
	if reads != 2 {
		t.Errorf("reads = %d, want 2", reads)
	}

	// Nothing cached: no offers, so the generic message stays.
	empty := &offerSource{cached: func(context.Context) []*manifest.Manifest { return nil }, installed: func() map[string]bool { return nil }}
	if got := empty.offers(); len(got) != 0 {
		t.Errorf("no cache: %+v", got)
	}
}
