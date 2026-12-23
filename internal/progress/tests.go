package progress

import (
	"regexp"

	as "flint/internal/agentsession"
	"flint/internal/testrun"
)

// testRe finds a command that runs tests, where a command starts. A script of
// the project's own under another name is not recognised: nothing is said of
// it then.
var testRe = regexp.MustCompile(`(?:^|[;&|(]\s*)(?:\w+=\S*\s+)*(?:time\s+)?(?:` +
	`go test|cargo (?:test|nextest)|dotnet test|swift test|mix test|deno test|bun (?:run )?test|node (?:\S+ )*--test` +
	`|(?:npm|pnpm|yarn)(?: run)?(?: -\S+)* (?:t|test)|(?:npx |pnpm (?:exec )?|yarn )?(?:jest|vitest|mocha|playwright test)` +
	`|(?:python3? -m |uv run |poetry run )?pytest|python3? -m unittest|tox|nox|(?:bundle exec )?rspec|(?:\./)?(?:vendor/bin/)?phpunit` +
	`|(?:\./)?gradlew?(?: \S+)* test|(?:\./)?mvnw?(?: \S+)* (?:test|verify)|(?:make|just|task) (?:test|check)|ctest|bazel test` +
	`)(?:$|[\s:;&|)])`)

// maxNames are the failed tests TestRun names.
const maxNames = 3

// TestRun reports whether c ran tests, whether they failed, and the first
// tests that did, as the runner's output names them.
func TestRun(c Call) (ran, failed bool, names []string) {
	if c.Kind != as.ToolExecute || !testRe.MatchString(c.Input) {
		return false, false, nil
	}
	// A pipe (| tail) hides the exit code; the output still names them.
	failures := testrun.Failures(c.Output)
	for _, f := range failures[:min(len(failures), maxNames)] {
		names = append(names, short(f.Name))
	}
	return true, c.Failed || len(failures) > 0, names
}
