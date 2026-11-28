package projects

import (
	"fmt"

	"flint/internal/prompts"
)

// Refresh of linked items from their issues (docs/design/project-issues.md,
// "Refresh"). The one rule: refresh writes only what the user did not
// change, and moves a status only from todo to done, only when the issue was
// closed as completed; every other difference is reported, never applied.

// SyncResult is what refresh does with one item.
type SyncResult struct {
	// Fields are the keys to write (title, status, issue-sync), in order.
	Fields []prompts.Field
	// Updated says what changed ("title", "status").
	Updated []string
	// Conflict is the issue's title when both sides changed it (or there
	// is no base and they differ): the item keeps its own.
	Conflict string
	// Note is a difference that is reported, not applied.
	Note string
}

// SyncItem decides what refresh does with item it, linked to an issue whose
// title, state and close reason are issueTitle, issueState and reason now.
// issueTitle is the GitHub title as it is; it is made plain as on import.
func SyncItem(it Item, issueTitle, issueState, reason string) SyncResult {
	var r SyncResult
	title := cleanTitle(issueTitle, it.Issue.ID)
	h := titleHash(title)
	base := it.IssueSync
	newHash := h
	switch mine := titleHash(it.Title); {
	case it.Title == title:
		// Nothing to do; the base follows.
	case base.OK && mine == base.Hash && h != base.Hash:
		r.Fields = append(r.Fields, prompts.Field{Key: "title", Value: title})
		r.Updated = append(r.Updated, "title")
	case base.OK && mine != base.Hash && h == base.Hash:
		newHash = base.Hash // the user's edit
	default:
		r.Conflict = title
		if base.OK {
			newHash = base.Hash
		}
	}
	state := issueState
	if state != issueClosed {
		state = issueOpen
	}
	ref := it.Issue.String()
	switch {
	case state == issueClosed && (!base.OK || base.State == issueOpen):
		switch {
		case it.Status == StatusTodo && !closedAsDone(state, reason):
			r.Note = fmt.Sprintf("%s was closed on GitHub %s: the item stays in todo, its status is yours to set", ref, reasonText(reason))
		case it.Status == StatusTodo:
			r.Fields = append(r.Fields, prompts.Field{Key: "status", Value: StatusDone})
			r.Updated = append(r.Updated, "status")
		case it.Status == StatusDoing || it.Status == StatusReview:
			r.Note = fmt.Sprintf("%s was closed on GitHub while the item is in %s", ref, it.Status)
		}
	case state == issueOpen && base.OK && base.State == issueClosed:
		r.Note = fmt.Sprintf("%s was reopened on GitHub: the item's status is yours to set", ref)
	}
	next := syncBase{State: state, Hash: newHash, OK: true}
	if next != base {
		r.Fields = append(r.Fields, prompts.Field{Key: "issue-sync", Value: next.String()})
	}
	return r
}
