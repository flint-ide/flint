package workflows

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"flint/internal/agenttask"
)

// The keys repos and repo (docs/design/workflows.md, "One run across several
// repositories"). Each is optional; a file without them parses to the steps
// it always did and runs in one repository as before.

// MaxRepos bounds the repositories of one run and of one repos key.
const MaxRepos = agenttask.MaxJoint

// maxRepoName bounds a repository name, in bytes.
const maxRepoName = 40

// repoName is the form of a repository's name: the pattern of a project's
// repository names.
var repoName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// validRepoName reports whether s can name a repository of a run.
func validRepoName(s string) bool { return repoName.MatchString(s) }

// setRepos reads repos (a list) and repo (one name).
func (s *Step) setRepos(key, value string) error {
	if key == "repo" {
		if !validRepoName(value) {
			return fmt.Errorf("repo needs the name of a repository (lowercase letters, digits and dashes, at most %d characters)", maxRepoName)
		}
		s.Repo = value
		return nil
	}
	var names []string
	for n := range strings.SplitSeq(value, ",") {
		n = strings.TrimSpace(n)
		switch {
		case !validRepoName(n):
			return fmt.Errorf("repos needs repository names separated by commas (lowercase letters, digits and dashes, at most %d characters): %q is not one", maxRepoName, n)
		case slices.Contains(names, n):
			return fmt.Errorf("repos names %s twice", n)
		}
		names = append(names, n)
	}
	if len(names) > MaxRepos {
		return fmt.Errorf("repos names %d repositories, more than %d", len(names), MaxRepos)
	}
	s.Repos = names
	return nil
}

// checkRepos refuses the keys on the kinds they mean nothing for.
func (s Step) checkRepos() error {
	var errs []error
	switch s.Kind {
	case KindScript:
		if len(s.Repos) > 0 {
			errs = append(errs, errors.New("a script step runs in one repository: use repo"))
		}
	case KindAgent, KindReview:
		if s.Repo != "" {
			errs = append(errs, fmt.Errorf("a %s step works in repositories: use repos", s.Kind))
		}
	default:
		if len(s.Repos) > 0 {
			errs = append(errs, fmt.Errorf("a %s step has no repos", s.Kind))
		}
		if s.Repo != "" {
			errs = append(errs, fmt.Errorf("a %s step has no repo", s.Kind))
		}
	}
	return errors.Join(errs...)
}

// stepRepoNames are the repository names step s names (repos, or repo).
func (s Step) stepRepoNames() []string {
	if s.Repo != "" {
		return []string{s.Repo}
	}
	return s.Repos
}
