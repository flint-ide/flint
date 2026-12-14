package httpclient

import (
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
)

// Pure helpers of the HTTP client, ported from lib/httpFiles.ts.

var httpFileRe = regexp.MustCompile(`(?i)\.(http|rest)$`)

// IsHTTPFile reports whether path is a request file the HTTP client handles
// (isHttpFile).
func IsHTTPFile(path string) bool { return httpFileRe.MatchString(path) }

// EnvDir is the folder whose http-client.env.json files apply to a request
// file (envDir).
func EnvDir(path string) string {
	i := strings.LastIndexAny(path, `/`+string(filepath.Separator))
	if i > 0 {
		return path[:i]
	}
	return "/"
}

// FormatBytes is "1.2 KB" style sizes for response bodies (formatBytes).
func FormatBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/1024/1024)
}

// FormatTime is a response time: whole milliseconds below a second, else
// seconds (formatTime).
func FormatTime(ms float64) string {
	switch {
	case ms < 1:
		return "<1 ms"
	case ms < 1000:
		return fmt.Sprintf("%d ms", int64(math.Round(ms)))
	}
	return fmt.Sprintf("%.2f s", ms/1000)
}

// Tone is the colour class of an HTTP status (StatusTone).
type Tone string

const (
	ToneOK          Tone = "ok"
	ToneRedirect    Tone = "redirect"
	ToneClientError Tone = "client-error"
	ToneServerError Tone = "server-error"
	ToneInfo        Tone = "info"
)

// StatusTone is the colour class of an HTTP status code (statusTone).
func StatusTone(status int) Tone {
	switch {
	case status >= 500:
		return ToneServerError
	case status >= 400:
		return ToneClientError
	case status >= 300:
		return ToneRedirect
	case status >= 200:
		return ToneOK
	}
	return ToneInfo
}

var extensions = map[string]string{
	"application/json": "json",
	"application/xml":  "xml",
	"text/xml":         "xml",
	"text/html":        "html",
	"text/plain":       "txt",
	"text/csv":         "csv",
	"image/png":        "png",
	"image/jpeg":       "jpg",
	"image/gif":        "gif",
	"image/svg+xml":    "svg",
	"image/webp":       "webp",
	"application/pdf":  "pdf",
	"application/zip":  "zip",
}

var (
	unsafeName = regexp.MustCompile(`[^\w.-]+`)
	hasExt     = regexp.MustCompile(`\.\w{1,5}$`)
)

// SuggestedFileName is the name "Save to file" suggests: the URL's last
// segment with a fitting extension (suggestedFileName).
func SuggestedFileName(rawURL, contentType, kind string) string {
	last := ""
	if u, err := url.Parse(rawURL); err == nil && u.Scheme != "" {
		segs := strings.Split(u.Path, "/")
		for i := len(segs) - 1; i >= 0; i-- {
			if segs[i] != "" {
				last = segs[i]
				break
			}
		}
	}
	base := unsafeName.ReplaceAllString(last, "_")
	if base == "" {
		base = "response"
	}
	if hasExt.MatchString(base) {
		return base
	}
	ext := extensions[contentType]
	if ext == "" {
		switch kind {
		case "json":
			ext = "json"
		case "xml":
			ext = "xml"
		case "binary", "image":
			ext = "bin"
		default:
			ext = "txt"
		}
	}
	return base + "." + ext
}

// BodyLanguagePath is the file name whose language highlights a body of
// kind (bodyLanguagePath).
func BodyLanguagePath(kind string) string {
	switch kind {
	case "json":
		return "body.json"
	case "xml":
		return "body.xml"
	case "html":
		return "body.html"
	}
	return "body.txt"
}

// FreeHTTPFileName is the first free name among requests.http,
// requests-2.http, … (freeHttpFileName).
func FreeHTTPFileName(taken map[string]bool) string {
	if !taken["requests.http"] {
		return "requests.http"
	}
	for i := 2; ; i++ {
		name := fmt.Sprintf("requests-%d.http", i)
		if !taken[name] {
			return name
		}
	}
}

// FileTemplate is the content of a new request file (HTTP_FILE_TEMPLATE);
// keys is Mod+Enter formatted for the platform.
func FileTemplate(keys string) string {
	return "# Requests to your API. Put the cursor in a request and press " + keys + ` (or click ▶) to send it.
# Variables: @name = value here, or per environment in http-client.env.json next to this file
# (secrets in http-client.private.env.json, which belongs in .gitignore).
@baseUrl = http://localhost:8080

### Health check
GET {{baseUrl}}/health
Accept: application/json

### Create an item
POST {{baseUrl}}/items
Content-Type: application/json

{
  "id": "{{$uuid}}",
  "createdAt": {{$timestamp}}
}
`
}

// ShortURL is a URL's path and query (shortUrl in HttpResponseView.tsx).
func ShortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if u.RawQuery != "" || u.ForceQuery {
		p += "?" + u.RawQuery
	}
	return p
}
