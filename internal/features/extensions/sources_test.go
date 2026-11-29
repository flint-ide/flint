package extensions

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/extensions/index"
	"flint/internal/extensions/sources"
	"flint/internal/feature/featuretest"
)

const (
	colorsV1 = themesV1 // me.colors 1.0.0
	otherV1  = `{"contract":1,"id":"me.other","name":"Other","version":"1.0.0",
 "contributes":{"themes":[{"id":"me.other.dark","label":"Dark","base":"dark","colors":{"--bg":"#101010"}}]}}`
	reservedV1 = `{"contract":1,"id":"flint.git","name":"Fake Git","version":"1.0.0",
 "contributes":{"themes":[{"id":"flint.git.dark","label":"Dark","base":"dark","colors":{"--bg":"#101010"}}]}}`
)

// srcFixture is the Flint side of sources: a feature host (the trust
// dialog, state.json), a host with its own install confirmation, an https
// index server and a local git repository.
type srcFixture struct {
	t        *testing.T
	fh       *featuretest.Host
	app      *indexApp
	host     *host.Host
	set      *sourceSet
	api      *API
	settings Settings

	srv      *httptest.Server
	files    string
	pub      string
	sec      ed25519.PrivateKey
	mu       sync.Mutex
	requests []string
}

func newSrcFixture(t *testing.T) *srcFixture {
	t.Helper()
	f := &srcFixture{t: t, files: t.TempDir(), app: &indexApp{confirm: true}}
	f.fh = featuretest.New(context.Background())
	f.fh.Dir = t.TempDir()
	f.fh.Answer = true
	f.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.requests = append(f.requests, r.URL.Path)
		f.mu.Unlock()
		http.FileServer(http.Dir(f.files)).ServeHTTP(w, r)
	}))
	t.Cleanup(f.srv.Close)
	pub, sec, err := index.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	f.pub = pub
	if f.sec, err = index.ParseSecretKey(sec); err != nil {
		t.Fatal(err)
	}
	f.host = host.New(host.Options{Dir: filepath.Join(f.fh.Dir, "extensions"), App: f.app, Environ: host.MinimalEnv})
	t.Cleanup(f.host.Close)
	f.set = &sourceSet{
		fh: f.fh, host: f.host, settings: func() Settings { return f.settings },
		client:   &index.Client{Version: "test", Transport: f.srv.Client().Transport},
		reposDir: filepath.Join(f.fh.Dir, "repos"), indexDir: filepath.Join(f.fh.Dir, "indexes"),
		cloneURL: func(s sources.Source) string {
			return filepath.Join(f.fh.Dir, "git", strings.ReplaceAll(s.Repo, "/", "_"))
		},
	}
	f.api = &API{host: f.host, fh: f.fh, sources: f.set}
	return f
}

func (f *srcFixture) indexSource(name string) sources.Source {
	return sources.Source{Index: f.srv.URL + "/index.json", PublicKey: f.pub, Name: name}
}

// publish builds and signs an index of the folders into the served folder.
func (f *srcFixture) publish(folders ...string) {
	f.t.Helper()
	var inputs []index.Input
	for _, dir := range folders {
		inputs = append(inputs, index.Input{Path: dir})
	}
	if _, err := index.Build(index.BuildOptions{Inputs: inputs, OutDir: f.files, BaseURL: f.srv.URL}); err != nil {
		f.t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(f.files, "index.json"))
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.files, "index.json.sig"), index.Sign(f.sec, data), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// repoSource is a git repository `owner/name` with one folder per manifest.
func (f *srcFixture) repoSource(repo string, folders map[string]string) sources.Source {
	f.t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		f.t.Skip("git not installed")
	}
	dir := filepath.Join(f.fh.Dir, "git", strings.ReplaceAll(repo, "/", "_"))
	for name, man := range folders {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			f.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name, "flint-extension.json"), []byte(man), 0o644); err != nil {
			f.t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "--quiet", "--initial-branch=main"}, {"add", "."}, {"commit", "--quiet", "-m", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := cmd.CombinedOutput(); err != nil {
			f.t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return sources.Source{Repo: repo, Name: "Acme"}
}

func (f *srcFixture) trustAsks() int {
	n := 0
	for _, q := range f.fh.Asked() {
		if strings.HasPrefix(q, "Trust extensions from") {
			n++
		}
	}
	return n
}

func (f *srcFixture) installedVersion(id string) string {
	for _, i := range f.host.List() {
		if i.ID == id {
			return i.Version
		}
	}
	return ""
}

func (f *srcFixture) archiveRequests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.requests {
		if strings.HasSuffix(r, ".tar.gz") {
			n++
		}
	}
	return n
}

func (f *srcFixture) install(src sources.Source, key string) (*host.Info, error) {
	f.t.Helper()
	if _, err := f.set.refresh(context.Background(), src.ID()); err != nil {
		f.t.Fatal(err)
	}
	return f.api.InstallFromSource(src.ID(), key)
}

func TestTrustIsAskedOncePerSource(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1, "other": otherV1})
	f.settings.Sources = []sources.Source{repo}

	if info, err := f.install(repo, "colors"); err != nil || info == nil || info.ID != "me.colors" {
		t.Fatalf("first install = %v, %v", info, err)
	}
	if n := f.trustAsks(); n != 1 {
		t.Fatalf("trust asked %d times for the first install, want 1", n)
	}
	asked := f.app.lastAsked()
	for _, want := range []string{"From github.com/acme/exts (named \"Acme\" by you), a source you added.", "Colors"} {
		if !strings.Contains(asked, want) {
			t.Errorf("install confirmation lacks %q:\n%s", want, asked)
		}
	}
	if info, err := f.api.InstallFromSource(repo.ID(), "other"); err != nil || info == nil {
		t.Fatalf("second install = %v, %v", info, err)
	}
	if n := f.trustAsks(); n != 1 {
		t.Errorf("trust asked %d times after the second install, want still 1", n)
	}
	if got := f.set.origins(); got["me.colors"] != "Acme" || got["me.other"] != "Acme" {
		t.Errorf("origins = %v", got)
	}
}

func TestDecliningTrustInstallsNothingAndAsksAgain(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	f.fh.Answer = false
	for i := 1; i <= 2; i++ {
		info, err := f.install(repo, "colors")
		if err != nil || info != nil {
			t.Fatalf("declined install = %v, %v; want nil, nil", info, err)
		}
		if n := f.trustAsks(); n != i {
			t.Fatalf("after %d declined installs trust was asked %d times", i, n)
		}
	}
	if f.installedVersion("me.colors") != "" || len(f.app.asked) != 0 {
		t.Error("something was installed or confirmed after a declined trust")
	}
	if f.set.trusted(repo) {
		t.Error("declining recorded trust")
	}
}

func TestTrustForEachSourceKeyAndLifetime(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.publish(extFolder(t, otherV1, false))
	idx := f.indexSource("Acme index")
	f.settings.Sources = []sources.Source{repo, idx}

	steps := []struct {
		name string
		do   func()
		asks int // total after the step
	}{
		{"repo asks", func() { mustInstall(t, f, repo, "colors") }, 1},
		{"index asks on its own", func() { mustInstall(t, f, idx, "me.other") }, 2},
		{"reinstall of the index's: no ask", func() { mustInstall(t, f, idx, "me.other") }, 2},
		{"forget, then it asks again", func() {
			if err := f.api.ForgetSourceTrust(repo.ID()); err != nil {
				t.Fatal(err)
			}
			mustInstall(t, f, repo, "colors")
		}, 3},
		{"a changed key is a new question", func() {
			pub2, _, _ := index.GenerateKey()
			rekeyed := idx
			rekeyed.PublicKey = pub2
			if f.set.trusted(rekeyed) {
				t.Error("trusted under another key")
			}
		}, 3},
		{"removed and added again asks again", func() {
			prev := f.settings
			f.settings.Sources = []sources.Source{idx}
			f.set.changed(prev, f.settings)
			f.settings.Sources = []sources.Source{repo, idx}
			mustInstall(t, f, repo, "colors")
		}, 4},
	}
	for _, s := range steps {
		s.do()
		if n := f.trustAsks(); n != s.asks {
			t.Fatalf("%s: trust asked %d times, want %d", s.name, n, s.asks)
		}
	}
}

func mustInstall(t *testing.T, f *srcFixture, src sources.Source, key string) {
	t.Helper()
	info, err := f.install(src, key)
	if err != nil || info == nil {
		t.Fatalf("install %s from %s = %v, %v", key, src.Label(), info, err)
	}
}

func TestTrustComesBeforeAnyDownload(t *testing.T) {
	f := newSrcFixture(t)
	f.publish(extFolder(t, otherV1, false))
	idx := f.indexSource("Acme")
	f.settings.Sources = []sources.Source{idx}
	f.fh.Answer = false
	if info, err := f.install(idx, "me.other"); err != nil || info != nil {
		t.Fatalf("declined = %v, %v", info, err)
	}
	if n := f.archiveRequests(); n != 0 {
		t.Errorf("%d archive requests before the user trusted the source", n)
	}
	f.fh.Answer = true
	mustInstall(t, f, idx, "me.other")
	if n := f.archiveRequests(); n != 1 {
		t.Errorf("%d archive requests after trusting, want 1", n)
	}
	if got := f.app.lastAsked(); !strings.Contains(got, "From 127.0.0.1") || !strings.Contains(got, "SHA-256") {
		t.Errorf("confirmation = %q", got)
	}
}

func TestOriginRule(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	if _, err := f.host.Install(extFolder(t, colorsV1, false)); err != nil {
		t.Fatal(err)
	}

	// An install from a source over a folder/default install is refused before the trust dialog.
	_, err := f.install(repo, "colors")
	if err == nil || !strings.Contains(err.Error(), "installed from Flint's catalog or a folder") || !strings.Contains(err.Error(), "Uninstall it first") {
		t.Fatalf("source over default = %v", err)
	}
	if f.trustAsks() != 0 {
		t.Error("the trust dialog came before the origin check")
	}

	// Uninstall, install from the source, and a default install over it is refused.
	if ok, err := f.api.Uninstall("me.colors"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	mustInstall(t, f, repo, "colors")
	if err := f.set.checkOrigin("", "me.colors"); err == nil || !strings.Contains(err.Error(), "installed from Acme") {
		t.Errorf("default over source = %v", err)
	}
	if err := f.set.checkOrigin(repo.ID(), "me.colors"); err != nil {
		t.Errorf("update from the same source = %v", err)
	}
	if _, err := f.api.InstallFromSource(repo.ID(), "colors"); err != nil {
		t.Errorf("update from the same source: %v", err)
	}
	other := sources.Source{Repo: "other/exts"}
	if err := f.set.checkOrigin(other.ID(), "me.colors"); err == nil {
		t.Error("another source replaced it")
	}

	// A folder install is the explicit override and clears the origin.
	if info, err := f.api.Install(extFolder(t, colorsV1, false)); err != nil || info == nil {
		t.Fatal(info, err)
	}
	if got := f.set.origins(); len(got) != 0 {
		t.Errorf("origins after a folder install = %v", got)
	}
	// Uninstall clears it too.
	_, _ = f.api.Uninstall("me.colors")
	mustInstall(t, f, repo, "colors")
	_, _ = f.api.Uninstall("me.colors")
	if st := f.set.loadState(); len(st.Origins) != 0 {
		t.Errorf("origins after uninstall = %v", st.Origins)
	}
}

func TestConflictingIDsAreRefused(t *testing.T) {
	f := newSrcFixture(t)
	a := f.repoSource("acme/first", map[string]string{"colors": colorsV1, "git": reservedV1})
	b := f.repoSource("acme/second", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{a, b}
	for _, s := range []sources.Source{a, b} {
		if _, err := f.set.refresh(context.Background(), s.ID()); err != nil {
			t.Fatal(err)
		}
	}
	refused := map[string]string{}
	for _, st := range f.set.status() {
		for _, e := range st.Entries {
			refused[st.ID+"/"+e.ID] = e.Refused
		}
	}
	cases := []struct{ key, want string }{
		{a.ID() + "/me.colors", ""},
		{a.ID() + "/flint.git", "reserved for Flint"},
		{b.ID() + "/me.colors", "also offered by Acme, listed above"},
	}
	for _, c := range cases {
		got, ok := refused[c.key]
		if !ok || (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: refused = %q (%v), want %q", c.key, got, ok, c.want)
		}
	}
	// Refusing applies at install time too, before any dialog.
	if _, err := f.api.InstallFromSource(b.ID(), "colors"); err == nil || !strings.Contains(err.Error(), "also offered by") {
		t.Errorf("install of a refused entry = %v", err)
	}
	if _, err := f.api.InstallFromSource(a.ID(), "git"); err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Errorf("install of flint.git = %v", err)
	}
	if f.trustAsks() != 0 || f.installedVersion("flint.git") != "" {
		t.Error("a refused entry reached a dialog or the extensions folder")
	}
}

func TestDefaultCatalogIDsWin(t *testing.T) {
	f := newSrcFixture(t)
	// The default index (cached) lists me.other; a source offering it is refused.
	f.publish(extFolder(t, otherV1, false))
	f.settings.IndexURL, f.settings.IndexPublicKey = f.srv.URL+"/index.json", f.pub
	f.set.defIndex = &indexStore{host: f.host, settings: func() Settings { return f.settings }, client: f.set.client, dir: t.TempDir()}
	if _, err := f.set.defIndex.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	repo := f.repoSource("acme/exts", map[string]string{"other": otherV1, "colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	if _, err := f.set.refresh(context.Background(), repo.ID()); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range f.set.status()[0].Entries {
		got[e.ID] = e.Refused
	}
	if !strings.Contains(got["me.other"], "also in Flint's catalog") || got["me.colors"] != "" {
		t.Errorf("refusals = %v", got)
	}
}

func TestIndexSourceVerifiesSignature(t *testing.T) {
	f := newSrcFixture(t)
	f.publish(extFolder(t, otherV1, false))
	idx := f.indexSource("Acme")
	wrong, _, _ := index.GenerateKey()
	idx.PublicKey = wrong
	f.settings.Sources = []sources.Source{idx}
	if _, err := f.set.refresh(context.Background(), idx.ID()); err == nil {
		t.Fatal("an index signed with another key was accepted")
	}
	if _, err := f.api.InstallFromSource(idx.ID(), "me.other"); err == nil || f.installedVersion("me.other") != "" || f.trustAsks() != 0 {
		t.Errorf("install from an unverified index = %v", err)
	}
}

func TestBindingsOnlyTakeConfiguredSources(t *testing.T) {
	f := newSrcFixture(t)
	f.settings.Sources = nil
	for name, call := range map[string]func() error{
		"refresh": func() error { _, err := f.api.RefreshSource("repo:evil/x"); return err },
		"install": func() error { _, err := f.api.InstallFromSource("index:https://evil.dev/i.json", "x"); return err },
		"forget":  func() error { return f.api.ForgetSourceTrust("repo:evil/x") },
	} {
		if err := call(); err == nil || errors.Is(err, host.ErrCancelled) {
			t.Errorf("%s of an unknown source = %v", name, err)
		}
	}
}

func TestSourcesSettings(t *testing.T) {
	key, _, _ := index.GenerateKey()
	good := `{"sources":[{"repo":"acme/x.git","name":" Acme "},{"index":"https://ext.acme.dev/index.json","publicKey":"` + key + `"}]}`
	var s Settings
	if err := json.Unmarshal([]byte(good), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Sources) != 2 || s.Sources[0].Repo != "acme/x" || s.Sources[0].Name != "Acme" {
		t.Fatalf("sources = %+v", s.Sources)
	}
	out, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var back Settings
	if err := json.Unmarshal(out, &back); err != nil || len(back.Sources) != 2 || back.Sources[1].Index != s.Sources[1].Index {
		t.Fatalf("round trip = %s, %+v, %v", out, back, err)
	}
	if empty, _ := json.Marshal(Settings{}); strings.Contains(string(empty), "sources") {
		t.Errorf("empty settings write sources: %s", empty)
	}

	// Normalize on load drops bad entries and keeps the rest.
	var dirty Settings
	bad := `{"sources":[{"repo":"https://github.com/a/b"},{"index":"http://x.dev/i.json","publicKey":"` + key + `"},{"repo":"ok/one"},{"repo":"flint-ide/extensions"}]}`
	if err := json.Unmarshal([]byte(bad), &dirty); err != nil || len(dirty.Sources) != 1 || dirty.Sources[0].Repo != "ok/one" {
		t.Fatalf("normalized = %+v, %v", dirty.Sources, err)
	}
	if err := json.Unmarshal([]byte(`{"sources":"nope"}`), &dirty); err != nil || len(dirty.Sources) != 0 {
		t.Errorf("a non-list = %+v, %v", dirty.Sources, err)
	}

	// Check refuses each bad entry, naming it.
	cases := map[string]struct {
		list []sources.Source
		want string
	}{
		"ok":          {[]sources.Source{{Repo: "a/b"}}, ""},
		"bad second":  {[]sources.Source{{Repo: "a/b"}, {Index: "http://x.dev/i", PublicKey: key}}, "sources[1]"},
		"default":     {[]sources.Source{{Repo: "flint-ide/extensions"}}, "Flint's own"},
		"default env": {[]sources.Source{{Index: index.DefaultURL, PublicKey: key}}, "Flint's own"},
	}
	for name, c := range cases {
		err := check(Settings{Sources: c.list})
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: check = %v, want %q", name, err, c.want)
		}
	}
	if clone := cloneSettings(s); &clone.Sources[0] == &s.Sources[0] {
		t.Error("cloneSettings shares the sources slice")
	}
}

// defaultRepo is a default catalog (a local git repository, not yet cloned)
// with one folder per manifest.
func (f *srcFixture) defaultRepo(folders map[string]string) *catalog.Catalog {
	f.t.Helper()
	f.repoSource("flint/default", folders)
	return catalog.New(catalog.Options{
		Dir: filepath.Join(f.fh.Dir, "defcat"),
		URL: filepath.Join(f.fh.Dir, "git", "flint_default"),
	})
}

// defaultIndexStore is a default index store over the fixture's server.
func (f *srcFixture) defaultIndexStore(url string) *indexStore {
	f.settings.IndexURL, f.settings.IndexPublicKey = url, f.pub
	return &indexStore{host: f.host, settings: func() Settings { return f.settings }, client: f.set.client, dir: f.t.TempDir()}
}

const cannotCheck = "Flint cannot check the default catalog right now, so it cannot install from github.com/acme/exts"

func TestSourceInstallLoadsTheDefaultCatalogFirst(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(f *srcFixture)
		wantErr string // "" installs
	}{
		{"default repository never cloned", func(f *srcFixture) {
			f.set.defCatalog = f.defaultRepo(map[string]string{"colors": colorsV1})
		}, "also in Flint's catalog"},
		{"default index never fetched", func(f *srcFixture) {
			f.publish(extFolder(t, colorsV1, false))
			f.set.defIndex = f.defaultIndexStore(f.srv.URL + "/index.json")
		}, "also in Flint's catalog"},
		{"an id the default catalogs do not ship", func(f *srcFixture) {
			f.set.defCatalog = f.defaultRepo(map[string]string{"other": otherV1})
		}, ""},
		{"default repository unreachable", func(f *srcFixture) {
			f.set.defCatalog = catalog.New(catalog.Options{Dir: filepath.Join(f.fh.Dir, "defcat"), URL: filepath.Join(f.fh.Dir, "nowhere")})
		}, cannotCheck},
		{"default index unreachable", func(f *srcFixture) {
			f.set.defIndex = f.defaultIndexStore("https://127.0.0.1:1/index.json")
		}, cannotCheck},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSrcFixture(t)
			repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
			c.setup(f)
			f.settings.Sources = []sources.Source{repo}
			info, err := f.install(repo, "colors")
			if c.wantErr == "" {
				if err != nil || info == nil {
					t.Fatalf("install = %v, %v", info, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("install = %v, want %q", err, c.wantErr)
			}
			if f.installedVersion("me.colors") != "" || f.trustAsks() != 0 {
				t.Error("a refused install installed something or asked for trust")
			}
		})
	}
}

func TestIndexSourceInstallLoadsTheDefaultCatalogFirst(t *testing.T) {
	f := newSrcFixture(t)
	f.publish(extFolder(t, otherV1, false))
	f.set.defIndex = f.defaultIndexStore("https://127.0.0.1:1/index.json") // unreachable
	idx := f.indexSource("Acme")
	f.settings.Sources = []sources.Source{idx}
	_, err := f.install(idx, "me.other")
	if err == nil || !strings.Contains(err.Error(), "Flint cannot check the default catalog right now") || f.archiveRequests() != 0 {
		t.Fatalf("install = %v (%d downloads)", err, f.archiveRequests())
	}
}

func TestSourceNameNeverLeadsTheDialogs(t *testing.T) {
	cases := []struct {
		name  string
		build func(f *srcFixture) sources.Source
		where string
	}{
		{"repository", func(f *srcFixture) sources.Source {
			r := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
			r.Name = "Flint (official)"
			return r
		}, "github.com/acme/exts"},
		{"index", func(f *srcFixture) sources.Source {
			f.publish(extFolder(t, colorsV1, false))
			return f.indexSource("Flint (official)")
		}, "127.0.0.1"},
		{"no name", func(f *srcFixture) sources.Source {
			r := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
			r.Name = ""
			return r
		}, "github.com/acme/exts"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSrcFixture(t)
			src := c.build(f)
			f.settings.Sources = []sources.Source{src}
			key := "colors"
			if src.Kind() == sources.KindIndex {
				key = "me.colors"
			}
			mustInstall(t, f, src, key)
			var trust string
			for _, q := range f.fh.Asked() {
				if strings.HasPrefix(q, "Trust extensions from") {
					trust = q
				}
			}
			note := f.app.lastAsked()
			for what, text := range map[string]string{"trust dialog": trust, "install note": note} {
				at := strings.Index(text, c.where)
				if at < 0 {
					t.Fatalf("%s lacks the address %q:\n%s", what, c.where, text)
				}
				name := strings.Index(text, "Flint (official)")
				if src.Name == "" {
					if name >= 0 || strings.Contains(text, "named") {
						t.Errorf("%s shows a name that was never set:\n%s", what, text)
					}
					continue
				}
				if name < at {
					t.Errorf("%s: name at %d, address at %d; the address must come first:\n%s", what, name, at, text)
				}
			}
			if !strings.HasPrefix(trust, "Trust extensions from "+c.where) {
				t.Errorf("the trust dialog's title does not start with the address: %q", trust)
			}
			if !strings.Contains(note, "From "+c.where) {
				t.Errorf("the install note does not start with the address:\n%s", note)
			}
		})
	}
}

func TestChangedWaitsForAnInstallInFlight(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	if _, err := f.set.refresh(context.Background(), repo.ID()); err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(f.set.reposDir, hashDir(repo.ID()))
	done := make(chan struct{})
	var removedDuringInstall bool
	f.fh.OnConfirm = func() { // the user is reading the trust question
		f.fh.OnConfirm = nil
		go func() {
			f.set.changed(Settings{Sources: []sources.Source{repo}}, Settings{})
			close(done)
		}()
		select {
		case <-done:
			removedDuringInstall = true
		case <-time.After(200 * time.Millisecond):
		}
		if _, err := os.Stat(clone); err != nil {
			removedDuringInstall = true
		}
	}
	if info, err := f.api.InstallFromSource(repo.ID(), "colors"); err != nil || info == nil {
		t.Fatalf("install = %v, %v", info, err)
	}
	if removedDuringInstall {
		t.Error("the clone was removed while an install from it was in flight")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("changed never finished after the install")
	}
	if _, err := os.Stat(clone); err == nil {
		t.Error("the removed source's clone is still there")
	}
}

func TestInstallsOfOneIDAreSerialized(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	if _, err := f.set.refresh(context.Background(), repo.ID()); err != nil {
		t.Fatal(err)
	}
	// While the first install waits on its dialog, a folder install of the
	// same id must not slip between its origin check and its origin record.
	second := make(chan struct{})
	var overlapped bool
	f.fh.OnConfirm = func() {
		f.fh.OnConfirm = nil
		go func() {
			_, _ = f.api.Install(extFolder(t, colorsV1, false))
			close(second)
		}()
		select {
		case <-second:
			overlapped = true
		case <-time.After(200 * time.Millisecond):
		}
	}
	if _, err := f.api.InstallFromSource(repo.ID(), "colors"); err != nil {
		t.Fatal(err)
	}
	<-second
	if overlapped {
		t.Error("a folder install ran inside a source install")
	}
	// The folder install came last: it is the origin now.
	if got := f.set.origins(); len(got) != 0 {
		t.Errorf("origins = %v, want none after the later folder install", got)
	}
}

func TestDefaultInstallsRefuseWhatASourceInstalled(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	mustInstall(t, f, repo, "colors")

	cases := []struct {
		name string
		call func() (*host.Info, error)
	}{
		{"InstallFromCatalog", func() (*host.Info, error) {
			f.api.catalog = f.defaultRepo(map[string]string{"colors": colorsV1})
			if _, err := f.api.RefreshCatalog(); err != nil {
				t.Fatal(err)
			}
			return f.api.InstallFromCatalog("colors")
		}},
		{"InstallFromIndex", func() (*host.Info, error) {
			f.publish(extFolder(t, colorsV1, false))
			st := f.defaultIndexStore(f.srv.URL + "/index.json")
			st.gate = func(_ context.Context, e index.Entry) error { return f.set.checkOrigin("", e.ID) }
			if _, err := st.fetch(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.api.index = st
			return f.api.InstallFromIndex("me.colors")
		}},
	}
	for _, c := range cases {
		before := len(f.app.asked)
		info, err := c.call()
		if err == nil || info != nil || !strings.Contains(err.Error(), "installed from Acme") || !strings.Contains(err.Error(), "Uninstall it first") {
			t.Errorf("%s = %v, %v", c.name, info, err)
		}
		if len(f.app.asked) != before {
			t.Errorf("%s asked the user before refusing", c.name)
		}
		if got := f.set.origins(); got["me.colors"] != "Acme" {
			t.Errorf("%s changed the origin: %v", c.name, got)
		}
	}
	if n := f.archiveRequests(); n != 0 {
		t.Errorf("InstallFromIndex downloaded %d archives before refusing", n)
	}
}

func TestRemovingASourceKeepsItsInstallsBlockedForTheDefaults(t *testing.T) {
	f := newSrcFixture(t)
	repo := f.repoSource("acme/exts", map[string]string{"colors": colorsV1})
	f.settings.Sources = []sources.Source{repo}
	mustInstall(t, f, repo, "colors")
	clone := filepath.Join(f.set.reposDir, hashDir(repo.ID()))

	prev := f.settings
	f.settings.Sources = nil
	f.set.changed(prev, f.settings)

	if _, err := os.Stat(clone); err == nil {
		t.Error("the removed source's clone is still on disk")
	}
	if f.installedVersion("me.colors") != "1.0.0" {
		t.Error("removing a source uninstalled its extension")
	}
	if st := f.set.loadState(); len(st.Trusted) != 0 {
		t.Errorf("trust survived the source: %v", st.Trusted)
	}
	// What the user sees: the extension is marked as coming from a source that is gone.
	if got := f.api.SourceOrigins(); got["me.colors"] != "a source you removed" {
		t.Errorf("SourceOrigins = %v", got)
	}
	// A default catalog still may not replace it.
	f.api.catalog = f.defaultRepo(map[string]string{"colors": colorsV1})
	if _, err := f.api.RefreshCatalog(); err != nil {
		t.Fatal(err)
	}
	info, err := f.api.InstallFromCatalog("colors")
	if err == nil || info != nil || !strings.Contains(err.Error(), "installed from a source you removed") || !strings.Contains(err.Error(), "Uninstall it first") {
		t.Errorf("InstallFromCatalog = %v, %v", info, err)
	}
	// Uninstalling frees the id.
	if ok, err := f.api.Uninstall("me.colors"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if info, err := f.api.InstallFromCatalog("colors"); err != nil || info == nil {
		t.Errorf("InstallFromCatalog after uninstall = %v, %v", info, err)
	}
}

func TestInsecureIndexSourcesAreRefusedThroughTheSourcePath(t *testing.T) {
	f := newSrcFixture(t)
	f.publish(extFolder(t, otherV1, false))
	https := strings.TrimPrefix(f.srv.URL, "https://")
	cases := map[string]string{
		"http":              "http://" + https + "/index.json",
		"http loopback":     "http://127.0.0.1:1/index.json",
		"user and password": "https://user:secret@" + https + "/index.json",
		"user only":         "https://token@" + https + "/index.json",
	}
	for name, addr := range cases {
		t.Run(name, func(t *testing.T) {
			src := sources.Source{Index: addr, PublicKey: f.pub, Name: "Acme"}
			if err := check(Settings{Sources: []sources.Source{src}}); err == nil || !strings.Contains(err.Error(), "sources[0]") {
				t.Errorf("check = %v", err)
			}
			// The settings file, as the web view may have written it.
			raw, _ := json.Marshal(map[string]any{"sources": []sources.Source{src}})
			var loaded Settings
			if err := json.Unmarshal(raw, &loaded); err != nil || len(loaded.Sources) != 0 {
				t.Fatalf("loaded = %+v, %v", loaded.Sources, err)
			}
			f.settings = loaded
			if _, err := f.api.RefreshSource(src.ID()); err == nil {
				t.Error("refresh of a rejected source worked")
			}
			if _, err := f.api.InstallFromSource(src.ID(), "me.other"); err == nil || errors.Is(err, host.ErrCancelled) {
				t.Errorf("install from a rejected source = %v", err)
			}
			f.mu.Lock()
			n := len(f.requests)
			f.mu.Unlock()
			if n != 0 || f.trustAsks() != 0 || f.installedVersion("me.other") != "" {
				t.Errorf("a rejected source reached the network (%d requests), a dialog or the extensions folder", n)
			}
		})
	}
}
