package extensions

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/extensions/index"
	"flint/internal/extensions/sources"
	"flint/internal/feature"
)

// stateSources is the state.json key that holds the user's trust in sources
// and where each installed extension came from. Only Go writes it, and
// trust only after a native dialog: settings.json (which the web view can
// write) says which sources exist, never which are trusted.
const stateSources = "extensionSources"

const maxTrusted = 100

type sourceState struct {
	// Trusted: trust key → when the user said yes.
	Trusted map[string]time.Time `json:"trusted,omitempty"`
	// Origins: extension id → identity of the source it was installed from.
	// No entry: a default catalog, a folder, or an install from before sources.
	Origins map[string]string `json:"origins,omitempty"`
}

// SourceEntry is one extension a source offers, for display.
type SourceEntry struct {
	// Key is what InstallFromSource takes: the folder (repository) or the
	// extension id (index).
	Key             string   `json:"key"`
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	Publisher       string   `json:"publisher"`
	Version         string   `json:"version"`
	Program         bool     `json:"program"`
	Permissions     []string `json:"permissions"`
	PermissionTexts []string `json:"permissionTexts"`
	// Size is an index download for this platform, in bytes (0 for a repository).
	Size int64 `json:"size"`
	// Error says why it can't be installed here ("" when it can).
	Error string `json:"error"`
	// Refused says why Flint won't install it from this source: its id
	// belongs to Flint's catalog or to a source listed earlier ("" when it may).
	Refused string `json:"refused"`
}

// SourceStatus is one configured source in Settings ▸ Extensions.
type SourceStatus struct {
	// ID is the identity the bindings take ("repo:acme/x", "index:https://…").
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Where is the address, for display.
	Where string `json:"where"`
	// Trusted: the user said yes to installing from it (with this key).
	Trusted bool `json:"trusted"`
	// Fetched: Entries come from a clone or a verified index on disk.
	Fetched   bool      `json:"fetched"`
	FetchedAt time.Time `json:"fetchedAt"`
	// Revision is the commit of a repository's clone.
	Revision  string        `json:"revision"`
	Truncated bool          `json:"truncated"`
	Entries   []SourceEntry `json:"entries"`
}

// sourceSet serves the sources of extensions.sources: a catalog or an index
// store per source, created on first use and dropped (with their folders)
// when the source leaves the setting. Nothing here makes a request except
// refresh and install, which are user actions.
type sourceSet struct {
	fh       feature.Host
	host     *host.Host
	settings func() Settings
	// defaults, to know what Flint's own catalogs list (cached, no request).
	defCatalog *catalog.Catalog
	defIndex   *indexStore
	client     *index.Client
	before     func()
	// reposDir holds the clones, indexDir the index caches; both by hash.
	reposDir, indexDir string
	// cloneURL is the address git clones; tests replace it with a local path.
	cloneURL func(sources.Source) string

	mu      sync.Mutex
	repos   map[string]*catalog.Catalog
	indexes map[string]*indexStore
	// stateMu serializes read-modify-write of the state key.
	stateMu sync.Mutex
	// installMu makes check-origin, confirm and set-origin one step for any
	// extension id, and keeps changed() from deleting a clone that an
	// install is preparing or building. One lock for every install is
	// enough: they are user actions, one dialog at a time.
	installMu sync.Mutex
}

// lockInstalls serializes installs (and removing a source's folders); the
// result unlocks.
func (s *sourceSet) lockInstalls() func() {
	s.installMu.Lock()
	return s.installMu.Unlock
}

func (s *sourceSet) configured() []sources.Source { return s.settings().Sources }

// find is the configured source with this identity. The bindings take an
// identity and look it up here: nothing else names a source.
func (s *sourceSet) find(id string) (sources.Source, error) {
	for _, src := range s.configured() {
		if src.ID() == id {
			return src, nil
		}
	}
	return sources.Source{}, errors.New("this source is no longer in Settings ▸ Extensions ▸ Sources")
}

func hashDir(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:8])
}

func (s *sourceSet) repoCatalog(src sources.Source) *catalog.Catalog {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := src.TrustKey()
	if c, ok := s.repos[key]; ok {
		return c
	}
	if s.repos == nil {
		s.repos = map[string]*catalog.Catalog{}
	}
	url := src.CloneURL()
	if s.cloneURL != nil {
		url = s.cloneURL(src)
	}
	c := catalog.New(catalog.Options{Dir: filepath.Join(s.reposDir, hashDir(src.ID())), URL: url, Before: s.before})
	s.repos[key] = c
	return c
}

func (s *sourceSet) indexStore(src sources.Source) *indexStore {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := src.TrustKey()
	if st, ok := s.indexes[key]; ok {
		return st
	}
	if s.indexes == nil {
		s.indexes = map[string]*indexStore{}
	}
	st := &indexStore{
		host: s.host, settings: s.settings, client: s.client,
		dir:     filepath.Join(s.indexDir, hashDir(src.ID())),
		address: func() (string, string, bool) { return src.Index, src.PublicKey, true },
		where:   src.Where(),
		named:   strings.TrimSpace(src.Name),
		gate:    func(ctx context.Context, e index.Entry) error { return s.admit(ctx, src, e.ID) },
	}
	s.indexes[key] = st
	return st
}

func (s *sourceSet) loadState() sourceState {
	var st sourceState
	_ = s.fh.LoadState(stateSources, &st)
	return st
}

// update runs edit on the stored state and saves it.
func (s *sourceSet) update(edit func(*sourceState)) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	st := s.loadState()
	edit(&st)
	_ = s.fh.SaveState(stateSources, st)
}

func (s *sourceSet) trusted(src sources.Source) bool {
	return sources.Trust(s.loadState().Trusted).Has(src)
}

func (s *sourceSet) trust(src sources.Source) {
	s.update(func(st *sourceState) {
		t := sources.Trust(st.Trusted).Prune(s.configured())
		if t == nil {
			t = sources.Trust{}
		}
		if len(t) < maxTrusted {
			t[src.TrustKey()] = time.Now().UTC()
		}
		st.Trusted = t
	})
}

func (s *sourceSet) forget(id string) error {
	src, err := s.find(id)
	if err != nil {
		return err
	}
	s.update(func(st *sourceState) { delete(st.Trusted, src.TrustKey()) })
	return nil
}

// setOrigin records where an installed extension came from ("" clears it).
func (s *sourceSet) setOrigin(extID, source string) {
	s.update(func(st *sourceState) {
		if source == "" {
			delete(st.Origins, extID)
			return
		}
		if st.Origins == nil {
			st.Origins = map[string]string{}
		}
		st.Origins[extID] = source
		// Only installed extensions have an origin.
		for id := range st.Origins {
			if !s.installed(id) {
				delete(st.Origins, id)
			}
		}
	})
}

func (s *sourceSet) installed(id string) bool {
	return slices.ContainsFunc(s.host.List(), func(i host.Info) bool { return i.ID == id })
}

// labelOf names the source with this identity for a message.
func (s *sourceSet) labelOf(id string) string {
	if id == "" {
		return "Flint's catalog or a folder"
	}
	if src, err := s.find(id); err == nil {
		return src.Label()
	}
	return "a source you removed"
}

// checkOrigin refuses replacing an installed extension that came from
// somewhere else: want is the identity of the source about to install it
// ("" for a default catalog). A folder install is the user's explicit
// override and does not call this.
func (s *sourceSet) checkOrigin(want, extID string) error {
	if !s.installed(extID) {
		return nil
	}
	have := s.loadState().Origins[extID]
	if have == want {
		return nil
	}
	return fmt.Errorf("%s is installed from %s. Uninstall it first to install the one from %s", extID, s.labelOf(have), s.labelOf(want))
}

// origins maps installed extension ids to the label of their source.
func (s *sourceSet) origins() map[string]string {
	out := map[string]string{}
	for id, src := range s.loadState().Origins {
		if s.installed(id) {
			out[id] = s.labelOf(src)
		}
	}
	return out
}

// admit is every check of an install from src, in order, before anything is
// downloaded or built: Flint's id rules (against the default catalogs'
// ids, loaded now if they are not cached: it never fails open), the origin
// of what is installed, and, once per source, the user's trust.
func (s *sourceSet) admit(ctx context.Context, src sources.Source, extID string) error {
	defaults, err := s.loadDefaults(ctx)
	if err != nil {
		return fmt.Errorf("Flint cannot check the default catalog right now, so it cannot install from %s: %w", src.Where(), err)
	}
	for _, e := range s.listWith(defaults).entriesOf(src) {
		if e.ID == extID && e.Refused != "" {
			return errors.New(e.Refused)
		}
	}
	if err := s.checkOrigin(src.ID(), extID); err != nil {
		return err
	}
	if s.trusted(src) {
		return nil
	}
	// The address comes first: the name is the user's own text, and can
	// imitate Flint.
	where := src.Where()
	title := fmt.Sprintf("Trust extensions from %s?", where)
	msg := fmt.Sprintf("%s is a source you added in Settings ▸ Extensions", where)
	if name := strings.TrimSpace(src.Name); name != "" {
		msg += fmt.Sprintf(" (you named it %q; the name says nothing about who publishes it)", name)
	}
	msg += ". Flint checks its extensions' manifests"
	if src.Kind() == sources.KindIndex {
		msg += " (and its signature and every download's SHA-256)"
	}
	msg += ", but nobody at Flint has reviewed them, and an extension you install runs as a program on your computer. You'll still confirm each install."
	if !s.fh.Confirm(title, msg, "Trust "+where) {
		return host.ErrCancelled
	}
	s.trust(src)
	return nil
}

// listing is every source's cached entries with their verdicts.
type listing struct {
	statuses []SourceStatus
}

func (l listing) entriesOf(src sources.Source) []SourceEntry {
	for _, st := range l.statuses {
		if st.ID == src.ID() {
			return st.Entries
		}
	}
	return nil
}

// listAll reads each source's clone or verified index cache (no request)
// and decides every entry with sources.Merge.
func (s *sourceSet) listAll() listing { return s.listWith(s.defaultIDs()) }

// listWith is listAll against these default catalog ids.
func (s *sourceSet) listWith(defaults map[string]bool) listing {
	var out listing
	var offers []sources.Offer
	order := []string{}
	for _, src := range s.configured() {
		st := s.cached(src)
		out.statuses = append(out.statuses, st)
		order = append(order, st.ID)
		for _, e := range st.Entries {
			if e.Key != "" && !(src.Kind() == sources.KindRepo && e.Error != "") {
				offers = append(offers, sources.Offer{Source: st.ID, Label: src.Label(), ID: e.ID, Name: e.Name, Version: e.Version})
			}
		}
	}
	verdicts := sources.Merge(defaults, offers, order)
	next := 0
	for i := range out.statuses {
		for j, e := range out.statuses[i].Entries {
			if e.Key == "" || (out.statuses[i].Kind == string(sources.KindRepo) && e.Error != "") {
				continue
			}
			out.statuses[i].Entries[j].Refused = verdicts[next].Refused
			next++
		}
	}
	return out
}

// defaultIDs are the extension ids Flint's own catalogs list, from what is
// cached on disk (nothing is requested: offline, the set is smaller, and the
// reserved "flint." publisher is refused either way).
func (s *sourceSet) defaultIDs() map[string]bool {
	ids := map[string]bool{}
	if s.defCatalog != nil && s.defCatalog.Fetched() {
		if l, err := s.defCatalog.List(context.Background()); err == nil {
			for _, e := range l.Entries {
				if e.Error == "" {
					ids[e.ID] = true
				}
			}
		}
	}
	if s.defIndex != nil {
		if ix, _ := s.defIndex.current(); ix != nil {
			for _, e := range ix.Extensions {
				ids[e.ID] = true
			}
		}
	}
	return ids
}

// loadDefaults are the ids of Flint's own catalogs for an install from a
// source: what is cached, and what is not cached is fetched now (the
// repository is cloned, the index downloaded). When that fails the answer
// is an error, never a smaller set: a source must not get an id the default
// catalog ships. A default index with no key to verify it is no catalog.
func (s *sourceSet) loadDefaults(ctx context.Context) (map[string]bool, error) {
	ids := map[string]bool{}
	if s.defCatalog != nil {
		l, err := s.defCatalog.List(ctx) // clones first when never fetched
		if err != nil {
			return nil, err
		}
		for _, e := range l.Entries {
			if e.Error == "" {
				ids[e.ID] = true
			}
		}
	}
	if s.defIndex != nil {
		if _, key, _ := s.defIndex.addr(); key != "" {
			ix, _ := s.defIndex.current()
			if ix == nil {
				if _, err := s.defIndex.fetch(ctx); err != nil {
					return nil, err
				}
				ix, _ = s.defIndex.current()
			}
			if ix == nil {
				return nil, errors.New("the extension index is not available")
			}
			for _, e := range ix.Extensions {
				ids[e.ID] = true
			}
		}
	}
	return ids, nil
}

// cached describes src from what is on disk.
func (s *sourceSet) cached(src sources.Source) SourceStatus {
	st := SourceStatus{
		ID: src.ID(), Kind: string(src.Kind()), Label: src.Label(), Where: src.Where(),
		Trusted: s.trusted(src), Entries: []SourceEntry{},
	}
	switch src.Kind() {
	case sources.KindRepo:
		c := s.repoCatalog(src)
		if !c.Fetched() {
			return st
		}
		l, err := c.List(context.Background())
		if err != nil {
			return st
		}
		st.Fetched, st.Revision, st.Truncated = true, l.Revision, l.Truncated
		for _, e := range l.Entries {
			se := SourceEntry{
				Key: e.Folder, ID: e.ID, Name: e.Name, Description: e.Description, Publisher: e.Publisher, Version: e.Version,
				Program: e.Program, Permissions: e.Permissions, PermissionTexts: []string{}, Error: e.Error,
			}
			for _, p := range e.Permissions {
				se.PermissionTexts = append(se.PermissionTexts, host.PermissionText(p))
			}
			st.Entries = append(st.Entries, se)
		}
	case sources.KindIndex:
		is := s.indexStore(src).status()
		st.Fetched, st.FetchedAt = is.Fetched, is.FetchedAt
		for _, e := range is.Entries {
			st.Entries = append(st.Entries, SourceEntry{
				Key: e.ID, ID: e.ID, Name: e.Name, Description: e.Description, Publisher: e.Publisher, Version: e.Version,
				Program: e.Kind == index.KindProgram, Permissions: e.Permissions, PermissionTexts: e.PermissionTexts, Size: e.Size, Error: e.Error,
			})
		}
	}
	return st
}

// status is every source as last fetched; it makes no request.
func (s *sourceSet) status() []SourceStatus {
	out := s.listAll().statuses
	if out == nil {
		out = []SourceStatus{}
	}
	return out
}

// refresh clones, fetches or downloads one source (a user action).
func (s *sourceSet) refresh(ctx context.Context, id string) (SourceStatus, error) {
	src, err := s.find(id)
	if err != nil {
		return SourceStatus{}, err
	}
	var ferr error
	switch src.Kind() {
	case sources.KindRepo:
		_, ferr = s.repoCatalog(src).Refresh(ctx)
	case sources.KindIndex:
		_, ferr = s.indexStore(src).fetch(ctx)
	}
	for _, st := range s.listAll().statuses {
		if st.ID == id {
			return st, ferr
		}
	}
	return SourceStatus{}, ferr
}

// install installs entry key of a source (a folder, or an extension id for
// an index). Every check, and the trust dialog, comes before a download or
// a build; the install confirmation then names the source. ErrCancelled
// when the user said no to either dialog.
func (s *sourceSet) install(ctx context.Context, id, key string) (host.Info, error) {
	unlock := s.lockInstalls()
	defer unlock()
	src, err := s.find(id)
	if err != nil {
		return host.Info{}, err
	}
	var info host.Info
	switch src.Kind() {
	case sources.KindIndex:
		info, err = s.indexStore(src).install(ctx, key) // its gate admits
	default:
		info, err = s.installFromRepo(ctx, src, key)
	}
	if err != nil {
		return host.Info{}, err
	}
	s.setOrigin(info.ID, src.ID())
	return info, nil
}

func (s *sourceSet) installFromRepo(ctx context.Context, src sources.Source, folder string) (host.Info, error) {
	c := s.repoCatalog(src)
	l, err := c.List(ctx)
	if err != nil {
		return host.Info{}, err
	}
	i := slices.IndexFunc(l.Entries, func(e catalog.Entry) bool { return e.Folder == folder })
	if i < 0 {
		return host.Info{}, catalog.ErrUnknown
	}
	listed := l.Entries[i]
	if listed.Error != "" {
		return host.Info{}, fmt.Errorf("%s can't be installed because its description in the repository is broken (%s)", listed.Name, listed.Error)
	}
	if err := s.admit(ctx, src, listed.ID); err != nil {
		return host.Info{}, err
	}
	dir, prepared, release, err := c.Prepare(ctx, folder)
	if err != nil {
		return host.Info{}, err
	}
	defer release()
	if prepared.ID != listed.ID {
		return host.Info{}, fmt.Errorf("the repository now lists %s in this folder instead of %s; nothing was installed", prepared.ID, listed.ID)
	}
	note := fmt.Sprintf("From %s%s, a source you added.", src.Where(), namedNote(strings.TrimSpace(src.Name)))
	return s.host.InstallExpected(dir, host.Expected{ID: prepared.ID, Version: prepared.Version, Note: note})
}

// changed drops what belonged to sources that left the setting: their
// folders, caches and trust. Adding one again asks again.
func (s *sourceSet) changed(prev, next Settings) {
	keep := map[string]bool{}
	for _, src := range next.Sources {
		keep[src.TrustKey()] = true
	}
	keepID := map[string]bool{}
	for _, src := range next.Sources {
		keepID[src.ID()] = true
	}
	for _, src := range prev.Sources {
		if keep[src.TrustKey()] {
			continue
		}
		s.mu.Lock()
		delete(s.repos, src.TrustKey())
		delete(s.indexes, src.TrustKey())
		s.mu.Unlock()
		if !keepID[src.ID()] {
			// Not under an install that is preparing or building the clone.
			unlock := s.lockInstalls()
			_ = os.RemoveAll(filepath.Join(s.reposDir, hashDir(src.ID())))
			_ = os.RemoveAll(filepath.Join(s.indexDir, hashDir(src.ID())))
			unlock()
		}
	}
	s.update(func(st *sourceState) { st.Trusted = sources.Trust(st.Trusted).Prune(next.Sources) })
}

// Sources are the configured extension sources, as last fetched (no request).
func (a *API) Sources() []SourceStatus { return a.sources.status() }

// SourceOrigins maps installed extension ids to the name of the source they
// were installed from; extensions from a default catalog or a folder are absent.
func (a *API) SourceOrigins() map[string]string { return a.sources.origins() }

// RefreshSource clones, fetches or downloads one source: a user action.
func (a *API) RefreshSource(id string) (SourceStatus, error) {
	return a.sources.refresh(a.ctx(), id)
}

// InstallFromSource installs one entry of a source: after Flint's id checks
// and, the first time for that source, a native trust question, then the
// usual install confirmation. nil when the user cancelled.
func (a *API) InstallFromSource(id, entry string) (*host.Info, error) {
	info, err := a.sources.install(a.ctx(), id, entry)
	if errors.Is(err, host.ErrCancelled) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &info, nil
}

// ForgetSourceTrust takes back the trust in a source. There is no binding
// that grants trust: only the native dialog does.
func (a *API) ForgetSourceTrust(id string) error { return a.sources.forget(id) }
