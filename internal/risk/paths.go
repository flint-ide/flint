package risk

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	as "flint/internal/agentsession"
)

// area is a kind of sensitive path.
type area struct {
	name string
	// words match a whole word of any part of the path (authStore.ts has
	// "auth"), except in tests, prose and pictures.
	words []string
	// globs match like an agent's scope (agentsession.MatchScope).
	globs []string
}

// dependencies is the area of manifests, lock files and installed packages.
const dependencies = "dependencies"

// The areas whose files run by themselves, without anyone starting them: what
// an unattended loop leaves to the user (docs/design/ci-repair.md).
const (
	AreaCI    = "CI and builds"
	AreaTools = "what tools and agents run or read"
)

// areas are the built-in sensitive paths.
var areas = []area{
	{name: AreaCI, globs: []string{
		".github/workflows", ".github/actions", ".gitlab-ci.yml", ".circleci", ".buildkite", ".travis.yml", "Jenkinsfile",
		"azure-pipelines.yml", "bitbucket-pipelines.yml", "Dockerfile", "Dockerfile.*", "*.dockerfile", "*.tf", "CODEOWNERS",
	}},
	{name: dependencies, globs: []string{
		"go.mod", "go.sum", "go.work", "go.work.sum", "vendor", "node_modules", "package.json", "package-lock.json", "npm-shrinkwrap.json",
		"yarn.lock", "pnpm-lock.yaml", "pnpm-workspace.yaml", "bun.lock", "bun.lockb", ".npmrc", ".yarnrc.yml", "Cargo.toml", "Cargo.lock",
		"requirements*.txt", "pyproject.toml", "setup.py", "setup.cfg", "poetry.lock", "uv.lock", "Pipfile", "Pipfile.lock",
		"Gemfile", "Gemfile.lock", "composer.json", "composer.lock", "pom.xml", "build.gradle", "build.gradle.kts", "gradle.lockfile", "*.csproj", "packages.lock.json",
	}},
	{name: AreaTools, globs: []string{
		"CLAUDE.md", "AGENTS.md", ".claude", ".codex", ".cursor", ".mcp.json", ".flint", ".vscode", ".husky", ".pre-commit-config.yaml",
		".envrc", ".env", ".env.*", ".gitattributes", ".gitignore", ".gitmodules",
	}},
	{name: "authentication and permissions", words: []string{
		"auth", "authn", "authz", "authentication", "authenticator", "authorization", "authorizer", "oauth", "oidc", "saml", "sso", "jwt", "login", "signin",
		"password", "passwords", "credential", "credentials", "permission", "permissions", "acl", "rbac", "secret", "secrets", "keyring",
	}},
	{name: "cryptography", words: []string{
		"crypto", "cryptography", "cipher", "encrypt", "encryption", "decrypt", "decryption", "tls", "certificate", "certificates", "signing",
	}},
	{name: "data migrations", words: []string{"migration", "migrations", "migrate"}, globs: []string{"alembic", "schema.sql", "schema.prisma"}},
}

// Sensitivity names what makes a path sensitive, "" when nothing does. custom
// are the user's globs: one adds a path, with "!" in front it takes one out,
// built-in ones included.
func Sensitivity(file string, custom []string) string {
	if file == "" {
		return ""
	}
	match := func(glob string) bool { return as.MatchScope([]string{glob}, file) }
	if slices.ContainsFunc(custom, func(g string) bool { not, ok := strings.CutPrefix(g, "!"); return ok && match(not) }) {
		return ""
	}
	for _, a := range areas {
		if slices.ContainsFunc(a.globs, match) || len(a.words) > 0 && hasWord(file, a.words) {
			return a.name
		}
	}
	for _, g := range custom {
		if !strings.HasPrefix(g, "!") && match(g) {
			return "a path of your settings (" + g + ")"
		}
	}
	return ""
}

// prose are files whose name says what they are about, not what they do.
var prose = []string{".md", ".mdx", ".txt", ".rst", ".adoc", ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".ico"}

func hasWord(file string, words []string) bool {
	if IsTest(file) || slices.Contains(prose, strings.ToLower(path.Ext(file))) {
		return false
	}
	return slices.ContainsFunc(pathWords(file), func(w string) bool { return slices.Contains(words, w) })
}

// pathWords are the lower-case words of a path: "src/userAuth_store.ts" is
// src, user, auth, store, ts. A run of capitals is one word (OAuth is oauth).
func pathWords(file string) []string {
	var out []string
	var word []rune
	end := func() {
		if len(word) > 0 {
			out = append(out, strings.ToLower(string(word)))
		}
		word = nil
	}
	runes := []rune(file)
	for i, r := range runes {
		if !unicode.IsLetter(r) {
			end()
			continue
		}
		if unicode.IsUpper(r) && i > 0 && unicode.IsLower(runes[i-1]) {
			end()
		}
		word = append(word, r)
	}
	end()
	return out
}

var testName = regexp.MustCompile(`(^|/)([^/]*_test\.(go|py|rb|dart|exs)|test_[^/]*\.py|conftest\.py|[^/]*\.(test|spec)\.[cm]?[jt]sx?|[^/]*_spec\.rb|[^/]*Tests?\.(java|kt|cs|swift|php|scala))$|(^|/)__tests__/`)

// IsTest: the file holds tests, by its name.
func IsTest(file string) bool { return testName.MatchString(file) }

// IsDependency: the file says which packages a project uses, or is part of one.
func IsDependency(file string) bool {
	i := slices.IndexFunc(areas, func(a area) bool { return a.name == dependencies })
	return as.MatchScope(areas[i].globs, file)
}

// apiFile: the file is the description of an interface other programs use.
func apiFile(file string) bool {
	return as.MatchScope([]string{"*.proto", "*.graphql", "*.graphqls", "*.thrift", "openapi.*", "swagger.*", "*.d.ts"}, file)
}

func generatedPath(file string) bool {
	return as.MatchScope([]string{
		"*.pb.go", "*.pb.gw.go", "*_pb2.py", "*_pb2.pyi", "*_pb2_grpc.py", "*_pb.ts", "*_pb.js", "*_gen.go", "zz_generated*", "*_generated.*", "*.generated.*",
		"*.g.dart", "*.g.cs", "*.min.js", "*.min.css", "*.js.map", "*.css.map",
	}, file)
}

// generatedHeader is Go's convention and what other generators commonly write.
var generatedHeader = regexp.MustCompile(`(?i)(\bcode generated\b.*do not edit|\b(automatically |auto-?)generated\b|@generated\b)`)

// headerBytes is how much of a file a header is looked for in.
const headerBytes = 1024

// generatedBefore: the file was generated code before the change and still is.
// Only the text and name from before count, since the agent wrote the new ones;
// a header that is gone means the file is maintained by hand now.
func generatedBefore(file, before, after string) bool {
	marked := func(text string) bool { return generatedHeader.MatchString(text[:min(len(text), headerBytes)]) }
	if marked(before) {
		return marked(after)
	}
	return generatedPath(file)
}
