package extensions

import (
	"context"
	"strings"
	"sync"
	"time"

	"flint/internal/extensions/catalog"
	"flint/internal/extensions/host"
	"flint/internal/extensions/index"
	"flint/internal/extensions/manifest"
	"flint/internal/lsp"
)

// offerTTL is how long the catalog's languages are kept before the cached
// clone is read again. Reading is cheap but not free, and a file with no
// language asks on every open.
const offerTTL = time.Minute

// offerSource tells the editor which extension of Flint's default catalog
// adds a language for a file nothing serves (lsp.SetOfferSource). It reads
// only what is cached on this machine: the clone of the extensions
// repository and the verified index, if there are any, and never starts a
// request.
type offerSource struct {
	cached    func(context.Context) []*manifest.Manifest // catalog.Cached
	index     func() *index.Index                        // the cached, verified index, nil without one
	installed func() map[string]bool                     // ids of installed extensions, enabled or not

	mu   sync.Mutex
	at   time.Time
	list []lsp.ExtensionOffer
	now  func() time.Time
}

func newOfferSource(cat *catalog.Catalog, store *indexStore, hst *host.Host) *offerSource {
	return &offerSource{
		cached: cat.Cached,
		index: func() *index.Index {
			ix, _ := store.current()
			return ix
		},
		installed: func() map[string]bool {
			ids := map[string]bool{}
			for _, in := range hst.List() {
				ids[in.ID] = true
			}
			return ids
		},
	}
}

// offers are the extensions that add a language with a server, minus the
// installed ones (an installed extension's language is already in effect, or
// the user turned it off: neither needs an install).
func (s *offerSource) offers() []lsp.ExtensionOffer {
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	s.mu.Lock()
	if s.list == nil || now().Sub(s.at) > offerTTL {
		var ix *index.Index
		if s.index != nil {
			ix = s.index()
		}
		s.list, s.at = catalogOffers(s.cached(context.Background()), ix), now()
		if s.list == nil {
			s.list = []lsp.ExtensionOffer{}
		}
	}
	list := s.list
	s.mu.Unlock()
	if len(list) == 0 {
		return nil
	}
	installed := s.installed()
	out := make([]lsp.ExtensionOffer, 0, len(list))
	for _, o := range list {
		if !installed[o.ID] {
			out = append(out, o)
		}
	}
	return out
}

// catalogOffers lists the extensions with a language server in the cached
// repository, then those the cached index adds (it lists the file types of an
// extension's languages from the release that added the field on). The
// repository goes first: its manifests are what an install would read.
func catalogOffers(manifests []*manifest.Manifest, ix *index.Index) []lsp.ExtensionOffer {
	var out []lsp.ExtensionOffer
	seen := map[string]bool{}
	add := func(id, name string, extensions, filenames []string) {
		if seen[id] || (len(extensions) == 0 && len(filenames) == 0) {
			return
		}
		seen[id] = true
		o := lsp.ExtensionOffer{ID: id, Name: name, Extensions: []string{}, Filenames: filenames}
		for _, e := range extensions {
			o.Extensions = append(o.Extensions, strings.ToLower(e))
		}
		if o.Filenames == nil {
			o.Filenames = []string{}
		}
		out = append(out, o)
	}
	for _, m := range manifests {
		var extensions, filenames []string
		for _, l := range m.Contributes.Languages {
			if l.Server != nil && len(l.Server.Candidates) > 0 {
				extensions, filenames = append(extensions, l.Extensions...), append(filenames, l.Filenames...)
			}
		}
		add(m.ID, m.Name, extensions, filenames)
	}
	if ix != nil {
		for _, e := range ix.Extensions {
			var extensions, filenames []string
			for _, l := range e.Languages {
				extensions, filenames = append(extensions, l.Extensions...), append(filenames, l.Filenames...)
			}
			add(e.ID, e.Name, extensions, filenames)
		}
	}
	return out
}
