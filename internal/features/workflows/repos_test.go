package workflows

import (
	"reflect"
	"strings"
	"testing"

	"flint/internal/feature"
)

// repoWorkflow is the example of docs/design/workflows.md, "One run across
// several repositories".
const repoWorkflow = `## Plan

Write PLAN.md: the endpoint in api and its caller in web.

## Implement api
repos: api

Implement the endpoint described in PLAN.md. Commit.

## Implement web
repos: web, api

Call the new endpoint from web; api is there to read. Commit in web.

## Test api
type: script
run: test
repo: api
parallel: tests
on-fail: Implement api

## Test web
type: script
run: test
repo: web
parallel: tests
on-fail: Implement web

## Review web
type: review
repos: web
on-fail: Implement web

## Approve
type: gate
`

func TestParseRepoKeys(t *testing.T) {
	w, err := Parse("w", []byte(repoWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, s := range w.Steps {
		got[s.ID] = append(append([]string{}, s.Repos...), s.Repo)
	}
	want := map[string][]string{
		"plan": {""}, "implement-api": {"api", ""}, "implement-web": {"web", "api", ""},
		"test-api": {"api"}, "test-web": {"web"}, "review-web": {"web", ""}, "approve": {""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("repos and repo = %v, want %v", got, want)
	}
	// The same configuration in two repositories is one group; the same in one is not.
	if _, err := Resolve(w, func(string) (Workflow, bool) { return Workflow{}, false }); err != nil {
		t.Errorf("the same run in two repositories of a group: %v", err)
	}
}

func TestParseRefusesRepoKeys(t *testing.T) {
	const head = "## Plan\n\nplan\n\n"
	long := strings.Repeat("a", 41)
	var eleven []string
	for i := range 11 {
		eleven = append(eleven, "r"+string(rune('a'+i)))
	}
	cases := []struct{ name, body, err string }{
		{"repos on a script", "## T\ntype: script\nrun: t\nrepos: api\n", "a script step runs in one repository: use repo"},
		{"repo on an agent step", "## A\nrepo: api\n\na\n", "use repos"},
		{"repo on a review", "## R\ntype: review\nrepo: api\n", "use repos"},
		{"repos on a gate", "## G\ntype: gate\nrepos: api\n", "a gate step has no repos"},
		{"repo on a gate", "## G\ntype: gate\nrepo: api\n", "a gate step has no repo"},
		{"repos on a workflow step", "## W\ntype: workflow\nworkflow: x\nrepos: api\n", "a workflow step has no repos"},
		{"upper case", "## A\nrepos: Api\n\na\n", "is not one"},
		{"a path", "## A\nrepos: ../x\n\na\n", "is not one"},
		{"empty", "## A\nrepos:\n\na\n", "is not one"},
		{"empty item", "## A\nrepos: api,\n\na\n", "is not one"},
		{"too long", "## A\nrepos: " + long + "\n\na\n", "is not one"},
		{"twice", "## A\nrepos: api, api\n\na\n", "names api twice"},
		{"eleven", "## A\nrepos: " + strings.Join(eleven, ", ") + "\n\na\n", "more than 10"},
		{"repo not a name", "## T\ntype: script\nrun: t\nrepo: a b\n", "repo needs the name of a repository"},
		{"same run, same repo", "## T\ntype: script\nrun: t\nrepo: api\nparallel: x\n\n## T2\ntype: script\nrun: t\nrepo: api\nparallel: x\n", `two steps of the group "x" run t in api`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, err := Parse("w", []byte(head+c.body))
			if err == nil {
				_, err = Resolve(w, func(string) (Workflow, bool) { return Workflow{}, false })
			}
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("err = %v, want %q", err, c.err)
			}
		})
	}
	w, err := Parse("w", []byte("## Plan\nrepos: api\n\nplan\n"))
	if err == nil {
		_, err = Resolve(w, func(string) (Workflow, bool) { return Workflow{}, false })
	}
	if err == nil || !strings.Contains(err.Error(), "the first step works in every repository") {
		t.Errorf("repos on the first step: %v", err)
	}
}

func TestResolveKeepsRepoKeysOfSubWorkflows(t *testing.T) {
	sub, err := Parse("sub", []byte("## Do\nrepos: web\n\ndo\n\n## Check\ntype: script\nrun: t\nrepo: web\n"))
	if err != nil {
		t.Fatal(err)
	}
	top, err := Parse("top", []byte("## Plan\n\nplan\n\n## Inner\ntype: workflow\nworkflow: sub\n"))
	if err != nil {
		t.Fatal(err)
	}
	steps, err := Resolve(top, func(n string) (Workflow, bool) { return sub, n == "sub" })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(steps[1].Repos, []string{"web"}) || steps[2].Repo != "web" {
		t.Errorf("steps %+v", steps)
	}
}

// A file without the keys parses to the same steps (nil fields).
func TestStepWithoutRepoKeys(t *testing.T) {
	w, err := Parse("w", []byte("## Plan\n\nplan\n\n## Test\ntype: script\nrun: t\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range w.Steps {
		if s.Repos != nil || s.Repo != "" {
			t.Errorf("step %+v", s)
		}
	}
}

func TestRepoSlugAndRemoteSlug(t *testing.T) {
	for _, c := range []struct{ in, slug string }{
		{"api", "api"}, {"Acme API", "acme-api"}, {"my_repo.v2", "my-repo-v2"}, {"---", "repo"}, {strings.Repeat("a", 60), strings.Repeat("a", 40)},
	} {
		if got := repoSlug(c.in); got != c.slug {
			t.Errorf("repoSlug(%q) = %q, want %q", c.in, got, c.slug)
		}
	}
	for _, c := range []struct{ url, want string }{
		{"git@github.com:acme/api.git", "api"}, {"https://github.com/acme/Web/", "web"}, {"https://github.com/acme/x.y.git", "x-y"}, {"", ""},
	} {
		if got := remoteSlug(c.url); got != c.want {
			t.Errorf("remoteSlug(%q) = %q, want %q", c.url, got, c.want)
		}
	}
}

func TestResolveRepos(t *testing.T) {
	repo := func(project, root string, remotes ...string) checkedRepo {
		return newCheckedRepo(project, root, feature.Repository{Root: root, Remotes: remotes})
	}
	api := repo("", "/src/acme-api", "git@github.com:acme/api.git")
	web := repo("", "/src/web")
	steps := []Step{
		{ID: "a", Title: "A", Kind: KindAgent}, {ID: "b", Title: "B", Kind: KindAgent, Repos: []string{"api", "web"}},
		{ID: "c", Title: "C", Kind: KindScript, Run: "t", Repo: "acme-api"},
	}
	if api.name != "api" || web.name != "web" {
		t.Fatalf("names %q %q", api.name, web.name)
	}
	cases := []struct {
		name  string
		repos []checkedRepo
		steps []Step
		want  string // the first step's Repos after, or the error
	}{
		{"remote and folder names both match", []checkedRepo{api, web}, steps, ""},
		{"a project's name", []checkedRepo{repo("backend", "/src/x"), repo("frontend", "/src/y")}, []Step{{Title: "S", Kind: KindAgent, Repos: []string{"backend"}}}, ""},
		{"unknown", []checkedRepo{api, web}, []Step{{Title: "T", Kind: KindScript, Repo: "mobile"}}, "step T works in mobile, which this run does not work in: its repositories are api, web"},
		{"ambiguous", []checkedRepo{repo("", "/src/api", "https://h/x/api.git"), repo("", "/src/old-api", "https://h/y/api.git")}, []Step{{Title: "T", Kind: KindAgent, Repos: []string{"api"}}}, "two repositories of this run are called api"},
		{"one name for two", []checkedRepo{repo("a", "/src/a"), repo("b", "/src/b")}, []Step{{Title: "T", Kind: KindAgent, Repos: []string{"a", "a"}}}, "names a twice"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := resolveRepos(c.steps, c.repos)
			if c.want != "" {
				if err == nil || !strings.Contains(err.Error(), c.want) {
					t.Fatalf("err = %v, want %q", err, c.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_ = got
		})
	}
	got, err := resolveRepos(steps, []checkedRepo{api, web})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got[1].Repos, []string{"api", "web"}) || got[2].Repo != "api" {
		t.Errorf("resolved %+v", got)
	}
	// Names in a run in one repository: a matching one is dropped, another is refused.
	one, err := resolveRepos([]Step{{Title: "S", Kind: KindAgent, Repos: []string{"api"}}}, []checkedRepo{api})
	if err != nil || one[0].Repos != nil {
		t.Errorf("one repository: %+v, %v", one, err)
	}
	if _, err := resolveRepos([]Step{{Title: "S", Kind: KindAgent, Repos: []string{"web"}}}, []checkedRepo{api}); err == nil || !strings.Contains(err.Error(), "its repositories are api") {
		t.Errorf("a name the one repository does not answer to: %v", err)
	}
	// A name that matches by remote in one repository and folder in another.
	if _, err := resolveRepos([]Step{{Title: "S", Kind: KindAgent, Repos: []string{"api"}}}, []checkedRepo{repo("", "/src/acme-api", "git@h:a/api.git"), repo("", "/src/api", "git@h:z/zeta.git")}); err == nil || !strings.Contains(err.Error(), "names two of this run's repositories") {
		t.Errorf("ambiguous: %v", err)
	}
}
