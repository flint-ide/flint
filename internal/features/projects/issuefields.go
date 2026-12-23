package projects

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"flint/internal/textsafe"
)

// The item keys of linked items (docs/design/project-issues.md, "The item
// file"): issue (tracker.go: ParseIssueRef), issue-sync,
// labels, and proposed and outside, which Flint writes for an item it proposed
// from an issue's label (issuewatch.go).

// Bounds of the labels key.
const (
	MaxLabels   = 20
	maxLabelLen = 50
	// maxNote bounds the proposed and outside keys (characters).
	maxNote = 300
)

// Issue states as the sync base keeps them.
const (
	issueOpen   = "open"
	issueClosed = "closed"
)

// closedAsDone reports whether an issue in state, closed for reason, counts
// as finished work: closed as completed, or without a reason (GitHub gives
// none for issues closed before it kept one). Not planned, duplicate and
// any other reason do not.
func closedAsDone(state, reason string) bool {
	return state == issueClosed && (reason == "" || reason == "completed")
}

// reasonText is a close reason for people ("as not planned").
func reasonText(reason string) string {
	switch reason {
	case "not_planned":
		return "as not planned"
	case "duplicate":
		return "as a duplicate"
	}
	return "for another reason"
}

// syncBase is the issue-sync key: the issue's state and the hash of its
// title (made plain as on import) at the last import or refresh.
type syncBase struct {
	State string
	Hash  string
	// OK: the key was there and well formed; otherwise there is no base.
	OK bool
}

func (b syncBase) String() string {
	if !b.OK {
		return ""
	}
	return b.State + " " + b.Hash
}

var syncHash = regexp.MustCompile(`^[0-9a-f]{12}$`)

// parseSyncBase reads issue-sync; anything malformed means "no base"
// (never a problem of the file: Flint writes the key, refresh repairs it).
func parseSyncBase(v string) syncBase {
	state, hash, ok := strings.Cut(strings.TrimSpace(v), " ")
	if !ok || (state != issueOpen && state != issueClosed) || !syncHash.MatchString(hash) {
		return syncBase{}
	}
	return syncBase{State: state, Hash: hash, OK: true}
}

// titleHash is the first 12 hex digits of the SHA-256 of a title.
func titleHash(title string) string {
	sum := sha256.Sum256([]byte(title))
	return hex.EncodeToString(sum[:])[:12]
}

// parseLabels reads the labels key: comma-separated names, at most
// MaxLabels, each at most maxLabelLen characters, none twice.
func parseLabels(v string) ([]string, error) {
	out := []string{}
	for l := range strings.SplitSeq(v, ",") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if utf8.RuneCountInString(l) > maxLabelLen {
			return nil, fmt.Errorf("labels: %q is longer than %d characters", l, maxLabelLen)
		}
		if r, ok := textsafe.HiddenRune(l); ok {
			return nil, fmt.Errorf("labels: %q contains %s", l, textsafe.RuneKind(r))
		}
		if slices.Contains(out, l) {
			return nil, fmt.Errorf("labels: %q is listed twice", l)
		}
		if len(out) == MaxLabels {
			return nil, fmt.Errorf("labels: more than %d", MaxLabels)
		}
		out = append(out, l)
	}
	return out, nil
}

// issueProblems says, per item id, why its issue link can't be used:
// a repository that is not one of the project's on the tracker's host, or
// a second item linked to the same issue (the second by id; both are
// skipped by refresh and report). Items without a link are not listed.
func issueProblems(items []Item, sources []Source, host string) map[string]string {
	out := map[string]string{}
	byRef := map[string][]string{}
	for _, it := range items {
		if it.Issue.IsZero() {
			continue
		}
		byRef[it.Issue.key()] = append(byRef[it.Issue.key()], it.ID)
		if _, ok := sourceFor(sources, it.Issue); !ok {
			out[it.ID] = fmt.Sprintf("%s is not a repository of this project on %s", it.Issue.Space, host)
		}
	}
	for _, ids := range byRef {
		if len(ids) < 2 {
			continue
		}
		slices.Sort(ids)
		for _, id := range ids[1:] {
			if _, ok := out[id]; !ok {
				out[id] = fmt.Sprintf("%s is linked by %s too", refOf(items, id), itemPath(ids[0]))
			}
		}
		if _, ok := out[ids[0]]; !ok {
			out[ids[0]] = fmt.Sprintf("%s is linked by %s too", refOf(items, ids[0]), itemPath(ids[1]))
		}
	}
	return out
}

func refOf(items []Item, id string) string {
	for _, it := range items {
		if it.ID == id {
			return it.Issue.String()
		}
	}
	return ""
}
