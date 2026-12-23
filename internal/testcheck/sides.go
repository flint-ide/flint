package testcheck

import (
	"path"
	"slices"
	"strings"

	as "flint/internal/agentsession"
	"flint/internal/risk"
)

// supportGlobs are the files and folders tests use besides the test files
// themselves (risk.IsTest): data, snapshots, stand-ins, helpers and the
// runners' settings.
var supportGlobs = []string{
	"testdata", "fixtures", "__fixtures__", "__mocks__", "__snapshots__", "*.snap", "test", "tests", "e2e",
	"testutil", "testutils", "testhelper", "testhelpers", "testkit", "testsupport", "test_helpers", "test_utils", "test-utils",
	"jest.config.*", "jest.setup.*", "vitest.config.*", "vitest.setup.*", "vitest.workspace.*", "setupTests.*", "pytest.ini", "pytest.toml", "tox.ini",
}

// kept reports whether a changed file stays as the task has it when the
// change is taken out: it belongs to the tests, or says which packages are
// installed (they are the task's, whatever the file says).
func kept(file string) bool {
	if risk.IsTest(file) || risk.IsDependency(file) || as.MatchScope(supportGlobs, file) {
		return true
	}
	// Go's convention for a package of stand-ins: http/httptest.
	dir := path.Dir(file)
	return path.Ext(file) == ".go" && path.Base(dir) == path.Base(path.Dir(dir))+"test"
}

// proseExts are files whose change no test is expected to notice: with
// nothing else to put back there is nothing to check.
var proseExts = []string{".md", ".mdx", ".rst", ".adoc"}

func prose(file string) bool { return slices.Contains(proseExts, strings.ToLower(path.Ext(file))) }
