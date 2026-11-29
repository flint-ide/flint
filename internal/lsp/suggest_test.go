package lsp

import (
	"strings"
	"testing"
)

func TestSuggestExtension(t *testing.T) {
	cpp := ExtensionOffer{ID: "flint.cpp", Name: "C and C++", Extensions: []string{".c", ".h", ".cpp"}, Filenames: []string{}}
	ruby := ExtensionOffer{ID: "flint.ruby", Name: "Ruby", Extensions: []string{".rb"}, Filenames: []string{"Gemfile", "Rakefile"}}
	rake := ExtensionOffer{ID: "other.rake", Name: "Rake", Extensions: []string{".rake", ".rb"}}
	offers := []ExtensionOffer{cpp, ruby, rake}

	tests := []struct {
		name      string
		path      string
		offers    []ExtensionOffer
		custom    []CustomLanguage
		installed []ExtensionLanguage
		want      string // the offered extension id, "" none
	}{
		{"file extension", "/p/main.c", offers, nil, nil, "flint.cpp"},
		{"upper-case file extension", "/p/MAIN.CPP", offers, nil, nil, "flint.cpp"},
		{"exact file name", "/p/Gemfile", offers, nil, nil, "flint.ruby"},
		{"exact file name in a folder", "/work/app/Rakefile", offers, nil, nil, "flint.ruby"},
		{"file names are exact", "/p/gemfile", offers, nil, nil, ""},
		{"first offer wins an extension", "/p/a.rb", offers, nil, nil, "flint.ruby"},
		{"file name beats an extension", "/p/Gemfile.rb", []ExtensionOffer{{ID: "x", Name: "X", Extensions: []string{".rb"}}, {ID: "y", Name: "Y", Filenames: []string{"Gemfile.rb"}}}, nil, nil, "y"},
		{"no offer for the type", "/p/a.zzz", offers, nil, nil, ""},
		{"no extension", "/p/LICENSE", offers, nil, nil, ""},
		{"a dot file has no extension", "/p/.c", offers, nil, nil, ""},
		{"no cache, no offers", "/p/main.c", nil, nil, nil, ""},
		{"built-in language wins", "/p/main.go", []ExtensionOffer{{ID: "x.go", Name: "Go", Extensions: []string{".go"}}}, nil, nil, ""},
		{"built-in rust wins", "/p/a.RS", []ExtensionOffer{{ID: "x.rust", Name: "Rust", Extensions: []string{".rs"}}}, nil, nil, ""},
		{
			"custom language wins", "/p/main.c", offers,
			[]CustomLanguage{{Language: "mine", Extensions: []string{".c"}, Command: []string{"/opt/ls"}}}, nil, "",
		},
		{
			"custom file name wins", "/p/Gemfile", offers,
			[]CustomLanguage{{Language: "mine", Filenames: []string{"Gemfile"}, Command: []string{"/opt/ls"}}}, nil, "",
		},
		{
			"installed extension language wins", "/p/main.c", offers, nil,
			[]ExtensionLanguage{{Language: "c", Extensions: []string{".c"}, Candidates: [][]string{{"clangd"}}, Source: "flint.cpp"}}, "",
		},
		{
			"installed language without a server still wins", "/p/main.c", offers, nil,
			[]ExtensionLanguage{{Language: "c", Extensions: []string{".c"}, Source: "me.c"}}, "",
		},
		{"another installed language leaves it", "/p/main.c", offers, nil, []ExtensionLanguage{{Language: "elixir", Extensions: []string{".ex"}}}, "flint.cpp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCustom(t, tt.custom...)
			setLanguages(t, tt.installed...)
			got, ok := SuggestExtension(tt.path, tt.offers)
			if ok != (tt.want != "") || got.ID != tt.want {
				t.Errorf("SuggestExtension(%s) = %q, %v; want %q", tt.path, got.ID, ok, tt.want)
			}
		})
	}
}

func TestOfferMessage(t *testing.T) {
	got := OfferMessage(ExtensionOffer{ID: "flint.cpp", Name: "C and C++"})
	if want := "Install the C and C++ extension (flint.cpp) for completion and go to definition"; got != want {
		t.Errorf("OfferMessage() = %q, want %q", got, want)
	}
}

func TestNoServerStatusUsesTheOfferSource(t *testing.T) {
	cpp := ExtensionOffer{ID: "flint.cpp", Name: "C and C++", Extensions: []string{".c"}}
	t.Cleanup(func() { SetOfferSource(nil) })

	// No cached catalog: the generic message names both ways forward.
	SetOfferSource(nil)
	st := Explain("/p/main.c")
	if st.State != StateUnavailable || st.Extension != "" || st.ExtensionName != "" {
		t.Errorf("without a source: %+v", st)
	}
	for _, want := range []string{"Install an extension that adds one", "Settings ▸ Language Servers ▸ Custom language servers"} {
		if !strings.Contains(st.Message, want) {
			t.Errorf("generic message %q lacks %q", st.Message, want)
		}
	}
	SetOfferSource(func() []ExtensionOffer { return nil })
	if got := Explain("/p/main.c"); got != st {
		t.Errorf("an empty cache: %+v, want the generic status %+v", got, st)
	}

	// A cached catalog that lists the type: the message offers the extension.
	SetOfferSource(func() []ExtensionOffer { return []ExtensionOffer{cpp} })
	got := Explain("/p/main.c")
	want := Status{State: StateUnavailable, Extension: "flint.cpp", ExtensionName: "C and C++",
		Message: "Install the C and C++ extension (flint.cpp) for completion and go to definition"}
	if got != want {
		t.Errorf("Explain = %+v, want %+v", got, want)
	}
	if other := Explain("/p/notes.txt"); other.Extension != "" || other.Message != genericNoServer {
		t.Errorf("a type the catalog doesn't list: %+v", other)
	}

	// A file that has a language server needs no explanation, and Open
	// gives the same answer as Explain for one that has none.
	if zero := Explain("/p/main.go"); zero != (Status{}) {
		t.Errorf("Explain(go) = %+v", zero)
	}
	if opened := NewManager().Open("/p", "/p/main.c", ""); opened != want {
		t.Errorf("Open = %+v, want %+v", opened, want)
	}
}
