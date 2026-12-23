package httpfile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Requests Flint sends for a check rather than on the user's ▶ (a request a
// workflow declares at its gate): found by name, compared with what the user
// saw, sent without cookies or redirects, and kept out of the history.

// Named is the one request called name in src.
func Named(src, name string) (Request, error) {
	var found []Request
	for _, r := range Parse(src).Requests {
		if r.Name == name {
			found = append(found, r)
		}
	}
	switch len(found) {
	case 0:
		return Request{}, fmt.Errorf("it has no request named %q", name)
	case 1:
		return found[0], nil
	}
	return Request{}, fmt.Errorf("%d of its requests are named %q", len(found), name)
}

// PrepareNamed prepares the request called name of t.Text (t.Line is not
// used) and identifies it: sum changes with everything the file says about
// the request (its line, headers, body, directives and the variables above
// it) and with the server it goes to, not with a value like {{$uuid}} or a
// token in an environment. A body read from another file is refused: sum
// would not cover it.
func PrepareNamed(t Target, name string, now func() time.Time) (p Prepared, sum string, err error) {
	file := Parse(t.Text)
	req, err := Named(t.Text, name)
	if err != nil {
		return Prepared{}, "", err
	}
	if req.BodyFile != "" {
		return Prepared{}, "", errors.New("its body is another file: write the body into the request")
	}
	t.Line = req.Line
	if p, err = Prepare(t, now); err != nil {
		return Prepared{}, "", err
	}
	u, err := url.Parse(p.URL)
	if err != nil || u.Host == "" || u.Scheme != "http" && u.Scheme != "https" {
		return Prepared{}, "", errors.New("its URL is not an http or https address")
	}
	said := []string{t.Env, u.Scheme, u.Host, req.Method, req.URL, req.Body, fmt.Sprint(req.NoRedirect, req.Timeout)}
	for _, h := range req.Headers {
		said = append(said, h.Name, h.Value)
	}
	said = append(said, "")
	for _, v := range file.Vars {
		if v.Line < req.Line {
			said = append(said, v.Name, v.Value)
		}
	}
	raw, _ := json.Marshal(said) // strings only: cannot fail
	hash := sha256.Sum256(raw)
	return p, hex.EncodeToString(hash[:]), nil
}

// LocalAddr is the "host:port" p goes to when that is this computer's
// loopback, "" otherwise.
func (p Prepared) LocalAddr() string {
	u, err := url.Parse(p.URL)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(host, port)
}

// ShownURL is p's URL without its user info and the values of its query,
// which may come from an environment.
func (p Prepared) ShownURL() string { return agentURLs(p.URL) }

// Written is the request as its file writes it, its variables not filled in
// and credentials left out.
func Written(r Request) string { return requestText(r) }

// Answer is what a server answered to Probe.
type Answer struct {
	Status     int
	StatusText string
	Header     http.Header
	// Body is its beginning, at most Probe's limit; Cut says there was more.
	Body []byte
	Cut  bool
}

// Probe sends p once: no cookies, no redirect followed, at most limit bytes
// of the body read, nothing kept.
func (c *Client) Probe(ctx context.Context, p Prepared, timeout time.Duration, limit int64) (*Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := newRequest(ctx, p)
	if err != nil {
		return nil, err
	}
	req.Close = true // no connection kept to a server that will be gone
	client := &http.Client{Transport: c.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New(agentURLs(c.explain(ctx, "", err, timeout).Error()))
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, errors.New(agentURLs(c.explain(ctx, "", err, timeout).Error()))
	}
	a := &Answer{Status: resp.StatusCode, StatusText: resp.Status, Header: resp.Header, Body: body}
	if int64(len(body)) > limit {
		a.Body, a.Cut = body[:limit], true
	}
	if !resp.Uncompressed {
		a.Body = decode(a.Body, resp.Header.Get("Content-Encoding"), limit)
	}
	return a, nil
}

// Excerpt is the answer as text for a record: the status, the headers
// (credentials left out by name) and the start of a text body, at most max
// bytes.
func (a *Answer) Excerpt(max int) string {
	var b strings.Builder
	b.WriteString(a.StatusText + "\n")
	writeHeaders(&b, responseHeaders(&http.Response{Header: a.Header}))
	switch shown := formatBody(a.Body, a.Header.Get("Content-Type"), DisplayLimit); {
	case shown.kind == KindEmpty:
	case shown.text == "":
		fmt.Fprintf(&b, "\n(%d bytes of %s)\n", len(a.Body), shown.contentType)
	default:
		b.WriteString("\n" + shown.text)
	}
	return cutBytes(b.String(), max)
}

// Hide replaces in s the credentials p was sent with: a server may repeat
// them in its answer.
func (p Prepared) Hide(s string) string {
	for _, h := range p.Headers {
		if !sensitiveHeader.MatchString(h.Name) {
			continue
		}
		for _, v := range append(strings.Fields(h.Value), h.Value) {
			if len(v) >= minHidden && !authSchemes[strings.ToLower(v)] {
				s = strings.ReplaceAll(s, v, "[redacted]")
			}
		}
	}
	return s
}

// minHidden is the shortest value Hide looks for: a shorter one is in every
// text.
const minHidden = 6
