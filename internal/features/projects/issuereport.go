package projects

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Report to Issue (docs/design/project-issues.md, "Report to issue"): the
// write-back, off by default, a comment on the issue with the item's
// delivered work and optionally closing it, each time after the user's yes
// in a native dialog. The comment is Flint's text; the UI passes none.

// maxReportLines bounds the comment.
const maxReportLines = 20

// maxReportedItems bounds what state.json remembers per project.
const maxReportedItems = 500

// stateReported: per project folder, per item, what was reported.
const stateReported = "projectReported"

// Reported is what Flint reported for an item.
type Reported struct {
	// Work are the delivered entries reported (deliveredWork's keys).
	Work []string  `json:"work"`
	At   time.Time `json:"at"`
}

// reports are the reports of each project (folder → item id).
type reports map[string]map[string]Reported

// delivery is one piece of an item's delivered work.
type delivery struct {
	// Key identifies it in what was reported: the pull request's URL, or
	// "merged:<repo>".
	Key string
	// Line is its line in the comment.
	Line string
}

// sameSite reports whether link is an http(s) URL on web's scheme and host
// (the tracker's site).
func sameSite(link, web string) bool {
	u, err := url.Parse(link)
	w, err2 := url.Parse(web)
	return err == nil && err2 == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Scheme == w.Scheme &&
		strings.EqualFold(u.Host, w.Host) && u.User == nil && strings.HasPrefix(u.Path, "/")
}

// deliveredWork is an item's delivered work from its tasks: their pull
// requests on the tracker's site (linkOK; others are left out) and, for a
// task merged without one, its repository.
func deliveredWork(tasks []TaskView, linkOK func(string) bool) []delivery {
	var out []delivery
	seen := map[string]bool{}
	for _, t := range tasks {
		var d delivery
		switch {
		case t.PullRequest != "":
			if !linkOK(t.PullRequest) {
				continue
			}
			d = delivery{Key: t.PullRequest, Line: "- " + t.PullRequest}
		case t.Merged:
			where := t.Repo
			if where == "" {
				where = "the active folder"
			}
			d = delivery{Key: "merged:" + t.Repo, Line: "- " + where + ": merged without a pull request"}
		default:
			continue
		}
		if !seen[d.Key] {
			seen[d.Key] = true
			out = append(out, d)
		}
	}
	return out
}

// unreported are the deliveries not in what was reported.
func unreported(work []delivery, done Reported) []delivery {
	var out []delivery
	for _, d := range work {
		if !slices.Contains(done.Work, d.Key) {
			out = append(out, d)
		}
	}
	return out
}

// reportComment is the comment for item id's delivered work, at most
// maxReportLines lines.
func reportComment(id string, work []delivery) string {
	lines := []string{fmt.Sprintf("Done with Flint (project item %s):", id)}
	for i, d := range work {
		if len(lines) == maxReportLines-1 && i < len(work)-1 {
			lines = append(lines, fmt.Sprintf("- and %d more", len(work)-i))
			break
		}
		lines = append(lines, d.Line)
	}
	return strings.Join(lines, "\n")
}

// remember adds a report to rs, dropping the oldest of the project's past
// maxReportedItems.
func (rs reports) remember(folder, id string, work []delivery, at time.Time) {
	if rs[folder] == nil {
		rs[folder] = map[string]Reported{}
	}
	cur := rs[folder][id]
	for _, d := range work {
		if !slices.Contains(cur.Work, d.Key) {
			cur.Work = append(cur.Work, d.Key)
		}
	}
	cur.At = at
	rs[folder][id] = cur
	for len(rs[folder]) > maxReportedItems {
		oldest, when := "", time.Time{}
		for k, v := range rs[folder] {
			if oldest == "" || v.At.Before(when) {
				oldest, when = k, v.At
			}
		}
		delete(rs[folder], oldest)
	}
}

// pruneProjects drops the reports of projects that are not known (keep)
// once more than maxLinkedProjects have some.
func (rs reports) pruneProjects(keep func(folder string) bool) {
	if len(rs) <= maxLinkedProjects {
		return
	}
	for folder := range rs {
		if !keep(folder) {
			delete(rs, folder)
		}
	}
}
