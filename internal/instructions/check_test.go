package instructions

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// repository makes a git repository with these files.
func repository(t *testing.T, files map[string]string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	for name, content := range files {
		write(t, dir, name, content)
	}
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T, dir string) *Repo {
	t.Helper()
	r, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	return r
}

var sample = map[string]string{
	".gitignore":                "dist/\n*.log\n",
	"Makefile":                  "BIN := x\n.PHONY: ghost\ntest lint: deps\n\tgo test ./...\ndeps:\n",
	"Taskfile.yml":              "version: '3'\ntasks:\n  build:\n    aliases: [b]\n    cmds:\n      - task: gen\n  \"gen\":\n    cmds: []\n",
	"frontend/package.json":     `{"scripts": {"typecheck": "tsc", "test:unit": "node --test"}}`,
	"frontend/src/store/git.ts": "",
	"cmd/tool/main.go":          "",
	"internal/redact/redact.go": "",
	"docs/guide.md":             "",
	"docs/own page.md":          "",
	"scripts/release.sh":        "",
	"packages/web/lib/store.ts": "",
	"packages/web/AGENTS.md":    "",
	"lib/deep.ts":               "",
}

func TestCheck(t *testing.T) {
	r := open(t, repository(t, sample))
	for _, tc := range []struct {
		name, text string
		want       []string // "line from-to kind text"
	}{
		{"paths that are there", "`docs/guide.md`, `./docs/guide.md:12`, `cmd/tool/`, `frontend/src/store/git`, `docs/guide.md#L3-L9`", nil},
		{"paths that are gone", "See `docs/old.md` and `frontend/src/api/client.ts:10`.", []string{"1 5-16 path docs/old.md", "1 23-52 path frontend/src/api/client.ts:10"}},
		{"columns are UTF-16", "→ 🚀 `docs/old.md`", []string{"1 6-17 path docs/old.md"}},
		{"names in a package", "`internal/redact.Leak`, `internal/redact/Leak`", nil},
		{"relative to a package", "`lib/store.ts`, `src/store/git.ts`", nil},
		{"not a path of this repository", "`origin/main`, `application/json`, `docs/rename-things`, `site/extensions/protocol.md`, `github.com/a/b`, `/etc/hosts`, `~/x/y.md`, `../docs/x.md`, `.git/config/x`", nil},
		{"globs and placeholders", "`docs/*.md`, `docs/<name>.md`, `docs/{a,b}.md`, `docs/…`, `docs/foo.md`, `docs/your-page.md`, `internal/.../x.go`, `docs/$X.md`", nil},
		{"what a build makes", "`frontend/dist`, `frontend/dist/index.html`, `docs/build.log`", nil},
		{"examples, and what is gone or to be made", "For example `docs/old.md`.\nCreate `docs/new.md`.\n`docs/old.md` was removed.\n`docs/old.md` does not exist.", nil},
		{"targets, scripts and tasks that are there", "`make test`, `make -j4 lint deps`, `npm run typecheck`, `pnpm run test:unit`, `task build`, `task b`, `wails3 task gen`", nil},
		{"targets, scripts and tasks that are gone", "Run `make fmt`, `npm run build`, `npm test`, `task deploy` or `wails3 task ghost`.",
			[]string{"1 10-13 command fmt", "1 25-30 command build", "1 38-42 command test", "1 51-57 command deploy", "1 75-80 command ghost"}},
		{"a phony name is no target", "`make ghost`", []string{"1 6-11 command ghost"}},
		{"commands that say little", "`make`, `make -C frontend x`, `make bin/tool`, `make V=1 NAMES=\"a b\" test`, `npm run -w web x`, `npm install`, `task --list`, `task ns:x`, `make $T`", nil},
		{"another program's task", "`gh task list` shows them; `task show` one.", nil},
		{"go packages", "`go run ./cmd/tool ./cmd/not-looked-at`, `go test ./...`, `go test -run X ./internal/redact/...`, `go build -o ./cmd/out ./cmd/tool`", nil},
		{"go packages that are gone", "`go run ./cmd/web`, `go vet ./internal/redact ./internal/git/...`", []string{"1 8-17 path ./cmd/web", "1 46-60 path ./internal/git"}},
		{"a shell block", "```bash\n# make sure\n$ make fmt && ./scripts/gone.sh\n(cd frontend && npm run typecheck)\nbash scripts/release.sh; bash scripts/old.sh\n```",
			[]string{"3 7-10 command fmt", "3 14-31 path ./scripts/gone.sh", "5 30-44 path scripts/old.sh"}},
		{"a block goes elsewhere", "```sh\ncd frontend\nnode src/store/git.ts\ncd ../../other\nmake fmt\n```\n`make fmt`", []string{"7 6-9 command fmt"}},
		{"other blocks", "```\nmake fmt\n```\n~~~go\n// `docs/old.md`\n```\n~~~\n", nil},
		{"links", "[a](docs/guide.md#x), [b](docs/own%20page.md), [c](https://x.y/z.md), [d](#here), [`e`](docs/gone.md \"T\"), [f](mailto:a@b.c)\n[g]: docs/lost.md\n@docs/guide.md and @docs/missing.md, @someone",
			[]string{"1 88-100 link docs/gone.md", "2 5-17 link docs/lost.md", "3 20-35 link docs/missing.md"}},
		{"a link in code", "`[a](docs/gone.md)`", nil},
		{"Windows line ends", "`docs/old.md`\r\n`docs/old.md`\r\n", []string{"1 1-12 path docs/old.md", "2 1-12 path docs/old.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found, err := r.Check(context.Background(), "AGENTS.md", tc.text)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, f := range found {
				got = append(got, fmt.Sprintf("%d %d-%d %s %s", f.Line, f.From, f.To, f.Kind, f.Text))
				if f.Message == "" {
					t.Errorf("no message: %+v", f)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

// Nothing is said about names that come from somewhere that isn't read.
func TestCheckOfOpenRunners(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no runner files":     {"README.md": ""},
		"an included file":    {"Makefile": "include rules.mk\ntest:\n", "Taskfile.yml": "includes:\n  a:\n    flatten: true\n", "package.json": "{"},
		"names from patterns": {"Makefile": "%-image:\n", "Taskfile.yml": "tasks:\n  test-*:\n"},
	} {
		r := open(t, repository(t, files))
		got, err := r.Check(context.Background(), "AGENTS.md", "`make x`, `npm run x`, `task x`")
		if err != nil || len(got) != 0 {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
}

func TestCheckLimits(t *testing.T) {
	r := open(t, repository(t, sample))
	got, err := r.Check(context.Background(), "AGENTS.md", strings.Repeat("`docs/old.md`\n", MaxFindings+50))
	if err != nil || len(got) != MaxFindings {
		t.Errorf("%d findings, %v", len(got), err)
	}
	if _, err := r.Check(context.Background(), "AGENTS.md", strings.Repeat("x", MaxFileSize+1)); err == nil {
		t.Error("a file past the limit was read")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := open(t, r.Dir()).Check(ctx, "AGENTS.md", "`make fmt`"); err == nil {
		t.Error("a cancelled check answered")
	}
}

// A submodule that isn't checked out, and a link out of the repository, say nothing.
func TestCheckOfWhatCantBeSeen(t *testing.T) {
	dir := repository(t, sample)
	if err := os.MkdirAll(filepath.Join(dir, "third_party", "wails"), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "`third_party/wails/v3/README.md`"
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "shared")); err == nil {
		text += ", `shared/x/y.md`"
	}
	got, err := open(t, dir).Check(context.Background(), "AGENTS.md", text)
	if err != nil || len(got) != 0 {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestFiles(t *testing.T) {
	dir := repository(t, sample)
	write(t, dir, ".gitignore", "CLAUDE.local.md\nvendor/\n")
	for _, f := range []string{"CLAUDE.md", "CLAUDE.local.md", "vendor/x/AGENTS.md", ".claude/rules/go/tests.md", ".claude/rules/x.txt", ".flint/agents/reviewer.md", "docs/agents.md"} {
		write(t, dir, f, "")
	}
	want := []string{".claude/rules/go/tests.md", ".flint/agents/reviewer.md", "CLAUDE.local.md", "CLAUDE.md", "packages/web/AGENTS.md"}
	r := open(t, filepath.Join(dir, "docs")) // any folder of the repository
	got, err := r.Files(context.Background())
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Files = %q, %v", got, err)
	}
	// Without ripgrep the listing doesn't know .gitignore.
	r.all = append(r.all, "CLAUDE.local.md", "vendor/x/AGENTS.md")
	if got, err := r.Files(context.Background()); err != nil || !slices.Equal(got, want) {
		t.Errorf("Files of a listing with ignored files = %q, %v", got, err)
	}
}
