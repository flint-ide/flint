package httpfile

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const checkFile = `@host = localhost:9
### Ping
GET http://{{host}}/ping?a={{$uuid}}
Authorization: Bearer {{token}}

### Twice
GET http://a/
### Twice
GET http://b/

### File
POST http://a/

< body.txt
`

func prepareNamed(t *testing.T, dir, text, env, name string) (Prepared, string, error) {
	t.Helper()
	return PrepareNamed(Target{Path: filepath.Join(dir, "a.http"), Text: text, Env: env}, name, time.Now)
}

func TestPrepareNamed(t *testing.T) {
	dir := t.TempDir()
	env := func(text string) {
		if err := os.WriteFile(filepath.Join(dir, "http-client.env.json"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env(`{"dev":{"token":"one"}}`)
	p, sum, err := prepareNamed(t, dir, checkFile, "dev", "Ping")
	if err != nil {
		t.Fatal(err)
	}
	if p.LocalAddr() != "localhost:9" || strings.Contains(p.ShownURL(), "a=") && !strings.Contains(p.ShownURL(), "[redacted]") {
		t.Errorf("goes to %q, shown as %q", p.LocalAddr(), p.ShownURL())
	}
	same := func(name, text, want string) {
		t.Helper()
		_, got, err := prepareNamed(t, dir, text, "dev", "Ping")
		if err != nil || (got == sum) != (want == "same") {
			t.Errorf("%s: want %s sum, err %v", name, want, err)
		}
	}
	same("as it was", checkFile, "same")
	same("another request added", checkFile+"\n### New\nGET http://c/\n", "same")
	same("another path", strings.Replace(checkFile, "/ping", "/pong", 1), "another")
	same("another method", strings.Replace(checkFile, "GET http://{{host}}", "DELETE http://{{host}}", 1), "another")
	same("another header", strings.Replace(checkFile, "Bearer", "Basic", 1), "another")
	same("another variable", strings.Replace(checkFile, "localhost:9", "example.com", 1), "another")
	env(`{"dev":{"token":"two"}}`)
	same("another token", checkFile, "same")

	for name, want := range map[string]string{"Nope": "no request named", "Twice": "2 of its requests", "File": "its body is another file"} {
		if _, _, err := prepareNamed(t, dir, checkFile, "dev", name); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := prepareNamed(t, dir, "### x\nGET ftp://a/\n", "", "x"); err == nil {
		t.Error("another scheme was accepted")
	}
}

func TestLocalAddr(t *testing.T) {
	for url, want := range map[string]string{
		"http://localhost/x": "localhost:80", "https://127.0.0.1/": "127.0.0.1:443", "http://[::1]:8/": "[::1]:8",
		"http://example.com/": "", "http://localhost.example.com/": "", "http://10.0.0.1/": "", "http://u@example.com:80/#@localhost": "",
	} {
		if got := (Prepared{URL: url}).LocalAddr(); got != want {
			t.Errorf("%s: %q", url, got)
		}
	}
}

func TestProbe(t *testing.T) {
	followed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/move":
			http.Redirect(w, r, "/moved", http.StatusFound)
		case "/moved":
			followed = true
		case "/slow":
			<-r.Context().Done()
		default:
			w.Header().Set("Set-Cookie", "session=abcdef123456")
			body, _ := io.ReadAll(r.Body)
			_, _ = io.WriteString(w, r.Header.Get("Authorization")+" "+r.Header.Get("Cookie")+string(body)+strings.Repeat("x", 100))
		}
	}))
	defer srv.Close()
	c := NewClient()
	p := Prepared{Method: "POST", URL: srv.URL + "/a", Body: []byte("hello"), Headers: []Header{{Name: "Authorization", Value: "Bearer sesame-open"}}}
	for range 2 { // the second time a cookie jar would send one
		a, err := c.Probe(t.Context(), p, time.Minute, 60)
		if err != nil || a.Status != 200 || len(a.Body) != 60 || !a.Cut || !strings.Contains(string(a.Body), "Bearer sesame-open hello") {
			t.Fatalf("%+v, %v", a, err)
		}
		shown := p.Hide(a.Excerpt(1000))
		if strings.Contains(shown, "sesame") || strings.Contains(shown, "abcdef") || !strings.Contains(shown, "200 OK") || !strings.Contains(shown, "hello") {
			t.Errorf("shown: %s", shown)
		}
	}
	if len(c.History("")) != 0 {
		t.Error("a check is in the history")
	}
	if a, err := c.Probe(t.Context(), Prepared{Method: "GET", URL: srv.URL + "/move"}, time.Minute, 60); err != nil || a.Status != 302 || followed {
		t.Errorf("a redirect: %+v, %v, followed %v", a, err, followed)
	}
	if _, err := c.Probe(t.Context(), Prepared{Method: "GET", URL: srv.URL + "/slow?token=sesame"}, 50*time.Millisecond, 60); err == nil || strings.Contains(err.Error(), "sesame") {
		t.Errorf("a slow answer: %v", err)
	}
}
