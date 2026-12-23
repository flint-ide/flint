package githubtest

import (
	"fmt"
	"net/http"
	"time"
)

// Build is the CI of one commit, set by a test (SetBuild): one GitHub Actions
// run with its jobs, and optionally another service's status.
type Build struct {
	SHA, Branch string
	RunID       int
	Jobs        []BuildJob
	// Status is a commit status of another service ("" for none): "failure".
	Status string
}

// BuildJob is one job of a Build; its Step failed when Conclusion says so.
type BuildJob struct {
	ID   int
	Name string
	// Conclusion is "" while the job runs.
	Conclusion string
	Step       string
	Log        []string
}

// SetBuild sets the CI of b.SHA, replacing what it was.
func (f *Fake) SetBuild(b Build) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range f.builds {
		if f.builds[i].SHA == b.SHA {
			f.builds[i] = b
			return
		}
	}
	f.builds = append(f.builds, b)
}

// SetPull adds or changes an open pull request of the scenario's repository
// for branch, with its head commit; state is "OPEN" or "CLOSED".
func (f *Fake) SetPull(number int, branch, headSHA, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.pull(number)
	if p == nil {
		p = &pull{Number: number, Title: "Task " + branch, Author: Login, HeadOwner: Owner}
		f.pulls = append(f.pulls, p)
	}
	p.Head, p.HeadSHA, p.State = branch, headSHA, state
}

func (f *Fake) build(match func(Build) bool) (Build, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.builds {
		if match(b) {
			return b, true
		}
	}
	return Build{}, false
}

func (f *Fake) buildJob(id int) (Build, BuildJob, bool) {
	var job BuildJob
	b, ok := f.build(func(b Build) bool {
		for _, j := range b.Jobs {
			if j.ID == id {
				job = j
				return true
			}
		}
		return false
	})
	return b, job, ok
}

// buildRoute answers the requests about a Build; false for any other.
func (f *Fake) buildRoute(w http.ResponseWriter, r *http.Request, parts []string) bool {
	ofSHA := func(sha string) (Build, bool) { return f.build(func(b Build) bool { return b.SHA == sha }) }
	switch {
	case match(parts, "commits", "*", "check-runs"):
		b, ok := ofSHA(parts[1])
		if !ok {
			return false
		}
		runs := []any{}
		for _, j := range b.Jobs {
			run := f.buildJobJSON(b, j)
			run["details_url"], run["check_suite"] = run["html_url"], map[string]any{"id": b.RunID}
			runs = append(runs, run)
		}
		f.answer(w, r, map[string]any{"total_count": len(runs), "check_runs": runs})
	case match(parts, "commits", "*", "status"):
		b, ok := ofSHA(parts[1])
		if !ok {
			return false
		}
		statuses := []any{}
		if b.Status != "" {
			statuses = append(statuses, map[string]any{"context": "deploy/preview", "state": b.Status, "target_url": "https://deploy.example/1"})
		}
		f.answer(w, r, map[string]any{"sha": b.SHA, "statuses": statuses})
	case match(parts, "actions", "runs") && r.URL.Query().Get("head_sha") != "":
		b, ok := ofSHA(r.URL.Query().Get("head_sha"))
		if !ok {
			return false
		}
		f.answer(w, r, map[string]any{"workflow_runs": []any{map[string]any{"id": b.RunID, "name": "CI", "check_suite_id": b.RunID}}})
	case match(parts, "actions", "runs", "#"), match(parts, "actions", "runs", "#", "jobs"):
		b, ok := f.build(func(b Build) bool { return b.RunID == atoi(parts[2]) })
		if !ok {
			return false
		}
		if len(parts) == 4 {
			jobs := []any{}
			for _, j := range b.Jobs {
				jobs = append(jobs, f.buildJobJSON(b, j))
			}
			f.answer(w, r, map[string]any{"total_count": len(jobs), "jobs": jobs})
			return true
		}
		f.answer(w, r, map[string]any{
			"id": b.RunID, "name": "CI", "display_title": "Task " + b.Branch, "head_branch": b.Branch, "head_sha": b.SHA, "event": "pull_request",
			"run_attempt": 1, "html_url": fmt.Sprintf("%s/actions/runs/%d", f.RepoURL(), b.RunID),
		})
	case match(parts, "actions", "jobs", "#"), match(parts, "actions", "jobs", "#", "logs"):
		b, j, ok := f.buildJob(atoi(parts[2]))
		if !ok {
			return false
		}
		if len(parts) == 4 {
			http.Redirect(w, r, fmt.Sprintf("%s/logs/%d?sig=fake-signature", f.LogBase, j.ID), http.StatusFound)
			return true
		}
		f.answer(w, r, f.buildJobJSON(b, j))
	default:
		return false
	}
	return true
}

// buildStart is when the one step of every BuildJob ran.
var buildStart = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

func (f *Fake) buildJobJSON(b Build, j BuildJob) map[string]any {
	status, conclusion := "completed", any(j.Conclusion)
	if j.Conclusion == "" {
		status, conclusion = "in_progress", nil
	}
	return map[string]any{
		"id": j.ID, "run_id": b.RunID, "name": j.Name, "status": status, "conclusion": conclusion,
		"html_url": fmt.Sprintf("%s/actions/runs/%d/job/%d", f.RepoURL(), b.RunID, j.ID),
		"steps": []any{map[string]any{"name": j.Step, "status": status, "conclusion": conclusion, "number": 2,
			"started_at": buildStart.Format(time.RFC3339), "completed_at": buildStart.Add(time.Minute).Format(time.RFC3339)}},
	}
}

// rawLog is the job's log as GitHub serves it: a timestamp on every line.
func (j BuildJob) rawLog() string {
	out := ""
	for _, l := range j.Log {
		out += buildStart.Add(time.Second).Format("2006-01-02T15:04:05.0000000Z") + " " + l + "\n"
	}
	return out
}
