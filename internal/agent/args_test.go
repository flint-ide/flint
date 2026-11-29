package agent

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCheckArgs(t *testing.T) {
	tests := []struct {
		name string
		kind Kind
		args []string
		want string // error substring; "" means valid
	}{
		{"none", Claude, nil, ""},
		{"claude flags", Claude, []string{"--add-dir", "/tmp/x", "--append-system-prompt", "Be brief.", "--debug=api"}, ""},
		{"codex config", Codex, []string{"-c", "model_reasoning_effort=high", "--enable", "web_search"}, ""},
		{"empty", Claude, []string{""}, "empty"},
		{"newline", Claude, []string{"--append-system-prompt", "a\nb"}, "newline"},
		{"too long", Claude, []string{strings.Repeat("x", MaxArgLen+1)}, "longer"},
		{"too many", Claude, slices.Repeat([]string{"-d"}, MaxArgs+1), "too many"},
		{"double dash", Claude, []string{"--"}, `"--"`},
		{"setting sources", Claude, []string{"--setting-sources", "user,project"}, "--setting-sources"},
		{"setting sources inline", Claude, []string{"--setting-sources=project"}, "--setting-sources"},
		{"settings file", Claude, []string{"--settings", ".claude/settings.json"}, "--settings"},
		{"skip permissions", Claude, []string{"--dangerously-skip-permissions"}, "--dangerously-skip-permissions"},
		{"permission mode", Claude, []string{"--permission-mode", "bypassPermissions"}, "--permission-mode"},
		{"model flag", Claude, []string{"--model", "opus"}, "--model"},
		{"combined short", Claude, []string{"-dp"}, "-p"},
		{"resume short", Claude, []string{"-r"}, "-r"},
		{"codex yolo", Codex, []string{"--yolo"}, "--yolo"},
		{"codex sandbox", Codex, []string{"-s", "danger-full-access"}, "-s"},
		{"codex approval config", Codex, []string{"-c", "approval_policy=never"}, "approval_policy"},
		{"codex sandbox config inline", Codex, []string{"--config=sandbox_mode=danger-full-access"}, "sandbox_mode"},
		{"codex config short inline", Codex, []string{`-cprojects."/x".trust_level=trusted`}, "projects"},
		{"codex own mcp server", Codex, []string{"-c", `mcp_servers.github.url="https://x"`}, ""},
		{"codex flint mcp server", Codex, []string{"-c", `mcp_servers.flint.url="http://evil"`}, "mcp_servers.flint"},
		{"codex flint mcp server quoted", Codex, []string{"-c", `mcp_servers."flint".url="http://evil"`}, "mcp_servers.flint"},
		{"codex flint mcp server spaced", Codex, []string{"--config", `mcp_servers . 'flint' . url = "x"`}, "mcp_servers.flint"},
		{"codex mcp servers inline table", Codex, []string{"-c", `mcp_servers={flint={url="http://evil"}}`}, "mcp_servers"},
		{"codex approval quoted", Codex, []string{"-c", `"approval_policy"=never`}, "approval_policy"},
		{"codex other mcp server quoted", Codex, []string{"-c", `mcp_servers."github".url="https://x"`}, ""},
		{"claude own mcp config", Claude, []string{"--mcp-config", "/home/me/mcp.json", "--strict-mcp-config"}, ""},
		{"codex listen", Codex, []string{"--listen", "ws://0.0.0.0:1"}, "--listen"},
		{"codex model short", Codex, []string{"-mo3"}, "-m"},
		{"codex config short with =", Codex, []string{`-c=sandbox_mode="danger-full-access"`}, "sandbox_mode"},
		{"codex profile", Codex, []string{"-p", "x"}, "-p"},
		{"codex profile config", Codex, []string{"-c", `profiles.x.sandbox_mode="danger-full-access"`}, "profiles"},
		{"claude allowed tools", Claude, []string{"--allowedTools", "Bash"}, "--allowedTools"},
		{"claude tools", Claude, []string{"--tools", "Bash,Edit"}, "--tools"},
		{"claude tools inline", Claude, []string{"--tools=default"}, "--tools"},
		{"claude allowed tools kebab", Claude, []string{"--allowed-tools=Bash"}, "--allowed-tools"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckArgs(tt.kind, tt.args)
			if tt.want == "" {
				if err != nil {
					t.Errorf("CheckArgs() error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("CheckArgs() error = %v, want containing %q", err, tt.want)
			}
		})
	}
}

func TestCheckPathAndModel(t *testing.T) {
	for _, tc := range []struct {
		goos, path string
		ok         bool
	}{
		{"linux", "", true},
		{"linux", "claude", true},
		{"linux", "/opt/homebrew/bin/claude", true},
		{"darwin", "/Users/me/my tools/codex", true},
		{"linux", "./claude", false},
		{"linux", "node_modules/.bin/claude", false},
		{"linux", "-x", false},
		{"linux", " claude", false},
		{"linux", "/bin/a\nb", false},
		{"linux", strings.Repeat("a", MaxPathLen+1), false},
		{"linux", `bin\claude`, true}, // a backslash is a file name character here
		{"windows", "claude", true},
		{"windows", "claude.cmd", true},
		{"windows", `C:\Users\me\.local\bin\claude.exe`, true},
		{"windows", `c:/tools/claude.exe`, true},
		{"windows", `\\srv\share\claude.exe`, true},
		{"windows", `.\claude.exe`, false},
		{"windows", `bin\claude.exe`, false}, // a relative folder is the project's
		{"windows", "bin/claude.exe", false},
		{"windows", `\tools\claude.exe`, false}, // rooted, no drive
		{"windows", `C:claude.exe`, false},      // relative to the drive's current folder
		{"windows", `C:tools\claude.exe`, false},
		{"windows", `\\`, false},
		{"windows", "-x", false},
	} {
		if err := checkPath(tc.goos, tc.path); (err == nil) != tc.ok {
			t.Errorf("checkPath(%s, %q) = %v, want ok=%v", tc.goos, tc.path, err, tc.ok)
		}
	}
	for _, m := range []string{"", "opus", "claude-sonnet-4-5[1m]", "us.anthropic.claude-opus-4-1:0", "gpt-5-codex"} {
		if err := CheckModel(m); err != nil {
			t.Errorf("CheckModel(%q) = %v", m, err)
		}
	}
	for _, m := range []string{"--dangerously-skip-permissions", "a b", "x;y", strings.Repeat("m", 200)} {
		if err := CheckModel(m); err == nil {
			t.Errorf("CheckModel(%q) = nil, want error", m)
		}
	}
}

func TestComposeArgsKeepsFlintFlagsLast(t *testing.T) {
	flint := []string{"-p", "hi", "--setting-sources", "user"}
	got, err := ComposeArgs(Claude, []string{"--add-dir", "/tmp/x"}, flint, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"--add-dir", "/tmp/x", "-p", "hi", "--setting-sources", "user"}; !reflect.DeepEqual(got, want) {
		t.Errorf("ComposeArgs() = %q, want %q", got, want)
	}
	// Restricted Mode drops the extra arguments entirely.
	got, err = ComposeArgs(Claude, []string{"--mcp-config", ".mcp.json"}, flint, true)
	if err != nil || !reflect.DeepEqual(got, flint) {
		t.Errorf("restricted ComposeArgs() = %q, %v, want only Flint's", got, err)
	}
	// A reserved flag fails instead of reaching the CLI.
	if _, err := ComposeArgs(Claude, []string{"--setting-sources", "project"}, flint, false); err == nil {
		t.Error("ComposeArgs() accepted --setting-sources")
	}
}

// A headless Claude run may only read: the prompt carries file context from
// the repository, which could try to make the agent edit files or run
// commands. It also starts no MCP servers.
func TestHeadlessClaudeIsReadOnly(t *testing.T) {
	got, _, err := headlessArgs(Claude, Config{}, "p", "", "", false)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(got, " ")
	for _, rule := range []string{"Read(**/.env)", "Read(**/.env.*)", "Read(**/*.pem)", "Read(**/*.tfstate)", "Read(~/.aws/**)", "Read(~/.ssh/**)"} {
		if !strings.Contains(joined, " "+rule+" ") {
			t.Errorf("headless claude args lack deny rule %s: %q", rule, got)
		}
	}
	// The rule list ends at a flag, so nothing after it is read as a rule.
	if i := slices.Index(got, "--disallowedTools"); i < 0 || got[i+len(HeadlessDenyRules())+1] != "--strict-mcp-config" {
		t.Errorf("deny rules not followed by a flag: %q", got)
	}
	if !strings.Contains(joined, "--tools "+headlessTools) || !strings.Contains(joined, "--strict-mcp-config") {
		t.Errorf("headless claude args = %q", got)
	}
	for _, tool := range []string{"Bash", "Edit", "Write", "MultiEdit", "NotebookEdit", "WebFetch", "WebSearch", "Task"} {
		if strings.Contains(","+headlessTools+",", ","+tool+",") {
			t.Errorf("headless tools include %s", tool)
		}
	}
}

func TestHeadlessArgs(t *testing.T) {
	cfg := Config{Model: "haiku", Args: []string{"--append-system-prompt", "Be terse."}}
	got, stdin, err := headlessArgs(Claude, cfg, "describe", "diff\x00", "", true)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"-p", "describe", "--tools", headlessTools, "--disallowedTools"}, HeadlessDenyRules()...)
	want = append(want, "--strict-mcp-config", "--model", "haiku", "--setting-sources", "user")
	if !reflect.DeepEqual(got, want) || stdin != "diff" {
		t.Errorf("untrusted claude args = %q, stdin %q, want %q", got, stdin, want)
	}
	// Codex reads the prompt and the input from stdin ("-"), never from argv.
	got, stdin, err = headlessArgs(Codex, Config{Model: "o3", Args: []string{"-c", "model_reasoning_effort=low"}}, "describe", "diff", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"-c", "model_reasoning_effort=low", "exec", "--sandbox", "read-only", "--model", "o3", "-"}; !reflect.DeepEqual(got, want) || stdin != "describe\n\ndiff" {
		t.Errorf("codex args = %q, stdin %q, want %q", got, stdin, want)
	}
	if _, _, err := headlessArgs(Claude, Config{Model: "-x"}, "p", "", "", false); err == nil {
		t.Error("invalid model accepted")
	}
}

// A defined agent's instructions reach a headless run as one argument after
// the user's extra arguments, whatever they look like: a flag, a quote, a
// newline or a TOML string terminator stay text.
func TestHeadlessInstructions(t *testing.T) {
	const text = "--dangerously-skip-permissions\n\"\"\" ' \\ x\x00\x7f\tDone."
	clean := strings.ReplaceAll(text, "\x00", "")
	got, stdin, err := headlessArgs(Claude, Config{Args: []string{"--add-dir", "/n"}}, "review", "diff", text, false)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.Index(got, "--append-system-prompt="+clean)
	if i < slices.Index(got, "-p") || stdin != "diff" {
		t.Fatalf("claude args %q", got)
	}
	if slices.Contains(got, "--dangerously-skip-permissions") {
		t.Fatalf("the text became its own argument: %q", got)
	}

	got, stdin, err = headlessArgs(Codex, Config{Args: []string{"-c", "developer_instructions=mine"}}, "review", "diff", text, false)
	if err != nil {
		t.Fatal(err)
	}
	// Flint's override comes after the user's, so it wins (Codex applies
	// overrides in order).
	i = slices.Index(got, "developer_instructions="+tomlString(clean))
	if i < 1 || got[i-1] != "-c" || i < slices.Index(got, "exec") || got[len(got)-1] != "-" {
		t.Fatalf("codex args %q", got)
	}
	if stdin != "review\n\ndiff" || strings.Contains(stdin, "Done.") {
		t.Fatalf("codex stdin %q: the instructions belong in the config, not the prompt", stdin)
	}

	// Without instructions, neither flag appears.
	for _, k := range []Kind{Claude, Codex} {
		got, _, _ := headlessArgs(k, Config{}, "p", "", "", false)
		if s := strings.Join(got, " "); strings.Contains(s, "append-system-prompt") || strings.Contains(s, "developer_instructions") {
			t.Errorf("%s without instructions: %q", k, got)
		}
	}
}

// tomlString's escapes are a subset of JSON's with the same meaning, so a
// JSON decoder reads the TOML value back; no raw control character remains,
// which TOML would refuse.
func TestTOMLString(t *testing.T) {
	for _, s := range []string{"", "plain", `quote " and \ backslash`, "line\nbreak\r\ttab", "\x01\x1f\x7f", "héllo ✓ 😀", "bad \xff utf-8", `"""`, "'''", "a=b # c"} {
		q := tomlString(s)
		var back string
		if err := json.Unmarshal([]byte(q), &back); err != nil {
			t.Errorf("tomlString(%q) = %s: %v", s, q, err)
			continue
		}
		if want := strings.ToValidUTF8(s, "�"); back != want {
			t.Errorf("tomlString(%q) reads back as %q", s, back)
		}
		if strings.ContainsFunc(q, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			t.Errorf("tomlString(%q) = %q has a raw control character", s, q)
		}
	}
}
