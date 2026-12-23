package completions

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// abs is an absolute path of this system for one written the Unix way.
func abs(path string) string {
	if runtime.GOOS == "windows" {
		return "C:" + filepath.FromSlash(path)
	}
	return path
}

func predictRequest() PredictRequest {
	return PredictRequest{
		Root: abs("/home/me/shop"), Path: abs("/home/me/shop/cart/cart.go"),
		Before: "package cart\n", Head: "func total(items []Item) int {\n\tsum", Tail: " := 0\n}", After: "\n\nfunc other() {}\n",
		Edits: []Edit{
			{Path: abs("/home/me/shop/item.go"), Diff: "@@ -1,1 +1,1 @@\n-type Thing struct{}\n+type Item struct{}\n"},
			{Path: abs("/home/me/shop/cart/cart.go"), Diff: "@@ -3,1 +3,1 @@\n-func total() int {\n+func total(items []Item) int {"},
		},
	}
}

// The format as Zed's zeta_prompt crate documents it (seed_coder, V0211).
const wantPrompt = `<[fim-suffix]>

func other() {}
<[fim-prefix]><filename>edit_history
--- a/item.go
+++ b/item.go
@@ -1,1 +1,1 @@
-type Thing struct{}
+type Item struct{}
--- a/cart/cart.go
+++ b/cart/cart.go
@@ -3,1 +3,1 @@
-func total() int {
+func total(items []Item) int {

<filename>cart/cart.go
package cart
<<<<<<< CURRENT
func total(items []Item) int {
	sum<|user_cursor|> := 0
}
=======
<[fim-middle]>`

func TestZetaPrompt(t *testing.T) {
	if got := zetaPrompt(predictRequest(), false); got != wantPrompt {
		t.Errorf("prompt:\n%s\nwant:\n%s", got, wantPrompt)
	}
	// Nothing around the lines, no edits, no workspace folder: no private path.
	got := zetaPrompt(PredictRequest{Path: abs("/home/me/x.py"), Head: "a", Tail: "b"}, false)
	want := "<[fim-suffix]>\n<[fim-prefix]><filename>x.py\n<<<<<<< CURRENT\na<|user_cursor|>b\n=======\n<[fim-middle]>"
	if got != want {
		t.Errorf("prompt: %q, want %q", got, want)
	}
}

func TestZetaPromptRefusesItsOwnMarkers(t *testing.T) {
	for _, code := range []string{"<<<<<<< CURRENT\na", "a\n=======\nb", "x\n>>>>>>> UPDATED", "<[fim-middle]>", "usage: cp <filename>", "<|user_cursor|>"} {
		for name, r := range map[string]PredictRequest{
			"before": {Path: "/p/a", Before: code}, "head": {Path: "/p/a", Head: code}, "tail": {Path: "/p/a", Tail: code}, "after": {Path: "/p/a", After: code},
		} {
			if got := zetaPrompt(r, false); got != "" {
				t.Errorf("%s %q: prompt %q", name, code, got)
			}
		}
	}
	if zetaPrompt(PredictRequest{Path: "/p/a\nb", Head: "x"}, false) != "" {
		t.Error("a file name with a line break reached the prompt")
	}
	if zetaPrompt(PredictRequest{Path: "/p/a", Head: "// ======= section =======\n// =========\n"}, false) == "" {
		t.Error("a comment rule was taken for a marker")
	}
}

func TestEditHistoryLeavesOutAndBounds(t *testing.T) {
	same := func(s string) string { return s }
	r := predictRequest()
	r.Edits = []Edit{
		{Path: abs("/home/me/shop/.env"), Diff: "+SECRET\n"},
		{Path: abs("/home/me/other/a.go"), Diff: "+OUTSIDE\n"},
		{Path: abs("/home/me/shop/doc.md"), Diff: "+=======\n"},
		{Path: abs("/home/me/shop/a.go"), Diff: ""},
		{Path: abs("/home/me/shop/a.go"), Diff: "+kept\n"},
	}
	if got, want := editHistory(r, same), "--- a/a.go\n+++ b/a.go\n+kept\n"; got != want {
		t.Errorf("history = %q, want %q", got, want)
	}
	// Without a workspace folder only the file's own edits are used.
	alone := PredictRequest{Path: abs("/tmp/a.go"), Edits: []Edit{{Path: abs("/tmp/b.go"), Diff: "+b\n"}, {Path: abs("/tmp/a.go"), Diff: "+a\n"}}}
	if got, want := editHistory(alone, same), "--- a/a.go\n+++ b/a.go\n+a\n"; got != want {
		t.Errorf("history = %q, want %q", got, want)
	}
	r.Edits = nil
	for i := range 9 {
		r.Edits = append(r.Edits, Edit{Path: r.Path, Diff: fmt.Sprintf("+edit %d\n", i)})
	}
	got := editHistory(r, same)
	if strings.Contains(got, "edit 2") || !strings.Contains(got, "edit 3") || strings.Index(got, "edit 3") > strings.Index(got, "edit 8") {
		t.Errorf("want the newest %d edits, oldest first:\n%s", MaxEdits, got)
	}
	r.Edits = []Edit{{Path: r.Path, Diff: "+old\n"}, {Path: r.Path, Diff: strings.Repeat("+x\n", 2020)}, {Path: r.Path, Diff: "+new\n"}}
	if got := editHistory(r, same); len(got) > maxEditsBytes || !strings.Contains(got, "+new") || strings.Contains(got, "+old") {
		t.Errorf("history of %d bytes: %.60q", len(got), got)
	}
}

func TestZetaAnswer(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    answer
		want string
	}{
		{"stopped before the marker", answer{"a\nb\n", false}, "a\nb"},
		{"marker in the text", answer{"a\n>>>>>>> UPDATED\nmore", false}, "a"},
		{"keeps blank last lines", answer{"a\n\n", false}, "a\n"},
		{"cursor and CRLF", answer{"a<|user_cursor|>\r\nb\r\n", false}, "a\nb"},
		{"cut at the token limit", answer{"a\nb", true}, ""},
		{"finished, then rambled to the limit", answer{"a\n>>>>>>> UPDATED\n<filename>x", true}, "a"},
		{"another round of markers", answer{"a\n=======\nb\n", false}, ""},
		{"another file", answer{"a\n<filename>b.go\n", false}, ""},
	} {
		if got := zetaAnswer(tc.a); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPredictRequests(t *testing.T) {
	var got map[string]any
	var path string
	reply := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		got = decode(t, r)
		_, _ = io.WriteString(w, reply)
	}))
	defer srv.Close()

	reply = `{"response":"new\n","done":true,"done_reason":"stop"}`
	text, err := New().Predict(context.Background(), Config{Provider: Ollama, Endpoint: srv.URL, Model: "zeta2"}, "", predictRequest())
	if err != nil || text != "new" {
		t.Fatalf("Predict = %q, %v", text, err)
	}
	opts, _ := got["options"].(map[string]any)
	if path != "/api/generate" || got["raw"] != true || got["prompt"] != wantPrompt || got["suffix"] != nil || opts["num_predict"] != float64(predictTokens) || fmt.Sprint(opts["stop"]) != "[>>>>>>> UPDATED]" {
		t.Errorf("Ollama: %s %v", path, got)
	}

	reply = `{"choices":[{"text":"new\n","finish_reason":"stop"}]}`
	text, err = New().Predict(context.Background(), Config{Provider: OpenAI, Endpoint: srv.URL, Model: "zeta2"}, "", predictRequest())
	if err != nil || text != "new" {
		t.Fatalf("Predict = %q, %v", text, err)
	}
	if path != "/v1/completions" || got["prompt"] != wantPrompt || got["max_tokens"] != float64(predictTokens) || fmt.Sprint(got["stop"]) != "[>>>>>>> UPDATED]" {
		t.Errorf("OpenAI: %s %v", path, got)
	}

	for _, reply = range []string{`{"choices":[{"text":"half","finish_reason":"length"}]}`, `{"choices":[]}`} {
		if text, err := New().Predict(context.Background(), Config{Provider: OpenAI, Endpoint: srv.URL, Model: "zeta2"}, "", predictRequest()); text != "" || err != nil {
			t.Errorf("%s: %q, %v", reply, text, err)
		}
	}
}

func TestPredictSendsNoSecrets(t *testing.T) {
	var prompts []string
	var calls atomic.Int32
	record := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		prompts = append(prompts, decode(t, r)["prompt"].(string))
		_, _ = io.WriteString(w, `{"choices":[{"text":"x"}],"response":"x"}`)
	})
	remote := httptest.NewTLSServer(record)
	defer remote.Close()
	c := remoteClient(remote)
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123"
	cfg := Config{Provider: OpenAI, Endpoint: "https://example.com", Model: "m"}

	r := predictRequest()
	r.Before = "token = " + token + "\n"
	r.Edits[0].Diff = "-key = \"" + token + "\"\n"
	if _, err := c.Predict(context.Background(), cfg, "", r); err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 1 || strings.Contains(prompts[0], "ghp_") || strings.Contains(prompts[0], "home") {
		t.Errorf("sent to a remote endpoint: %q", prompts)
	}

	// Lines that hold (part of) a secret can't be rewritten from a redaction.
	inLines := predictRequest()
	inLines.Head = "token = ghp_abcdefghij"
	inLines.Tail = "klmnopqrstuvwxyz0123"
	key := predictRequest()
	key.Before = "-----BEGIN RSA PRIVATE KEY-----\n"
	key.Head, key.Tail = "MIIEow", "IBAAKCAQEA"
	env := predictRequest()
	env.Path = abs("/home/me/shop/.env")
	for name, r := range map[string]PredictRequest{"token": inLines, "private key": key, "secret file": env} {
		if text, err := c.Predict(context.Background(), cfg, "", r); text != "" || err != nil {
			t.Errorf("%s: %q, %v", name, text, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("%d requests, want 1", calls.Load())
	}

	// This machine gets the lines as they are, but never a file of secrets.
	local := httptest.NewServer(record)
	defer local.Close()
	cfg = Config{Provider: Ollama, Endpoint: local.URL, Model: "m"}
	if text, err := New().Predict(context.Background(), cfg, "", inLines); text != "x" || err != nil {
		t.Errorf("local: %q, %v", text, err)
	}
	if text, err := New().Predict(context.Background(), cfg, "", env); text != "" || err != nil || calls.Load() != 2 {
		t.Errorf("local secret file: %q, %v", text, err)
	}
}

func TestPredictBounds(t *testing.T) {
	r := predictRequest()
	r.Before = strings.Repeat("x", MaxPredictBytes)
	if _, err := New().Predict(context.Background(), Config{Provider: Ollama, Endpoint: "http://localhost:1", Model: "m"}, "", r); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("err = %v", err)
	}
}
