package lsp

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
)

// Languages beyond Go, TypeScript/JavaScript, Python and Rust come from
// extensions (github.com/flint-ide/extensions). When a file's type has no
// language, Flint can still point at the extension that adds one: this file
// is the lookup. It reads what is cached on this machine and never asks the
// network, and it never installs anything: the offer only names the
// extension, and the install is the normal one, with its permission prompt.

// ExtensionOffer is an extension of the default catalog that adds a language
// with a server, with the file types of that language.
type ExtensionOffer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Extensions are lower-case with the dot; Filenames are exact names.
	Extensions []string `json:"extensions"`
	Filenames  []string `json:"filenames"`
}

var offers struct {
	sync.RWMutex
	source func() []ExtensionOffer
}

// SetOfferSource sets where the offers come from: the extensions that are
// listed in the locally cached default catalog or index. Nil removes it.
// The function must not use the network.
func SetOfferSource(source func() []ExtensionOffer) {
	offers.Lock()
	defer offers.Unlock()
	offers.source = source
}

func currentOffers() []ExtensionOffer {
	offers.RLock()
	source := offers.source
	offers.RUnlock()
	if source == nil {
		return nil
	}
	return source()
}

// SuggestExtension finds the offer for a path no language serves: a built-in,
// custom or installed extension language wins, so there is none for a file
// that has one. An exact file name beats an extension, and the first offer
// that lists it wins.
func SuggestExtension(path string, list []ExtensionOffer) (ExtensionOffer, bool) {
	if _, _, ok := LanguageOf(path); ok {
		return ExtensionOffer{}, false
	}
	base := filepath.Base(path)
	ext := strings.ToLower(filepath.Ext(path))
	for _, o := range list {
		for _, f := range o.Filenames {
			if f == base {
				return o, true
			}
		}
	}
	if ext == "" || base == ext { // a dot file has no extension
		return ExtensionOffer{}, false
	}
	for _, o := range list {
		for _, e := range o.Extensions {
			if strings.ToLower(e) == ext {
				return o, true
			}
		}
	}
	return ExtensionOffer{}, false
}

// genericNoServer is the message when nothing is known about an extension for
// the file.
const genericNoServer = "Flint has no language server for this file type, so there's no completion or go to definition here. Install an extension that adds one (Settings ▸ Extensions ▸ Repository), or add a server in Settings ▸ Language Servers ▸ Custom language servers"

// OfferMessage is what the status bar says about an extension that adds a
// language server.
func OfferMessage(o ExtensionOffer) string {
	return fmt.Sprintf("Install the %s extension (%s) for completion and go to definition", o.Name, o.ID)
}

// noServerStatus is the status of a file no language serves: the generic
// message, or the offer of the extension that adds the language.
func noServerStatus(path string) Status {
	st := Status{State: StateUnavailable, Message: genericNoServer}
	if o, ok := SuggestExtension(path, currentOffers()); ok {
		st.Message, st.Extension, st.ExtensionName = OfferMessage(o), o.ID, o.Name
	}
	return st
}

// Explain is the status for a file that has no language server of its own:
// why, and the extension that would add one. The zero Status for a file that
// has a language with a server.
func Explain(path string) Status {
	if _, _, ok := languageFor(path); ok {
		return Status{}
	}
	return noServerStatus(path)
}
