package httpfile

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"flint/internal/redact"
)

// Bounds of an AgentReport: enough to see what went wrong, small enough for a
// chat draft. The agent can send the request again itself to see more.
const (
	agentRequestBodyLines  = 40
	agentRequestBodyBytes  = 2 << 10
	agentResponseBodyLines = 60
	agentResponseBodyBytes = 4 << 10
	agentErrorBytes        = 2 << 10
	agentMaxHeaders        = 40
	agentHeaderValueBytes  = 300
)

// sensitiveHeader matches header names whose values carry credentials.
var sensitiveHeader = regexp.MustCompile(`(?i)^(?:authorization|proxy-authorization|cookie|set-cookie)$|token|secret|password|api-?key|session|auth`)

// onlyVars is a value made only of {{variable}} references: it names the
// variable involved, not its value, so it stays.
var onlyVars = regexp.MustCompile(`^(?:\s*\{\{[^{}]*\}\}\s*)+$`)

// AgentReport describes a failed exchange for an agent's chat draft: the
// request as written (req, variables not substituted; nil when the request
// the response came from is no longer in the file), the environment's name,
// and the response or the error (errText), each part bounded. Credential
// headers are redacted by name here; askAgent redacts the whole text by shape
// afterwards. A "< file" body is named, never read.
func AgentReport(req *Request, env string, resp *Response, errText string) string {
	var b strings.Builder
	switch {
	case req != nil:
		where := "as written in the .http file, variables not substituted"
		if env != "" {
			where += fmt.Sprintf(`; environment "%s"`, env)
		}
		fmt.Fprintf(&b, "Request (%s):\n\n%s\n", where, fencedText(requestText(*req), "http"))
	case resp != nil:
		b.WriteString("The request this response came from is no longer in the file (it was edited).\n")
		fmt.Fprintf(&b, "Request: %s %s\n", resp.Method, redact.String(resp.URL))
	}
	if errText = strings.TrimSpace(errText); errText != "" {
		fmt.Fprintf(&b, "\nIt failed before a response arrived:\n\n%s\n", fencedText(cutBytes(errText, agentErrorBytes), ""))
	}
	if resp != nil {
		b.WriteString("\n" + responseText(resp))
	}
	return strings.TrimRight(b.String(), "\n")
}

// requestText is the request line, headers and a bounded inline body.
func requestText(r Request) string {
	var b strings.Builder
	b.WriteString(r.Method + " " + r.URL)
	if r.Version != "" {
		b.WriteString(" " + r.Version)
	}
	b.WriteString("\n")
	writeHeaders(&b, r.Headers)
	switch {
	case r.BodyFile != "":
		fmt.Fprintf(&b, "\n< %s\n(the body is read from this file; its content is not included)\n", r.BodyFile)
	case r.Body != "":
		body, more := cutLines(r.Body, agentRequestBodyLines, agentRequestBodyBytes)
		b.WriteString("\n" + body + "\n")
		if more > 0 {
			fmt.Fprintf(&b, "(%d more bytes)\n", more)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// responseText is the status, final URL, headers and a bounded display body.
func responseText(r *Response) string {
	var b strings.Builder
	status := r.StatusText
	if status == "" {
		status = fmt.Sprint(r.Status)
	}
	fmt.Fprintf(&b, "Response: %s %s", strings.TrimSpace(r.Proto), status)
	if r.FinalURL != "" && r.FinalURL != r.URL {
		fmt.Fprintf(&b, " (after redirects: %s)", redact.String(r.FinalURL))
	}
	fmt.Fprintf(&b, ", %.0f ms\n\n", r.TimeMs)
	var head strings.Builder
	writeHeaders(&head, r.Headers)
	if head.Len() > 0 {
		fmt.Fprintf(&b, "Headers:\n\n%s\n\n", fencedText(strings.TrimRight(head.String(), "\n"), ""))
	}
	switch {
	case r.Body == "" && r.Size > 0:
		fmt.Fprintf(&b, "Body: %d bytes of %s, not shown.\n", r.Size, r.ContentType)
		return b.String()
	case r.Body == "":
		b.WriteString("The body is empty.\n")
		return b.String()
	}
	body, more := cutLines(r.Body, agentResponseBodyLines, agentResponseBodyBytes)
	if r.Truncated || r.Incomplete {
		more += max(0, int(r.Size)-len(r.Body))
	}
	note := ""
	if more > 0 {
		note = fmt.Sprintf(" (first part; %d more bytes)", more)
	}
	lang := ""
	if r.Kind == KindJSON || r.Kind == KindXML || r.Kind == KindHTML {
		lang = r.Kind
	}
	fmt.Fprintf(&b, "Body%s:\n\n%s\n", note, fencedText(body, lang))
	return b.String()
}

func writeHeaders(b *strings.Builder, headers []Header) {
	for i, h := range headers {
		if i == agentMaxHeaders {
			fmt.Fprintf(b, "(%d more headers)\n", len(headers)-i)
			return
		}
		fmt.Fprintf(b, "%s: %s\n", h.Name, headerValue(h))
	}
}

// headerValue is a header's value for the agent: "[redacted]" for credential
// headers, unless the value is only {{variable}} references.
func headerValue(h Header) string {
	if sensitiveHeader.MatchString(h.Name) && !onlyVars.MatchString(h.Value) {
		// "Bearer {{token}}" keeps the scheme and the variable's name.
		if scheme, rest, ok := strings.Cut(h.Value, " "); ok && onlyVars.MatchString(rest) && !strings.ContainsAny(scheme, "{}=") {
			return scheme + " " + strings.TrimSpace(rest)
		}
		return "[redacted]"
	}
	return cutBytes(h.Value, agentHeaderValueBytes)
}

// cutLines keeps the first lines and bytes of s; more is how many bytes were left out.
func cutLines(s string, lines, bytes int) (kept string, more int) {
	s = strings.TrimRight(s, "\n")
	end := len(s)
	if n := nthNewline(s, lines); n >= 0 {
		end = n
	}
	if end > bytes {
		end = bytes
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
	}
	return s[:end], len(s) - end
}

// nthNewline is the index of the n-th "\n" in s, or -1.
func nthNewline(s string, n int) int {
	at := -1
	for i := 0; i < n; i++ {
		next := strings.IndexByte(s[at+1:], '\n')
		if next < 0 {
			return -1
		}
		at += next + 1
	}
	return at
}

func cutBytes(s string, n int) string {
	kept, more := cutLines(s, 1<<30, n)
	if more > 0 {
		return kept + "…"
	}
	return kept
}

// fencedText is text as a fenced Markdown block, the fence longer than any
// backtick run inside.
func fencedText(text, lang string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + lang + "\n" + text + "\n" + fence
}
