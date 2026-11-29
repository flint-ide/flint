package httpfile

import (
	"strings"
	"testing"

	"flint/internal/redact"
)

func TestHeaderValue(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
	}{
		{"Authorization", "Bearer abc123", "[redacted]"},
		{"Authorization", "Bearer {{token}}", "Bearer {{token}}"},
		{"Authorization", "{{auth}}", "{{auth}}"},
		{"Authorization", "Bearer abc{{x}}", "[redacted]"},
		{"authorization", "Basic dXNlcjpwYXNz", "[redacted]"},
		{"Proxy-Authorization", "secret", "[redacted]"},
		{"Cookie", "sid=1", "[redacted]"},
		{"Set-Cookie", "sid=1; Path=/", "[redacted]"},
		{"X-Api-Key", "k", "[redacted]"},
		{"X-Api-Key", "live_abc123 {{suffix}}", "[redacted]"},
		{"Authorization", "Token {{t}}", "Token {{t}}"},
		{"Authorization", "digest {{d}}", "digest {{d}}"},
		{"Authorization", "Custom {{c}}", "[redacted]"},
		{"X-APIKEY", "k", "[redacted]"},
		{"X-Auth-Token", "k", "[redacted]"},
		{"X-Client-Secret", "k", "[redacted]"},
		{"X-Session-Id", "k", "[redacted]"},
		{"X-Password", "k", "[redacted]"},
		{"Content-Type", "application/json", "application/json"},
		{"Accept", "*/*", "*/*"},
	} {
		if got := headerValue(Header{Name: tc.name, Value: tc.value}); got != tc.want {
			t.Errorf("headerValue(%s: %s) = %q, want %q", tc.name, tc.value, got, tc.want)
		}
	}
}

func TestCutLines(t *testing.T) {
	for _, tc := range []struct {
		name         string
		in           string
		lines, bytes int
		want         string
		more         int
	}{
		{"fits", "a\nb", 5, 100, "a\nb", 0},
		{"by lines", "a\nb\nc\nd", 2, 100, "a\nb", 4},
		{"by bytes", "abcdef", 5, 3, "abc", 3},
		{"rune boundary", "żż", 5, 3, "ż", 2},
		{"trailing newline", "a\n", 1, 100, "a", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, more := cutLines(tc.in, tc.lines, tc.bytes)
			if got != tc.want || more != tc.more {
				t.Errorf("cutLines = %q, %d; want %q, %d", got, more, tc.want, tc.more)
			}
		})
	}
}

func TestAgentReport(t *testing.T) {
	long := strings.Repeat("line\n", 200)
	req := &Request{
		Method: "POST", URL: "{{host}}/users",
		Headers: []Header{
			{Name: "Content-Type", Value: "application/json"},
			{Name: "Authorization", Value: "Bearer {{token}}"},
			{Name: "X-Api-Key", Value: "literal-key-123"},
		},
		Body: `{"name": "a"}`,
	}
	for _, tc := range []struct {
		name    string
		req     *Request
		env     string
		resp    *Response
		errText string
		noText  bool // the .http file's text could not be had
		want    []string
		leaks   []string // in the report, and still after redact.String (askAgent's step)
	}{
		{
			name: "error response",
			req:  req, env: "dev",
			resp: &Response{
				Method: "POST", URL: "http://localhost/users", FinalURL: "http://localhost/users", Proto: "HTTP/1.1", StatusText: "500 Internal Server Error",
				Headers: []Header{{Name: "Set-Cookie", Value: "sid=abc"}, {Name: "Content-Type", Value: "application/json"}},
				Kind:    KindJSON, Body: `{"error": "boom"}`, Size: 17,
			},
			want:  []string{"POST {{host}}/users", `environment "dev"`, "Authorization: Bearer {{token}}", "X-Api-Key: [redacted]", `{"name": "a"}`, "HTTP/1.1 500 Internal Server Error", "Set-Cookie: [redacted]", "```json\n{\"error\": \"boom\"}"},
			leaks: []string{"literal-key-123", "sid=abc"},
		},
		{
			name:    "network error only",
			req:     req,
			errText: "dial tcp 127.0.0.1:8080: connect: connection refused",
			want:    []string{"POST {{host}}/users", "It failed before a response arrived", "connection refused"},
			leaks:   []string{"Response:"},
		},
		{
			name: "file body named, not read",
			req:  &Request{Method: "PUT", URL: "http://x/up", BodyFile: "./data.json"},
			want: []string{"< ./data.json", "its content is not included"},
		},
		{
			name: "long bodies cut",
			req:  &Request{Method: "POST", URL: "http://x", Body: long},
			resp: &Response{Method: "POST", URL: "http://x", Proto: "HTTP/1.1", StatusText: "400 Bad Request", Kind: KindText, Body: long, Size: int64(len(long))},
			want: []string{"(more bytes)", "first part; 700 more bytes"},
		},
		{
			name:  "redirect target loses credentials",
			req:   &Request{Method: "GET", URL: "{{host}}/a"},
			resp:  &Response{Method: "GET", URL: "http://x/a", FinalURL: "https://user:pw@login.test/cb?access_token=abc123456", Proto: "HTTP/1.1", StatusText: "401 Unauthorized"},
			want:  []string{"after redirects: https://[credentials]@login.test/cb?access_token=[redacted]", "The body is empty."},
			leaks: []string{"user:pw", "abc123456"},
		},
		{
			name:  "request gone from the file",
			resp:  &Response{Method: "GET", URL: "https://x/a?token=abcdef123", Proto: "HTTP/2.0", StatusText: "404 Not Found"},
			want:  []string{"no longer in the file", "Request: GET https://x/a?token=[redacted]", "404 Not Found"},
			leaks: []string{"abcdef123"},
		},
		{
			name:    "error with the resolved URL",
			req:     &Request{Method: "GET", URL: "{{host}}/maps?key={{key}}"},
			errText: `Get "https://maps.test/api?key=AIzaSyA-secret-key-123&mode=x": dial tcp: lookup maps.test: no such host`,
			want:    []string{"{{host}}/maps?key={{key}}", `Get "https://maps.test/api?key=[redacted]&mode=[redacted]": dial tcp`},
			leaks:   []string{"AIzaSyA-secret-key-123"},
		},
		{
			name:  "literal key in the request as written",
			req:   &Request{Method: "GET", URL: "https://maps.test/api?key=AIzaSyA0123456789abcdefghijklmnopqrstu&page=2"},
			want:  []string{"GET https://maps.test/api?key=[redacted]&page=2"},
			leaks: []string{"AIzaSyA0123456789"},
		},
		{
			name:  "signed redirect and resolved URL",
			resp:  &Response{Method: "GET", URL: "https://app:pw@s3.test/b?X-Amz-Credential=AKIA%2Fx&X-Amz-Signature=deadbeef42", FinalURL: "https://cdn.test/o?X-Amz-Signature=cafe1234#frag=tok", Proto: "HTTP/1.1", StatusText: "403 Forbidden"},
			want:  []string{"Request: GET https://[credentials]@s3.test/b?X-Amz-Credential=[redacted]&X-Amz-Signature=[redacted]", "after redirects: https://cdn.test/o?X-Amz-Signature=[redacted]#frag=[redacted]"},
			leaks: []string{"deadbeef42", "cafe1234", "app:pw", "AKIA%2Fx", "tok"},
		},
		{
			name:   "request text unavailable",
			noText: true,
			resp:   &Response{Method: "GET", URL: "https://x/a", Proto: "HTTP/1.1", StatusText: "500 Internal Server Error"},
			want:   []string{"text is unavailable", "Request: GET https://x/a", "500 Internal Server Error"},
			leaks:  []string{"no longer in the file"},
		},
		{
			name:    "error, request text unavailable",
			noText:  true,
			errText: "connection refused",
			want:    []string{"text is unavailable", "connection refused"},
		},
		{
			name: "binary body described",
			req:  &Request{Method: "GET", URL: "http://x/img"},
			resp: &Response{Method: "GET", URL: "http://x/img", Proto: "HTTP/1.1", StatusText: "415 Unsupported Media Type", Kind: KindImage, ContentType: "image/png", Size: 1234},
			want: []string{"Body: 1234 bytes of image/png, not shown."},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := AgentReport(tc.req, tc.env, tc.resp, tc.errText, !tc.noText)
			for _, w := range tc.want {
				if w == "(more bytes)" {
					if !strings.Contains(got, "more bytes)\n") {
						t.Errorf("request body not cut:\n%s", got)
					}
					continue
				}
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in:\n%s", w, got)
				}
			}
			for _, l := range tc.leaks {
				if strings.Contains(got, l) {
					t.Errorf("%q in:\n%s", l, got)
				}
				if redacted := redact.String(got); strings.Contains(redacted, l) {
					t.Errorf("%q survives redaction:\n%s", l, redacted)
				}
			}
			if n := strings.Count(got, "line\n"); n > agentRequestBodyLines+agentResponseBodyLines {
				t.Errorf("%d body lines kept", n)
			}
		})
	}
}

// The URL as written keeps its context and {{variable}} names, and loses
// literal values of credential-named parameters and literal user info.
func TestWrittenURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"https://maps.googleapis.com/api?key=AIzaSyA0123456789abcdefghijklmnopqrstu&page=2", "https://maps.googleapis.com/api?key=[redacted]&page=2"},
		{"{{host}}/x?api_key={{k}}", "{{host}}/x?api_key={{k}}"},
		{"{{host}}/x?token=abc{{x}}", "{{host}}/x?token=[redacted]"},
		{"https://h/cb#access_token=ya29.secret&state=s1", "https://h/cb#access_token=[redacted]&state=s1"},
		{"https://h/s?X-Amz-Signature=dead&X-Amz-Credential=AK&X-Amz-Security-Token=t&id=7", "https://h/s?X-Amz-Signature=[redacted]&X-Amz-Credential=[redacted]&X-Amz-Security-Token=[redacted]&id=7"},
		{"https://h/a?Code=123&sig=abc&Password=x&sessionId=9", "https://h/a?Code=[redacted]&sig=[redacted]&Password=[redacted]&sessionId=[redacted]"},
		{"https://h/a?page=2&q=status&monkey=1&keys=a", "https://h/a?page=2&q=status&monkey=1&keys=a"},
		{"https://h/a?key=&flag", "https://h/a?key=&flag"},
		{"https://u:p@h/", "https://[credentials]@h/"},
		{"https://u@h/path?q=1", "https://[credentials]@h/path?q=1"},
		{"https://{{user}}:{{pass}}@h/", "https://{{user}}:{{pass}}@h/"},
		{"https://h/users/7", "https://h/users/7"},
		{"{{host}}/users", "{{host}}/users"},
	} {
		if got := writtenURL(tc.in); got != tc.want {
			t.Errorf("writtenURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// Parameter names that only contain "auth" are context, not credentials.
func TestSensitiveParamNames(t *testing.T) {
	for name, want := range map[string]bool{
		"auth": true, "Authorization": true, "access_token": true, "api_key": true, "key": true,
		"author": false, "authority": false, "page": false, "q": false,
	} {
		if got := sensitiveParam.MatchString(name); got != want {
			t.Errorf("sensitiveParam(%q) = %v, want %v", name, got, want)
		}
	}
}
