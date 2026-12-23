package agentblame

import (
	"context"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/agentsession"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/pathcmp"
)

const (
	// maxCommands bounds the commands followed at once.
	maxCommands = 500
	// maxJobs bounds the ended commands waiting to be looked at.
	maxJobs = 64
	// keepEnded is how long an ended command is remembered, for a commit
	// Flint itself made while it ran.
	keepEnded = 10 * time.Second
	// clockSlack allows for commit times being whole seconds.
	clockSlack = 2 * time.Second
	// jobTimeout bounds the git commands for one ended command.
	jobTimeout = 30 * time.Second
	// maxDiff bounds the changes read to name them.
	maxDiff = 32 << 20

	eventChanged = "agentblame:changed" // a commit got a record
)

// observer ties commits to chats: it notes how long HEAD's log is when an
// agent starts a command in a folder and when the command ended, and looks
// at the commits logged in between.
type observer struct {
	host  feature.Host
	store *store
	now   func() time.Time
	jobs  chan job

	mu       sync.Mutex
	chats    map[string]*turn // the chats with a running turn
	commands []*command
}

// turn is a chat's running turn.
type turn struct{ prompt string }

// command is a shell command an agent runs, or ran a moment ago.
type command struct {
	id   string
	by   Record // who runs it: all but the commit
	text string // its title and input, to see whether it commits
	logs []span

	started, ended time.Time // ended is zero while it runs
}

// span is the part of a work tree's HEAD log written while a command ran.
type span struct {
	log, dir string
	branch   string
	task     string
	title    string
	from, to int64 // to is meaningful once the command ended
}

// job is one ended command's span to look at.
type job struct {
	span
	by             Record
	started, ended time.Time
	// others are the spans of other chats' commits in the same log.
	others []span
}

func newObserver(h feature.Host, s *store) *observer {
	return &observer{host: h, store: s, now: time.Now, jobs: make(chan job, maxJobs), chats: map[string]*turn{}}
}

func (o *observer) on() bool { return Section.Get(o.host.Settings()).Enabled }

// chatEvent follows the chats' turns and commands.
func (o *observer) chatEvent(e feature.ChatEvent) {
	o.mu.Lock()
	defer o.mu.Unlock()
	switch e.Event.Kind {
	case agentsession.KindTurnStart:
		if o.on() {
			o.chats[e.Chat] = &turn{prompt: e.Prompt}
		}
	case agentsession.KindTurnEnd:
		for _, c := range o.commands {
			if c.by.Chat == e.Chat && c.ended.IsZero() {
				o.end(c)
			}
		}
		delete(o.chats, e.Chat)
	case agentsession.KindToolCall, agentsession.KindToolCallUpdate:
		// Outside a turn a tool call is a resumed chat's replayed history.
		if t := o.chats[e.Chat]; t != nil && e.Event.ToolCall != nil {
			o.toolCall(e, t, *e.Event.ToolCall)
		}
	}
	o.forget()
}

func (o *observer) toolCall(e feature.ChatEvent, t *turn, call agentsession.ToolCall) {
	i := slices.IndexFunc(o.commands, func(c *command) bool { return c.by.Chat == e.Chat && c.id == call.ID })
	if i < 0 {
		if call.Kind != agentsession.ToolExecute || len(o.commands) >= maxCommands {
			return
		}
		c := &command{id: call.ID, by: Record{Chat: e.Chat, Agent: e.Agent, Prompt: t.prompt}, started: o.now()}
		for _, task := range e.Tasks {
			c.watch(span{dir: task.Worktree, branch: task.Branch, task: task.ID, title: task.Title})
		}
		if len(e.Tasks) == 0 {
			c.watch(span{dir: e.Cwd})
		}
		o.commands = append(o.commands, c)
		i = len(o.commands) - 1
	}
	c := o.commands[i]
	if !c.ended.IsZero() {
		return
	}
	if len(c.text) < 64<<10 {
		c.text += call.Title + "\n" + call.Input + "\n"
	}
	if call.Status == agentsession.StatusCompleted || call.Status == agentsession.StatusFailed {
		o.end(c)
	}
}

func (c *command) watch(s span) {
	if s.log = git.HeadLog(s.dir); s.log == "" {
		return
	}
	if s.from = size(s.log); s.from >= 0 {
		c.logs = append(c.logs, s)
	}
}

func size(path string) int64 {
	info, err := os.Lstat(path)
	if err != nil {
		return -1
	}
	return info.Size()
}

// commits says whether the command's own text speaks of a commit. It only
// narrows what is recorded: someone else's commit made while an agent's tests
// run is not the agent's.
func (c *command) commits() bool { return strings.Contains(strings.ToLower(c.text), "commit") }

// end closes the command and queues the commits made while it ran.
func (o *observer) end(c *command) {
	c.ended = o.now()
	for i := range c.logs {
		s := &c.logs[i]
		s.to = size(s.log)
		if s.to <= s.from || !c.commits() {
			continue
		}
		j := job{span: *s, by: c.by, started: c.started, ended: c.ended}
		for _, other := range o.commands {
			if other.by.Chat == c.by.Chat || !other.commits() {
				continue
			}
			for _, theirs := range other.logs {
				if !pathcmp.Same(theirs.log, s.log) {
					continue
				}
				if other.ended.IsZero() {
					theirs.to = s.to // still running: everything so far
				}
				if theirs.from < s.to && theirs.to > s.from {
					j.others = append(j.others, theirs)
				}
			}
		}
		select {
		case o.jobs <- j:
		default:
			log.Print("agentblame: too many commands at once, a commit is not recorded")
		}
	}
}

// forget drops the commands nothing asks about any more: ended a while ago,
// and before every running one started.
func (o *observer) forget() {
	oldest := o.now().Add(-keepEnded)
	for _, c := range o.commands {
		if c.ended.IsZero() && c.started.Before(oldest) {
			oldest = c.started
		}
	}
	o.commands = slices.DeleteFunc(o.commands, func(c *command) bool { return !c.ended.IsZero() && c.ended.Before(oldest) })
}

// committed notes a commit Flint made for the user while an agent's command
// ran in some folder, so it is never taken for the agent's.
func (o *observer) committed(dir, hash string) {
	o.mu.Lock()
	o.forget()
	busy := len(o.commands) > 0
	o.mu.Unlock()
	if !busy {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	repo, err := git.Open(ctx, dir)
	if err == nil {
		err = o.store.add(repo.CommonDir, Record{Commit: hash, User: true})
	}
	if err != nil {
		log.Printf("agentblame: %v", err)
	}
}

// run looks at the ended commands one by one until ctx ends.
func (o *observer) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-o.jobs:
			n, err := o.record(ctx, j)
			if err != nil && ctx.Err() == nil {
				log.Printf("agentblame: %v", err)
			}
			if n > 0 {
				o.host.Emit(eventChanged)
			}
		}
	}
}

// record stores the commits of j that Flint is sure about, and says how many.
func (o *observer) record(ctx context.Context, j job) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, jobTimeout)
	defer cancel()
	commits, err := git.HeadCommits(j.log, j.from, j.to)
	commits = slices.DeleteFunc(commits, func(c git.HeadCommit) bool {
		return slices.ContainsFunc(j.others, func(s span) bool { return c.At >= s.from && c.At < s.to })
	})
	if err != nil || len(commits) == 0 {
		return 0, err
	}
	repo, err := git.Open(ctx, j.dir)
	if err != nil {
		return 0, err
	}
	hashes := make([]string, len(commits))
	for i, c := range commits {
		hashes[i] = c.Hash
	}
	infos, err := repo.CommitInfos(ctx, hashes)
	if err != nil {
		return 0, err
	}
	changes, err := repo.ChangeIDs(ctx, hashes, maxDiff)
	if err != nil {
		return 0, err
	}
	known, err := o.store.read(repo.CommonDir)
	if err != nil {
		return 0, err
	}
	who := j.by
	who.Task, who.Title, who.Branch = j.task, j.title, j.branch
	if run, ok := o.host.ChatRun(who.Chat); ok {
		who.Run, who.Workflow, who.Step = run.ID, run.Workflow, run.Step
	}
	var records []Record
	ours := map[string]bool{}
	for _, c := range commits {
		info, ok := infos[c.Hash]
		at := time.Unix(info.Time, 0)
		switch {
		case !ok, at.Before(j.started.Add(-clockSlack)), at.After(j.ended.Add(clockSlack)):
			continue // the log names a commit that wasn't made then
		case c.Amend:
			// It holds what the commit it replaced held: an agent's only
			// when that one was.
			if _, theirs := known.byCommit[c.Before]; !theirs && !ours[c.Before] {
				continue
			}
		case len(info.Parents) > 1, len(info.Parents) == 1 && info.Parents[0] != c.Before:
			continue
		}
		ours[c.Hash] = true
		r := who
		r.Commit, r.Change, r.At = c.Hash, changes[c.Hash], info.Time
		records = append(records, r)
	}
	return len(records), o.store.add(repo.CommonDir, records...)
}
