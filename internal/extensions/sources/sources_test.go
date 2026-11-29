package sources

import (
	"crypto/ed25519"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

var testKey = base64.StdEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))

func TestCheck(t *testing.T) {
	long := strings.Repeat("a", 40)
	cases := map[string]struct {
		s    Source
		want string // substring of the error, "" for valid
	}{
		"repo":            {Source{Repo: "acme/flint-extensions"}, ""},
		"repo .git":       {Source{Repo: "acme/ext.git"}, ""},
		"repo dots":       {Source{Repo: "Acme-1/a.b_c-d"}, ""},
		"index":           {Source{Index: "https://ext.acme.dev/v3/index.json", PublicKey: testKey, Name: "Acme"}, ""},
		"empty":           {Source{}, "exactly one"},
		"both":            {Source{Repo: "a/b", Index: "https://x.dev/i.json", PublicKey: testKey}, "exactly one"},
		"repo url":        {Source{Repo: "https://github.com/acme/x"}, "owner/repo"},
		"repo ssh":        {Source{Repo: "git@github.com:acme/x"}, "not a GitHub"},
		"repo path":       {Source{Repo: "acme/x/y"}, "owner/repo"},
		"repo no slash":   {Source{Repo: "acme"}, "owner/repo"},
		"owner dash lead": {Source{Repo: "-acme/x"}, "not a GitHub"},
		"owner dash end":  {Source{Repo: "acme-/x"}, "not a GitHub"},
		"owner double":    {Source{Repo: "ac--me/x"}, "not a GitHub"},
		"owner long":      {Source{Repo: long + "/x"}, "not a GitHub"},
		"owner space":     {Source{Repo: "ac me/x"}, "not a GitHub"},
		"repo dotdot":     {Source{Repo: "acme/.."}, "not a GitHub"},
		"repo dot":        {Source{Repo: "acme/."}, "not a GitHub"},
		"repo space":      {Source{Repo: "acme/a b"}, "not a GitHub"},
		"repo long":       {Source{Repo: "acme/" + strings.Repeat("r", 101)}, "not a GitHub"},
		"repo with key":   {Source{Repo: "acme/x", PublicKey: testKey}, "publicKey"},
		"http":            {Source{Index: "http://x.dev/i.json", PublicKey: testKey}, "https://"},
		"http loopback":   {Source{Index: "http://127.0.0.1/i.json", PublicKey: testKey}, "https://"},
		"file":            {Source{Index: "file:///etc/passwd", PublicKey: testKey}, "https://"},
		"ftp":             {Source{Index: "ftp://x.dev/i.json", PublicKey: testKey}, "https://"},
		"user info":       {Source{Index: "https://u:p@x.dev/i.json", PublicKey: testKey}, "user name"},
		"user only":       {Source{Index: "https://tok@x.dev/i.json", PublicKey: testKey}, "user name"},
		"query":           {Source{Index: "https://x.dev/i.json?token=1", PublicKey: testKey}, "query"},
		"empty query":     {Source{Index: "https://x.dev/i.json?", PublicKey: testKey}, "query"},
		"fragment":        {Source{Index: "https://x.dev/i.json#a", PublicKey: testKey}, "fragment"},
		"no host":         {Source{Index: "https:///i.json", PublicKey: testKey}, "host"},
		"long address":    {Source{Index: "https://x.dev/" + strings.Repeat("a", 2100), PublicKey: testKey}, "longer"},
		"space":           {Source{Index: "https://x.dev/a b", PublicKey: testKey}, "characters"},
		"no key":          {Source{Index: "https://x.dev/i.json"}, "publicKey"},
		"bad key":         {Source{Index: "https://x.dev/i.json", PublicKey: "abc"}, "publicKey"},
		"name control":    {Source{Repo: "a/b", Name: "x\ny"}, "control"},
		"name long":       {Source{Repo: "a/b", Name: strings.Repeat("n", 61)}, "longer"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := c.s.Check()
			switch {
			case c.want == "" && err != nil:
				t.Errorf("Check() = %v, want valid", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("Check() = %v, want error containing %q", err, c.want)
			}
		})
	}
}

func TestIdentity(t *testing.T) {
	cases := map[string]struct {
		s                       Source
		id, trust, label, where string
	}{
		"repo":    {Source{Repo: "Acme/Flint.git"}, "repo:acme/flint", "repo:acme/flint", "Acme/Flint", "github.com/Acme/Flint"},
		"named":   {Source{Repo: "acme/x", Name: " Acme "}, "repo:acme/x", "repo:acme/x", "Acme", "github.com/acme/x"},
		"index":   {Source{Index: "HTTPS://Ext.Acme.dev/v3/index.json", PublicKey: testKey}, "index:https://ext.acme.dev/v3/index.json", "index:https://ext.acme.dev/v3/index.json\n" + testKey, "ext.acme.dev", "ext.acme.dev/v3/index.json"},
		"invalid": {Source{Repo: "x"}, "", "", "x", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := c.s.ID(); got != c.id {
				t.Errorf("ID = %q, want %q", got, c.id)
			}
			if got := c.s.TrustKey(); got != c.trust {
				t.Errorf("TrustKey = %q, want %q", got, c.trust)
			}
			if got := c.s.Where(); got != c.where {
				t.Errorf("Where = %q, want %q", got, c.where)
			}
			if name != "invalid" && c.s.Label() != c.label {
				t.Errorf("Label = %q, want %q", c.s.Label(), c.label)
			}
		})
	}
	if got := (Source{Repo: "Acme/X.git"}).CloneURL(); got != "https://github.com/Acme/X.git" {
		t.Errorf("CloneURL = %q", got)
	}
	if got := (Source{Index: "https://x.dev/i.json"}).CloneURL(); got != "" {
		t.Errorf("CloneURL of an index = %q", got)
	}
}

func TestRepoID(t *testing.T) {
	cases := map[string]string{
		"https://github.com/flint-ide/extensions.git": DefaultRepo,
		"https://github.com/Flint-IDE/extensions":     DefaultRepo,
		"https://gitlab.com/flint-ide/extensions.git": "",
		"/tmp/local-repo":          "",
		"https://github.com/a/b/c": "",
	}
	for in, want := range cases {
		if got, _ := RepoID(in); got != want {
			t.Errorf("RepoID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCheckList(t *testing.T) {
	a := Source{Repo: "acme/x"}
	idx := Source{Index: "https://x.dev/i.json", PublicKey: testKey}
	defaults := []string{DefaultRepo, "index:https://def.dev/index.json"}
	many := make([]Source, 21)
	for i := range many {
		many[i] = Source{Repo: "acme/r" + string(rune('a'+i))}
	}
	cases := map[string]struct {
		list []Source
		want string
	}{
		"empty":             {nil, ""},
		"two":               {[]Source{a, idx}, ""},
		"bad entry":         {[]Source{a, {Repo: "x"}}, "sources[1]"},
		"duplicate":         {[]Source{a, {Repo: "ACME/x.git"}}, "sources[1]: the same source as entry 0"},
		"default repo":      {[]Source{{Repo: "flint-ide/extensions"}}, "Flint's own"},
		"default repo case": {[]Source{{Repo: "Flint-IDE/Extensions.git"}}, "Flint's own"},
		"default index":     {[]Source{{Index: "https://DEF.dev/index.json", PublicKey: testKey}}, "Flint's own"},
		"too many":          {many, "at most 20"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			err := Check(c.list, defaults)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("Check = %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("Check = %v, want %q", err, c.want)
			}
		})
	}
	got := Normalize([]Source{a, {Repo: "x"}, {Repo: "acme/x.git", Name: "dup"}, {Repo: "flint-ide/extensions"}, {Repo: "b/c", Name: " B "}}, defaults)
	if len(got) != 2 || got[0].Repo != "acme/x" || got[1].Name != "B" {
		t.Errorf("Normalize = %+v", got)
	}
}

func TestMerge(t *testing.T) {
	defaults := map[string]bool{"flint.docker": true, "acme.jira": true}
	offer := func(src, id string) Offer {
		return Offer{Source: src, Label: strings.ToUpper(src), ID: id, Version: "1"}
	}
	cases := map[string]struct {
		defaults map[string]bool
		offers   []Offer
		refused  []string // substring per offer, "" when installable
	}{
		"no conflict":    {defaults, []Offer{offer("a", "x.one"), offer("b", "y.two")}, []string{"", ""}},
		"reserved":       {nil, []Offer{offer("a", "flint.git")}, []string{"reserved"}},
		"default id":     {defaults, []Offer{offer("a", "acme.jira")}, []string{"also in Flint's catalog"}},
		"offline":        {nil, []Offer{offer("a", "acme.jira")}, []string{""}},
		"first wins":     {defaults, []Offer{offer("b", "x.one"), offer("a", "x.one")}, []string{"also offered by A, listed above", ""}},
		"first wins rev": {defaults, []Offer{offer("a", "x.one"), offer("b", "x.one")}, []string{"", "also offered by A, listed above"}},
		"same source":    {defaults, []Offer{offer("a", "x.one"), offer("a", "x.one")}, []string{"", ""}},
		"three":          {defaults, []Offer{offer("c", "x.one"), offer("b", "x.one"), offer("a", "x.one")}, []string{"A", "A", ""}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := Merge(c.defaults, c.offers, []string{"a", "b", "c"})
			if len(got) != len(c.offers) {
				t.Fatalf("len = %d", len(got))
			}
			for i, v := range got {
				w := c.refused[i]
				if (w == "") != (v.Refused == "") || !strings.Contains(v.Refused, w) {
					t.Errorf("offer %d refused = %q, want %q", i, v.Refused, w)
				}
			}
		})
	}
}

func TestTrust(t *testing.T) {
	now := time.Now()
	a := Source{Repo: "acme/x"}
	idx := Source{Index: "https://x.dev/i.json", PublicKey: testKey}
	rekeyed := idx
	rekeyed.PublicKey = base64.StdEncoding.EncodeToString(append(make([]byte, 31), 1))
	tr := Trust{a.TrustKey(): now, idx.TrustKey(): now}
	cases := []struct {
		name string
		s    Source
		want bool
	}{
		{"trusted repo", a, true},
		{"trusted index", idx, true},
		{"changed key", rekeyed, false},
		{"unknown", Source{Repo: "other/x"}, false},
		{"case", Source{Repo: "ACME/x.git"}, true},
	}
	for _, c := range cases {
		if got := tr.Has(c.s); got != c.want {
			t.Errorf("%s: Has = %v, want %v", c.name, got, c.want)
		}
	}
	pruned := tr.Prune([]Source{idx, {Repo: "new/one"}})
	if len(pruned) != 1 || !pruned.Has(idx) || pruned.Has(a) {
		t.Errorf("Prune = %v", pruned)
	}
}
