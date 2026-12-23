package workflows

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"flint/internal/agent"
	"flint/internal/feature"
)

// The repositories of a run that starts in several (docs/design/workflows.md,
// "One run across several repositories"): which folders, what each is
// called, and what the steps' repos and repo resolve to.

// checkedRepo is one repository of a checked run.
type checkedRepo struct {
	// name is the display name; aliases are every name a step may use for it.
	name    string
	aliases []string
	// dir is the folder the run was asked for, checkout its repository's top.
	dir, checkout string
}

// repoSlug turns a folder's or a remote's name into a repository name:
// lowercase, characters outside [a-z0-9-] become dashes, at most maxRepoName.
func repoSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > maxRepoName {
		out = strings.Trim(out[:maxRepoName], "-")
	}
	if out == "" {
		return "repo"
	}
	return out
}

// remoteSlug is the last part of a remote's URL without .git, as a
// repository name ("git@github.com:acme/api.git" → "api"); "" when it has
// none.
func remoteSlug(url string) string {
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	url = strings.TrimSuffix(url, ".git")
	if i := strings.LastIndexAny(url, "/:"); i >= 0 {
		url = url[i+1:]
	}
	if url == "" {
		return ""
	}
	return repoSlug(url)
}

// newCheckedRepo names a repository: project is the project's name for it
// ("" when the run did not come from a project item), repo what the host
// knows of the checkout.
func newCheckedRepo(project, dir string, repo feature.Repository) checkedRepo {
	cr := checkedRepo{dir: dir, checkout: repo.Root}
	folder := repoSlug(path.Base(strings.ReplaceAll(repo.Root, `\`, "/")))
	var remote string
	for _, u := range repo.Remotes {
		if s := remoteSlug(u); s != "" {
			if remote == "" {
				remote = s
			}
			cr.aliases = append(cr.aliases, s)
		}
	}
	if project != "" {
		cr.name = project
		cr.aliases = []string{project}
		return cr
	}
	cr.name = cmp.Or(remote, folder)
	cr.aliases = append(cr.aliases, folder)
	return cr
}

// resolveRepos matches the steps' repository names against the run's
// repositories and returns the steps with display names; a run in one
// repository (len(repos) == 1) gets the keys dropped, so it is the run it
// always was. The errors say what to change.
func resolveRepos(steps []Step, repos []checkedRepo) ([]Step, error) {
	for i, a := range repos {
		for _, b := range repos[i+1:] {
			if a.name == b.name {
				return nil, fmt.Errorf("two repositories of this run are called %s (%s and %s): name them differently, for example by their project's repository names", a.name, a.checkout, b.checkout)
			}
		}
	}
	names := make([]string, len(repos))
	for i, r := range repos {
		names[i] = r.name
	}
	find := func(s Step, n string) (string, error) {
		var hit []int
		for i, r := range repos {
			if r.name == n || slices.Contains(r.aliases, n) {
				hit = append(hit, i)
			}
		}
		switch len(hit) {
		case 0:
			return "", fmt.Errorf("step %s works in %s, which this run does not work in: its repositories are %s", s.Title, n, strings.Join(names, ", "))
		case 1:
			return repos[hit[0]].name, nil
		}
		return "", fmt.Errorf("%s names two of this run's repositories: %s and %s", n, repos[hit[0]].checkout, repos[hit[1]].checkout)
	}
	out := slices.Clone(steps)
	for i, s := range out {
		if len(s.Repos) > 0 {
			resolved := make([]string, 0, len(s.Repos))
			for _, n := range s.Repos {
				name, err := find(s, n)
				if err != nil {
					return nil, err
				}
				if slices.Contains(resolved, name) {
					return nil, fmt.Errorf("step %s names %s twice (two names of one repository)", s.Title, name)
				}
				resolved = append(resolved, name)
			}
			out[i].Repos = resolved
		}
		if s.Repo != "" {
			name, err := find(s, s.Repo)
			if err != nil {
				return nil, err
			}
			out[i].Repo = name
		}
		if len(repos) == 1 {
			out[i].Repos, out[i].Repo = nil, ""
		} else if s.Kind == KindReview && len(out[i].Repos) == 0 {
			// A review reads one repository: without repos it is the lead's.
			out[i].Repos = []string{repos[0].name}
		} else if s.builtin && s.Repo == "" {
			// So does a built-in's script step, which cannot name one.
			out[i].Repo = repos[0].name
		}
	}
	return out, nil
}

// checkRepoSteps makes the checks that only a run across several
// repositories has: a script step says where it runs, a review step reads
// one repository, and a step that works in several is taken by an agent
// that can work in several folders.
func (a *API) checkRepoSteps(steps []Step, repos []checkedRepo, runAgent string) error {
	if len(repos) < 2 {
		return nil
	}
	names := make([]string, len(repos))
	for i, r := range repos {
		names[i] = r.name
	}
	for _, s := range steps {
		switch s.Kind {
		case KindScript:
			if s.Repo == "" {
				return fmt.Errorf("step %s: say which repository it runs in: repo: %s", s.Title, strings.Join(names, " or repo: "))
			}
		case KindReview:
			if len(s.Repos) != 1 {
				return fmt.Errorf("step %s: a review reads one repository of this run: say which, repos: %s (one review step each)", s.Title, strings.Join(names, " or repos: "))
			}
		case KindAgent:
			if len(s.Repos) == 1 {
				continue
			}
			who := cmp.Or(s.Agent, runAgent)
			c, err := a.host.ChatModel(who, s.Agent, "")
			if err != nil {
				return fmt.Errorf("step %s: %w", s.Title, err)
			}
			if c.Engine != string(agent.Claude) {
				where := "every repository of the run"
				if len(s.Repos) > 1 {
					where = strings.Join(s.Repos, " and ")
				}
				return fmt.Errorf("step %s works in %s, but %s runs on %s, which cannot work in several folders at once: give the step repos: with one repository, or another agent",
					s.Title, where, who, cmp.Or(c.Engine, "a custom agent"))
			}
		}
	}
	return nil
}
