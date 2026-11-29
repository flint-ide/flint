// Package sources is the validation, identity, merging and trust logic of
// extension sources (docs/design/extensions.md, "Sources: catalogs beyond the
// default"): extra catalogs next to Flint's own, each a GitHub repository in
// the layout of flint-ide/extensions or the address of a signed index built
// by flint-extindex.
//
// A source is untrusted input: everything here is pure, takes strings and
// returns verdicts, and never does I/O.
package sources

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"flint/internal/extensions/index"
)

// Kind is how a source is read.
type Kind string

const (
	// KindRepo: a GitHub repository, one extension per top-level folder.
	KindRepo Kind = "repo"
	// KindIndex: a signed index.json.
	KindIndex Kind = "index"
)

// Limits.
const (
	MaxSources = 20
	maxName    = 60
	maxURL     = 2048
	// ReservedPublisher is the publisher prefix only the default catalog may use.
	ReservedPublisher = "flint."
)

// DefaultRepo is the identity of Flint's own repository.
const DefaultRepo = "repo:flint-ide/extensions"

// Source is one entry of extensions.sources.
type Source struct {
	// Repo is "owner/repo" on github.com.
	Repo string `json:"repo,omitempty"`
	// Index is the https address of an index.json.
	Index string `json:"index,omitempty"`
	// PublicKey is the Ed25519 key (base64) the index must be signed with.
	PublicKey string `json:"publicKey,omitempty"`
	// Name is what Flint calls the source; empty: derived from the address.
	Name string `json:"name,omitempty"`
}

// Kind says which of Repo and Index is set ("" when neither or both).
func (s Source) Kind() Kind {
	switch {
	case s.Repo != "" && s.Index == "":
		return KindRepo
	case s.Index != "" && s.Repo == "":
		return KindIndex
	}
	return ""
}

// Check validates one entry.
func (s Source) Check() error {
	if strings.Contains(s.Name, "\x00") || hasControl(s.Name) {
		return errors.New("the name can't contain control characters")
	}
	if len([]rune(strings.TrimSpace(s.Name))) > maxName {
		return fmt.Errorf("the name is longer than %d characters", maxName)
	}
	switch s.Kind() {
	case KindRepo:
		if s.PublicKey != "" {
			return errors.New("publicKey is for an index, not for a repository")
		}
		_, _, err := splitRepo(s.Repo)
		return err
	case KindIndex:
		if err := checkIndexURL(s.Index); err != nil {
			return err
		}
		if s.PublicKey == "" {
			return errors.New("an index needs its publicKey (the Ed25519 key it is signed with)")
		}
		if _, err := index.ParsePublicKey(s.PublicKey); err != nil {
			return fmt.Errorf("publicKey: %w", err)
		}
		return nil
	}
	return errors.New(`set exactly one of "repo" and "index"`)
}

func hasControl(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

// splitRepo validates "owner/repo" (a trailing .git is removed) and returns
// its two parts in lower case for the owner.
func splitRepo(v string) (owner, repo string, err error) {
	v = strings.TrimSuffix(v, ".git")
	owner, repo, ok := strings.Cut(v, "/")
	if !ok || strings.Contains(repo, "/") {
		return "", "", errors.New(`repo must be "owner/repo" on github.com: no URL, no other host, no path`)
	}
	if !validOwner(owner) {
		return "", "", fmt.Errorf("%q is not a GitHub user or organization name", owner)
	}
	if !validRepoName(repo) {
		return "", "", fmt.Errorf("%q is not a GitHub repository name", repo)
	}
	return owner, repo, nil
}

func validOwner(o string) bool {
	if o == "" || len(o) > 39 || o[0] == '-' || o[len(o)-1] == '-' || strings.Contains(o, "--") {
		return false
	}
	for _, r := range o {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func validRepoName(r string) bool {
	if r == "" || len(r) > 100 || r == "." || r == ".." {
		return false
	}
	for _, c := range r {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// checkIndexURL: https only, a host, no credentials, query or fragment.
func checkIndexURL(raw string) error {
	if len(raw) > maxURL {
		return fmt.Errorf("the index address is longer than %d bytes", maxURL)
	}
	if hasControl(raw) || strings.ContainsAny(raw, " \\") {
		return errors.New("the index address contains characters a URL can't have")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("the index address is not a valid URL")
	}
	switch {
	case u.Scheme != "https":
		return errors.New("the index address must start with https://")
	case u.User != nil:
		return errors.New("the index address can't contain a user name or password")
	case u.Hostname() == "":
		return errors.New("the index address has no host")
	case u.RawQuery != "" || u.ForceQuery:
		return errors.New("the index address can't have a query string (a token in it is a credential)")
	case u.Fragment != "" || strings.Contains(raw, "#"):
		return errors.New("the index address can't have a fragment")
	}
	return nil
}

// ID is the identity Go and the frontend name a source by: repo:<owner>/<repo>
// in lower case, or index:<url> with scheme and host in lower case. "" for an
// invalid source.
func (s Source) ID() string {
	switch s.Kind() {
	case KindRepo:
		owner, repo, err := splitRepo(s.Repo)
		if err != nil {
			return ""
		}
		return "repo:" + strings.ToLower(owner+"/"+repo)
	case KindIndex:
		u, err := url.Parse(s.Index)
		if err != nil {
			return ""
		}
		u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
		return "index:" + u.String()
	}
	return ""
}

// TrustKey is ID, plus the public key of an index: a new key is a new trust
// question.
func (s Source) TrustKey() string {
	if s.Kind() == KindIndex {
		return s.ID() + "\n" + s.PublicKey
	}
	return s.ID()
}

// Label is what Flint calls the source: its name, else owner/repo, else the
// index's host.
func (s Source) Label() string {
	if n := strings.TrimSpace(s.Name); n != "" {
		return n
	}
	switch s.Kind() {
	case KindRepo:
		owner, repo, _ := splitRepo(s.Repo)
		return owner + "/" + repo
	case KindIndex:
		if u, err := url.Parse(s.Index); err == nil {
			return strings.ToLower(u.Host)
		}
	}
	return ""
}

// Where is the address shown next to the label: github.com/owner/repo, or the
// index's host and path.
func (s Source) Where() string {
	switch s.Kind() {
	case KindRepo:
		if owner, repo, err := splitRepo(s.Repo); err == nil {
			return "github.com/" + owner + "/" + repo
		}
	case KindIndex:
		if u, err := url.Parse(s.Index); err == nil {
			return strings.ToLower(u.Host) + u.Path
		}
	}
	return ""
}

// CloneURL is the address git clones, built by Flint from two validated
// names (repo sources only).
func (s Source) CloneURL() string {
	owner, repo, err := splitRepo(s.Repo)
	if s.Kind() != KindRepo || err != nil {
		return ""
	}
	return "https://github.com/" + owner + "/" + repo + ".git"
}

// RepoID is the identity of a GitHub clone address ("https://github.com/o/r.git"),
// false for any other address (a local path, another host).
func RepoID(clone string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimSuffix(clone, "/"), "https://github.com/")
	if !ok {
		return "", false
	}
	owner, repo, err := splitRepo(rest)
	if err != nil {
		return "", false
	}
	return "repo:" + strings.ToLower(owner+"/"+repo), true
}

// Check validates the whole list: every entry (an error names its position),
// at most MaxSources, no two with the same identity, none equal to a default
// catalog (defaults are their identities).
func Check(list []Source, defaults []string) error {
	if len(list) > MaxSources {
		return fmt.Errorf("extensions.sources: at most %d sources", MaxSources)
	}
	seen := map[string]int{}
	for i, s := range list {
		if err := s.Check(); err != nil {
			return fmt.Errorf("extensions.sources[%d]: %w", i, err)
		}
		id := s.ID()
		if slices.Contains(defaults, id) {
			return fmt.Errorf("extensions.sources[%d]: %s is one of Flint's own catalogs already", i, s.Label())
		}
		if j, dup := seen[id]; dup {
			return fmt.Errorf("extensions.sources[%d]: the same source as entry %d", i, j)
		}
		seen[id] = i
	}
	return nil
}

// Normalize keeps the valid, non-duplicate, non-default entries (at most
// MaxSources), with names trimmed and a repo's .git removed.
func Normalize(list []Source, defaults []string) []Source {
	var out []Source
	seen := map[string]bool{}
	for _, s := range list {
		s.Name = strings.TrimSpace(s.Name)
		s.Repo = strings.TrimSuffix(s.Repo, ".git")
		if s.Check() != nil {
			continue
		}
		id := s.ID()
		if seen[id] || slices.Contains(defaults, id) || len(out) >= MaxSources {
			continue
		}
		seen[id] = true
		out = append(out, s)
	}
	return out
}

// Offer is one entry of one source's listing.
type Offer struct {
	// Source is the source's identity.
	Source string
	// Label is the source's display name, for messages.
	Label   string
	ID      string
	Name    string
	Version string
}

// Verdict is an offer with whether it may be installed from its source.
type Verdict struct {
	Offer
	// Refused is why not ("" when installable from this source).
	Refused string
}

// Merge decides each offer, in order. defaultIDs are the extension ids of
// Flint's own catalogs (what is cached; empty offline); order lists source
// identities from the first (wins) to the last. Offers of one source keep
// their order; duplicates inside one source are all allowed, as in a
// catalog. Refusals, never a silent override:
//  1. an id with the reserved publisher "flint." is Flint's own;
//  2. an id of a default catalog is installed only from there;
//  3. an id also offered by a source listed earlier is installed from that one.
func Merge(defaultIDs map[string]bool, offers []Offer, order []string) []Verdict {
	rank := func(source string) int {
		if i := slices.Index(order, source); i >= 0 {
			return i
		}
		return len(order)
	}
	// owner[id]: the best-ranked source offering it.
	owner := map[string]Offer{}
	for _, o := range offers {
		if cur, ok := owner[o.ID]; !ok || rank(o.Source) < rank(cur.Source) {
			owner[o.ID] = o
		}
	}
	out := make([]Verdict, 0, len(offers))
	for _, o := range offers {
		v := Verdict{Offer: o}
		switch first := owner[o.ID]; {
		case strings.HasPrefix(o.ID, ReservedPublisher):
			v.Refused = fmt.Sprintf("%s is a publisher reserved for Flint's own catalog; Flint installs it only from there", o.ID)
		case defaultIDs[o.ID]:
			v.Refused = fmt.Sprintf("%s is also in Flint's catalog; Flint installs it only from there", o.ID)
		case first.Source != o.Source:
			v.Refused = fmt.Sprintf("%s is also offered by %s, listed above; Flint installs it from there", o.ID, first.Label)
		}
		out = append(out, v)
	}
	return out
}

// Trust records, by trust key, when the user said yes to a source. The
// caller keeps it in state.json; only Go writes it, after a native dialog.
type Trust map[string]time.Time

// Has reports whether the user trusted this source (with this key).
func (t Trust) Has(s Source) bool {
	_, ok := t[s.TrustKey()]
	return ok
}

// Prune returns the trust of the sources still in the list.
func (t Trust) Prune(list []Source) Trust {
	out := Trust{}
	for _, s := range list {
		if at, ok := t[s.TrustKey()]; ok {
			out[s.TrustKey()] = at
		}
	}
	return out
}
