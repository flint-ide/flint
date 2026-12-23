package agentblame

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/feature"
	"flint/internal/git"
)

const (
	// lookupTimeout bounds one question about a file's commits.
	lookupTimeout = 30 * time.Second
	// maxHashes bounds the commits of one question.
	maxHashes = 20000
	// maxRewritten bounds the commits compared by what they change in one
	// question, the newest first.
	maxRewritten = 200
	// maxKnownChanges bounds the ids kept in memory.
	maxKnownChanges = 20000
)

// API is agent blame for the window.
type API struct {
	host  feature.Host
	store *store

	mu sync.Mutex
	// changes are the change ids already read, by commit ("" for none).
	changes map[string]string
}

// Origin is what Flint recorded about a commit.
type Origin struct {
	Agent string `json:"agent"`
	Chat  string `json:"chat"`
	// Task and Title are the agent task, "" for a chat in a folder.
	Task  string `json:"task,omitempty"`
	Title string `json:"title,omitempty"`
	// Run, Workflow and Step are the workflow run and its step.
	Run      string `json:"run,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Step     string `json:"step,omitempty"`
	// At is when the commit was made, unix seconds.
	At int64 `json:"at"`
	// Prompt is the message the agent was answering, redacted and cut.
	Prompt string `json:"prompt,omitempty"`
	// Original is set when the commit asked about is a later copy: the same
	// change as this commit, which a rebase or a cherry-pick wrote again.
	Original string `json:"original,omitempty"`
	// Gate is the workflow step at which the user approved the run after
	// the commit, ApprovedAt when (unix seconds); "" when they have not, or
	// when Flint no longer has the run.
	Gate       string `json:"gate,omitempty"`
	ApprovedAt int64  `json:"approvedAt,omitempty"`
}

// Origins is what Flint knows about some commits.
type Origins struct {
	// Since is the time of the first commit recorded in the repository,
	// unix seconds; 0 when there is none.
	Since int64 `json:"since"`
	// Commits are the origins by full hash. A commit that has none may be
	// anyone's.
	Commits map[string]Origin `json:"commits"`
}

// Origins says, for those of the commits (full hashes) that Flint saw an
// agent make in the repository of the file at path, which chat made them.
func (a *API) Origins(path string, hashes []string) (Origins, error) {
	ctx, cancel := context.WithTimeout(a.context(), lookupTimeout)
	defer cancel()
	repo, err := git.Open(ctx, filepath.Dir(path))
	if err != nil {
		return Origins{}, err
	}
	return a.origins(ctx, repo, hashes)
}

func (a *API) context() context.Context {
	if ctx := a.host.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func (a *API) origins(ctx context.Context, repo *git.Repo, hashes []string) (Origins, error) {
	if len(hashes) > maxHashes {
		return Origins{}, fmt.Errorf("too many commits (%d)", len(hashes))
	}
	known, err := a.store.read(repo.CommonDir)
	if err != nil {
		return Origins{}, err
	}
	found := Origins{Since: known.first, Commits: map[string]Origin{}}
	if len(known.byCommit) == 0 {
		return found, nil
	}
	var rest []string
	for _, h := range hashes {
		if r, ok := known.byCommit[h]; ok {
			found.Commits[h] = a.origin(r)
		} else {
			rest = append(rest, h)
		}
	}
	changes, err := a.changeIDs(ctx, repo, rest, known.first)
	if err != nil {
		return Origins{}, err
	}
	for h, change := range changes {
		if r, ok := known.byChange[change]; ok {
			o := a.origin(r)
			o.Original = r.Commit
			found.Commits[h] = o
		}
	}
	return found, nil
}

// agentCommits is the Instance.AgentCommits hook.
func (a *API) agentCommits(ctx context.Context, repo *git.Repo, hashes []string) (map[string]bool, error) {
	found, err := a.origins(ctx, repo, hashes)
	if err != nil {
		return nil, err
	}
	made := make(map[string]bool, len(found.Commits))
	for h := range found.Commits {
		made[h] = true
	}
	return made, nil
}

func (a *API) origin(r Record) Origin {
	o := Origin{
		Agent: r.Agent, Chat: r.Chat, Task: r.Task, Title: r.Title,
		Run: r.Run, Workflow: r.Workflow, Step: r.Step, At: r.At, Prompt: r.Prompt,
	}
	if run, ok := a.host.ChatRun(r.Chat); ok && run.ID == r.Run {
		for _, gate := range run.Approvals {
			if gate.At >= r.At {
				o.Gate, o.ApprovedAt = gate.Step, gate.At
				break
			}
		}
	}
	return o
}

// changeIDs names the changes of the commits made since the first record: an
// older commit is no copy of a recorded one. A rebase gives its copies a new
// time.
func (a *API) changeIDs(ctx context.Context, repo *git.Repo, hashes []string, since int64) (map[string]string, error) {
	ids := map[string]string{}
	var unread []string
	a.mu.Lock()
	for _, h := range hashes {
		if id, ok := a.changes[h]; !ok {
			unread = append(unread, h)
		} else if id != "" {
			ids[h] = id
		}
	}
	a.mu.Unlock()
	if len(unread) == 0 {
		return ids, nil
	}
	infos, err := repo.CommitInfos(ctx, unread)
	if err != nil {
		return nil, err
	}
	recent := newest(infos, since, maxRewritten)
	read, err := repo.ChangeIDs(ctx, recent, maxDiff)
	if err != nil {
		return nil, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.changes == nil || len(a.changes) > maxKnownChanges {
		a.changes = map[string]string{}
	}
	for _, h := range recent {
		a.changes[h] = read[h]
		if read[h] != "" {
			ids[h] = read[h]
		}
	}
	return ids, nil
}

// Clear deletes every record.
func (a *API) Clear() error {
	if err := a.store.clear(); err != nil {
		return fmt.Errorf("clear agent blame: %w", err)
	}
	a.host.Emit(eventChanged)
	return nil
}

// newest are the hashes of the commits not older than since, the latest
// first, at most max.
func newest(infos map[string]git.CommitInfo, since int64, max int) []string {
	var hashes []string
	for h, info := range infos {
		if info.Time >= since {
			hashes = append(hashes, h)
		}
	}
	slices.SortFunc(hashes, func(a, b string) int {
		return cmp.Or(cmp.Compare(infos[b].Time, infos[a].Time), strings.Compare(a, b))
	})
	return hashes[:min(len(hashes), max)]
}
