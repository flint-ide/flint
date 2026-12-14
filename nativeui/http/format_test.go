package httpclient

import (
	"testing"

	"flint/internal/httpfile"
)

func TestFormatHelpers(t *testing.T) {
	for _, c := range []struct{ got, want string }{
		{FormatBytes(12), "12 B"}, {FormatBytes(1536), "1.5 KB"}, {FormatBytes(3 << 20), "3.0 MB"},
		{FormatTime(0.4), "<1 ms"}, {FormatTime(12.6), "13 ms"}, {FormatTime(1234), "1.23 s"},
		{EnvDir("/p/a/x.http"), "/p/a"}, {EnvDir("/x.http"), "/"},
		{SuggestedFileName("http://h/items/7?x=1", "application/json", "json"), "7.json"},
		{SuggestedFileName("http://h/logo.png", "image/png", "image"), "logo.png"},
		{SuggestedFileName("http://h/", "", "binary"), "response.bin"},
		{SuggestedFileName("::", "", "text"), "response.txt"},
		{BodyLanguagePath("json"), "body.json"}, {BodyLanguagePath("image"), "body.txt"},
		{FreeHTTPFileName(map[string]bool{}), "requests.http"},
		{FreeHTTPFileName(map[string]bool{"requests.http": true, "requests-2.http": true}), "requests-3.http"},
		{ShortURL("https://h/a/b?q=1"), "/a/b?q=1"}, {ShortURL("{{base}}/x"), "{{base}}/x"},
		{string(StatusTone(204)), "ok"}, {string(StatusTone(302)), "redirect"}, {string(StatusTone(404)), "client-error"},
		{string(StatusTone(503)), "server-error"}, {string(StatusTone(101)), "info"},
		{HistoryLabel(httpfile.Response{Status: 200, Method: "GET", URL: "http://h/a?b"}), "200 GET /a?b"},
		{HistoryLabel(httpfile.Response{Status: 404, Name: "one"}), "404 one"},
		{LabelOf(httpfile.Mark{Name: "n", Method: "GET", URL: "u"}), "n — GET u"},
	} {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if !IsHTTPFile("/a/B.REST") || IsHTTPFile("/a/b.https") {
		t.Error("IsHTTPFile")
	}
}

func TestBodyNotice(t *testing.T) {
	for _, c := range []struct {
		r     httpfile.Response
		msg   string
		muted bool
		save  bool
	}{
		{httpfile.Response{Kind: "empty"}, "No body", true, false},
		{httpfile.Response{Kind: "image", ContentType: "image/png", Size: 2048}, "Image body (image/png, 2.0 KB) —", true, true},
		{httpfile.Response{Kind: "binary", Size: 3}, "Binary body (unknown type, 3 B) —", true, true},
		{httpfile.Response{Kind: "text", Body: "x", Truncated: true, Size: 10 << 20}, "Showing the start of 10.0 MB.", false, true},
		{httpfile.Response{Kind: "text", Body: "x", Incomplete: true, Size: 1024}, "The body is larger than the read limit; only the first 1.0 KB were received.", false, true},
		{httpfile.Response{Kind: "json", Body: "{}"}, "", false, false},
	} {
		msg, muted, save := BodyNotice(&c.r)
		if msg != c.msg || muted != c.muted || save != c.save {
			t.Errorf("%+v: %q %v %v", c.r, msg, muted, save)
		}
	}
}
