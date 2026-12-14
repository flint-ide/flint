package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sandbox"
)

// extension writes a folder with a manifest and, when script is set, a shell
// script as its program.
func extension(t *testing.T, manifestJSON, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "flint-extension.json"), []byte(manifestJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	if script != "" {
		if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const panelManifest = `{"contract":2,"id":"test.ext","name":"T","version":"0.1.0","run":{"command":"run.sh"},
  "activation":["onView:test.ext.p"],
  "contributes":{"panels":[{"id":"test.ext.p","title":"P","icon":"files","order":1,"view":"list"}]}}`

// A tiny extension in shell: answers initialize and view/resolve with a
// fixed reply (resolve), then shutdown.
func shellExtension(resolve string) string {
	return `while IFS= read -r line; do
  id=$(printf '%s' "$line" | grep -o '"id":[0-9][0-9]*' | head -n 1 | cut -d: -f2)
  case "$line" in
    *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"capabilities":{}}}\n' "$id" ;;
    *'"method":"view/resolve"'*) printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" '` + resolve + `' ;;
    *'"method":"shutdown"'*) printf '{"jsonrpc":"2.0","id":%s,"result":null}\n' "$id"; exit 0 ;;
  esac
done
`
}

const setManifest = `{"contract":2,"id":"test.ext","name":"T","version":"0.1.0","run":{"command":"run.sh"},
  "permissions":["workspace.read"],
  "contributes":{"decorationSets":[{"id":"test.ext.marks","title":"Marks","globs":["*.txt"]}]}}`

// decorating answers initialize and shutdown, publishes publish (the params
// of editor/setDecorations, with %s for the path) when a file opens, and
// answers editor/action with action.
func decorating(publish, action string) string {
	return `while IFS= read -r line; do
  id=$(printf '%s' "$line" | grep -o '"id":[0-9][0-9]*' | head -n 1 | cut -d: -f2)
  case "$line" in
    *'"method":"initialize"'*) printf '{"jsonrpc":"2.0","id":%s,"result":{"capabilities":{}}}\n' "$id" ;;
    *'"method":"editor/opened"'*)
      path=$(printf '%s' "$line" | grep -o '"path":"[^"]*"' | head -n 1 | cut -d'"' -f4)
      printf '{"jsonrpc":"2.0","method":"editor/setDecorations","params":` + publish + `}\n' "$path" ;;
    *'"method":"editor/action"'*) printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" '` + action + `' ;;
    *'"method":"shutdown"'*) printf '{"jsonrpc":"2.0","id":%s,"result":null}\n' "$id"; exit 0 ;;
  esac
done
`
}

func TestCheckDecorationSets(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell extensions")
	}
	good := `{"set":"test.ext.marks","path":"%s","version":1,"decorations":[{"kind":"gutter","line":1}]}`
	for name, tc := range map[string]struct {
		manifest, script, want string
	}{
		"good":               {setManifest, decorating(good, `"result":{"edits":[]}`), ""},
		"no quick fixes":     {setManifest, decorating(good, `"error":{"code":-32601,"message":"method not found"}`), ""},
		"foreign set":        {setManifest, decorating(strings.Replace(good, "test.ext.marks", "other.ext.marks", 1), `"result":{}`), "editor/setDecorations"},
		"another file":       {setManifest, decorating(strings.Replace(good, "%s", "%s.bak", 1), `"result":{}`), "editor/setDecorations"},
		"bad edits":          {setManifest, decorating(good, `"result":{"edits":[{"line":0,"text":"x"}]}`), "editor/action"},
		"no answer":          {setManifest, "read -r line; echo nope; sleep 5\n", "decoration set test.ext.marks"},
		"without permission": {strings.Replace(setManifest, `"workspace.read"`, ``, 1), decorating(good, `"result":{}`), "manifest"},
	} {
		t.Run(name, func(t *testing.T) {
			r := check(extension(t, tc.manifest, tc.script))
			got := strings.Join(r.problems, "\n")
			if tc.want == "" && got != "" {
				t.Errorf("problems:\n%s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("problems %q, want one with %q", got, tc.want)
			}
		})
	}
}

func TestSampleFile(t *testing.T) {
	for _, tc := range []struct {
		set  manifest.DecorationSet
		want string
	}{
		{manifest.DecorationSet{Extensions: []string{".md"}}, "extcheck.md"},
		{manifest.DecorationSet{Globs: []string{"Dockerfile*"}}, "Dockerfileextcheck"},
		{manifest.DecorationSet{Globs: []string{"*.test.t?"}}, "extcheck.test.tx"},
		{manifest.DecorationSet{Languages: []string{"ruby", "python"}}, "extcheck.py"},
		{manifest.DecorationSet{Languages: []string{"ruby"}}, ""},
		{manifest.DecorationSet{Globs: []string{"[a-c]*"}}, ""},
	} {
		if got := sampleFile(tc.set); got != tc.want {
			t.Errorf("sampleFile(%+v) = %q, want %q", tc.set, got, tc.want)
		}
	}
}

func TestCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell extensions")
	}
	for name, tc := range map[string]struct {
		manifest, script, want string
	}{
		"good":                 {panelManifest, shellExtension(`"result":{"kind":"list","items":[{"id":"1","label":"one"}]}`), ""},
		"message view is fine": {panelManifest, shellExtension(`"result":{"kind":"message","text":"Sign in first."}`), ""},
		"bad manifest":         {`{"contract":2,"id":"Bad Id","name":"T","version":"1"}`, "", "manifest"},
		"no program":           {panelManifest, "", "manifest"},
		"resolve error":        {panelManifest, shellExtension(`"error":{"code":-32603,"message":"boom"}`), "view/resolve"},
		"wrong view kind":      {panelManifest, shellExtension(`"result":{"kind":"tree","items":[]}`), "list panel"},
		"not json-rpc":         {panelManifest, "echo hello; sleep 5\n", "panel test.ext.p"},
		"unknown contribution": {strings.Replace(panelManifest, `"contributes":{`, `"contributes":{"fileMenu":[],`, 1), shellExtension(`"result":{"kind":"list","items":[]}`), "doesn't offer"},
	} {
		t.Run(name, func(t *testing.T) {
			r := check(extension(t, tc.manifest, tc.script))
			got := strings.Join(r.problems, "\n")
			if tc.want == "" && got != "" {
				t.Errorf("problems:\n%s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("problems %q, want one with %q", got, tc.want)
			}
		})
	}
}

// viewManifest declares one panel of a declarative kind and one tab view.
func viewManifest(kind string) string {
	return `{"contract":2,"id":"test.ext","name":"T","version":"0.1.0","run":{"command":"run.sh"},
  "contributes":{"panels":[{"id":"test.ext.p","title":"P","icon":"files","order":1,"view":"` + kind + `"}],
                 "tabViews":[{"id":"test.ext.t","title":"T","view":"` + kind + `"}]}}`
}

// shellForm is shellExtension that also answers form/submit with submit.
func shellForm(resolve, submit string) string {
	return strings.Replace(shellExtension(resolve), `    *'"method":"shutdown"'*)`,
		`    *'"method":"form/submit"'*) printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" '`+submit+`' ;;
    *'"method":"shutdown"'*)`, 1)
}

func TestCheckDeclarativeViews(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell extensions")
	}
	table := `"result":{"kind":"table","columns":[{"id":"a","title":"A","type":"number"}],"rows":[{"id":"1","cells":{"a":1}}]}`
	chart := `"result":{"kind":"chart","type":"bar","x":{"type":"category"},"series":[{"id":"s","label":"S","points":[["go",3]]}]}`
	form := `"result":{"kind":"form","fields":[{"id":"name","type":"string","value":"x"}],"submit":"Save"}`
	var points []string
	for i := 0; i < 2001; i++ {
		points = append(points, `["p",1]`)
	}
	for name, tc := range map[string]struct {
		manifest, script, want string
	}{
		"table":              {viewManifest("table"), shellExtension(table), ""},
		"chart":              {viewManifest("chart"), shellExtension(chart), ""},
		"form":               {viewManifest("form"), shellForm(form, `"result":{}`), ""},
		"form refused":       {viewManifest("form"), shellForm(form, `"result":{"errors":{"name":"is taken"}}`), ""},
		"message for a tab":  {viewManifest("chart"), shellExtension(`"result":{"kind":"message","text":"No such tab."}`), ""},
		"table, no columns":  {viewManifest("table"), shellExtension(`"result":{"kind":"table","columns":[],"rows":[]}`), "it has no columns"},
		"list for a table":   {viewManifest("table"), shellExtension(`"result":{"kind":"list","items":[]}`), "sent a list view for a table panel"},
		"pie chart":          {viewManifest("chart"), shellExtension(`"result":{"kind":"chart","type":"pie","series":[]}`), `chart type "pie"`},
		"too many points":    {viewManifest("chart"), shellExtension(`"result":{"kind":"chart","type":"line","series":[{"id":"s","points":[` + strings.Join(points, ",") + `]}]}`), "more than Flint shows"},
		"bad field":          {viewManifest("form"), shellForm(`"result":{"kind":"form","fields":[{"id":"x","type":"object"}]}`, `"result":{}`), "field 1"},
		"submit not handled": {viewManifest("form"), shellForm(form, `"error":{"code":-32601,"message":"method not found"}`), "form/submit"},
		"unknown view kind":  {viewManifest("cards"), shellExtension(table), "manifest"},
		"tab resolve error":  {strings.Replace(viewManifest("table"), `"panels":[{"id":"test.ext.p","title":"P","icon":"files","order":1,"view":"table"}],`, "", 1), shellExtension(`"error":{"code":-32603,"message":"boom"}`), "tab view test.ext.t: view/resolve"},
	} {
		t.Run(name, func(t *testing.T) {
			r := check(extension(t, tc.manifest, tc.script))
			got := strings.Join(r.problems, "\n")
			if tc.want == "" && got != "" {
				t.Errorf("problems:\n%s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("problems %q, want one with %q", got, tc.want)
			}
		})
	}
}

// shellAction is shellExtension that also answers view/action with action.
func shellAction(resolve, action string) string {
	return strings.Replace(shellExtension(resolve), `    *'"method":"shutdown"'*)`,
		`    *'"method":"view/action"'*) printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" '`+action+`' ;;
    *'"method":"shutdown"'*)`, 1)
}

// The additions of contract 2: anything Flint cuts fails, each control with a
// value is sent its own value, and webviews are refused.
func TestCheckViewAdditions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell extensions")
	}
	toolbar := `"result":{"kind":"list","items":[{"id":"1","label":"one","badge":"ok","severity":"ok"}],"toolbar":[{"id":"ns","type":"select","label":"Namespace","value":"a","options":[{"value":"a"},{"value":"b"}]},{"id":"go","type":"button","label":"Go"},{"id":"f","type":"filter","label":"Filter"}],"banners":[{"text":"Loading…","busy":true}]}`
	deep := `{"id":"x9","label":"x"}`
	for i := 8; i >= 1; i-- {
		deep = fmt.Sprintf(`{"id":"x%d","label":"x","children":[%s]}`, i, deep)
	}
	treeManifest := strings.Replace(panelManifest, `"view":"list"`, `"view":"tree"`, 1)
	for name, tc := range map[string]struct {
		manifest, script, want string
	}{
		"toolbar":                 {panelManifest, shellAction(toolbar, `"result":null`), ""},
		"value refused":           {panelManifest, shellAction(toolbar, `"error":{"code":-32602,"message":"no such namespace"}`), "toolbar control ns: view/action with its own value \"a\""},
		"view/action not handled": {panelManifest, shellExtension(toolbar), "toolbar control ns"},
		"too many banners":        {panelManifest, shellAction(`"result":{"kind":"list","items":[],"banners":[{"text":"1"},{"text":"2"},{"text":"3"},{"text":"4"}]}`, `"result":null`), "Flint left out banners after the first 3"},
		"repeated control id":     {panelManifest, shellAction(`"result":{"kind":"list","items":[],"toolbar":[{"id":"a","type":"button","label":"A"},{"id":"a","type":"button","label":"B"}]}`, `"result":null`), "repeated id"},
		"children too deep":       {treeManifest, shellExtension(`"result":{"kind":"tree","items":[` + deep + `]}`), "children deeper than 8 levels"},
		"webview panel":           {strings.Replace(panelManifest, `"view":"list"`, `"view":"webview","webview":{"html":"ui/p.html"}`, 1), "", "webviews are not part of extension contract 2"},
		"contract 1":              {strings.Replace(panelManifest, `"contract":2`, `"contract":1`, 1), "", "this Flint supports 2"},
	} {
		t.Run(name, func(t *testing.T) {
			r := check(extension(t, tc.manifest, tc.script))
			got := strings.Join(r.problems, "\n")
			if tc.want == "" && got != "" {
				t.Errorf("problems:\n%s", got)
			}
			if tc.want != "" && !strings.Contains(got, tc.want) {
				t.Errorf("problems %q, want one with %q", got, tc.want)
			}
		})
	}
}

func TestMain(m *testing.M) {
	sandbox.Main() // sandboxed test extensions start this binary as their launcher
	os.Exit(m.Run())
}

// The effective sandbox is reported, a sandboxed extension is really run
// confined, and a broken sandbox section fails the manifest.
func TestCheckReportsTheSandbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell extensions")
	}
	withSandbox := func(section string) string {
		return strings.Replace(panelManifest, `"run":{"command":"run.sh"}`, `"run":{"command":"run.sh","sandbox":`+section+`}`, 1)
	}
	script := shellExtension(`"result":{"kind":"list","items":[]}`)

	r := check(extension(t, panelManifest, script))
	if len(r.problems) != 0 || !strings.HasPrefix(r.sandbox, "Not sandboxed: the extension doesn't declare a sandbox") {
		t.Errorf("no section: %q, %v", r.sandbox, r.problems)
	}
	r = check(extension(t, withSandbox(`{"mode":"none"}`), script))
	if len(r.problems) != 0 || r.sandbox != "Not sandboxed (declared by the extension)" {
		t.Errorf("mode none: %q, %v", r.sandbox, r.problems)
	}
	for _, bad := range []string{`{"read":["../x"]}`, `{"mode":"none","exec":true}`, `{"unknown":1}`} {
		r = check(extension(t, withSandbox(bad), script))
		if got := strings.Join(r.problems, "\n"); !strings.Contains(got, "manifest: ") || !strings.Contains(got, "run.sandbox") {
			t.Errorf("%s: problems %q", bad, got)
		}
	}

	// The script runs grep, head and cut: it needs "exec".
	r = check(extension(t, withSandbox(`{"exec":true}`), script))
	if len(r.problems) != 0 {
		t.Errorf("sandboxed with exec: %v", r.problems)
	}
	if !sandbox.Probe().Available {
		if !strings.HasPrefix(r.sandbox, "Not sandboxed: not available on this system") {
			t.Errorf("sandbox = %q", r.sandbox)
		}
		t.Skipf("no sandbox on this system (%s): the confined run is not tested", sandbox.Probe().Reason)
	}
	for _, want := range []string{"Sandboxed (", "Reads: its own folder, system files", "Network: blocked", "Other programs: may start any program it can read"} {
		if !strings.Contains(r.sandbox, want) {
			t.Errorf("sandbox %q lacks %q", r.sandbox, want)
		}
	}
	// Without "exec" the same script can't start its helpers, and the check
	// that passes unconfined fails: the sandbox was really applied.
	r = check(extension(t, withSandbox(`{}`), script))
	if len(r.problems) == 0 {
		t.Error("a script that runs other programs passes in the strict sandbox")
	}
}
