package markdown

import (
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/op/paint"
)

type imgState uint8

const (
	imgLoading imgState = iota
	imgReady
	imgFailed
	imgTooLarge
	imgBlocked // remote, and the user hasn't asked for remote images
)

// imageEntry is one image a document refers to. Its fields are written on
// the UI goroutine only (loads report through View.results).
type imageEntry struct {
	src   string
	err   error
	state imgState
	img   image.Image
	w, h  int
	op    paint.ImageOp
	made  bool
}

func (e *imageEntry) imageOp() paint.ImageOp {
	if !e.made {
		e.op = paint.NewImageOp(e.img)
		e.made = true
	}
	return e.op
}

type loadResult struct {
	src      string
	img      image.Image
	tooLarge bool
	err      error
}

func isRemote(src string) bool {
	l := strings.ToLower(src)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// image returns the entry of src, starting its load the first time.
func (v *View) image(src string) *imageEntry {
	if e, ok := v.images[src]; ok {
		return e
	}
	e := &imageEntry{src: src}
	v.images[src] = e
	switch {
	case isRemote(src):
		if !v.allowRemote {
			e.state = imgBlocked
			return e
		}
		v.startLoad(e)
	case strings.HasPrefix(strings.ToLower(src), "data:"):
		v.startLoad(e)
	default:
		if v.resolveLocal(src) == "" {
			e.state = imgFailed
			return e
		}
		v.startLoad(e)
	}
	return e
}

// resolveLocal returns the absolute path of a relative image, or "" when it
// can't be shown (no base file, or outside every root).
func (v *View) resolveLocal(src string) string {
	abs := ResolveRelative(v.opt.Path, src)
	if abs == "" || len(v.opt.Roots) == 0 {
		return ""
	}
	for _, r := range v.opt.Roots {
		if Inside(abs, r) {
			return abs
		}
	}
	return ""
}

func (v *View) startLoad(e *imageEntry) {
	e.state = imgLoading
	src, roots, fetch := e.src, v.opt.Roots, v.opt.Fetch
	local := ""
	if !isRemote(src) && !strings.HasPrefix(strings.ToLower(src), "data:") {
		local = v.resolveLocal(src)
	}
	v.wg.Add(1)
	go func() {
		defer v.wg.Done()
		res := loadResult{src: src}
		var data []byte
		var err error
		switch {
		case local != "":
			data, res.tooLarge, err = readInside(local, roots)
		case strings.HasPrefix(strings.ToLower(src), "data:"):
			data, err = decodeDataURL(src)
		default:
			if fetch == nil {
				fetch = fetchHTTP
			}
			data, err = fetch(src)
			if err == nil && len(data) > MaxImageBytes {
				res.tooLarge, data = true, nil
			}
		}
		if err == nil && !res.tooLarge {
			res.img, err = DecodeImage(data, src)
		}
		res.err = err
		v.mu.Lock()
		v.results = append(v.results, res)
		v.mu.Unlock()
		if v.opt.Invalidate != nil {
			v.opt.Invalidate()
		}
	}()
}

// drainResults applies finished loads; it reports whether any entry changed.
func (v *View) drainResults() bool {
	v.mu.Lock()
	rs := v.results
	v.results = nil
	v.mu.Unlock()
	for _, r := range rs {
		e := v.images[r.src]
		if e == nil {
			continue
		}
		switch {
		case r.tooLarge:
			e.state = imgTooLarge
		case r.err != nil:
			e.state, e.err = imgFailed, r.err
		default:
			b := r.img.Bounds()
			e.img, e.w, e.h, e.state = r.img, b.Dx(), b.Dy(), imgReady
			e.made = false
		}
	}
	return len(rs) > 0
}

// readInside reads a file lying inside one of roots once symlinks are
// resolved (so a link can't lead out of the open folders), the rule of
// internal/preview.ReadImage. A file over MaxImageBytes is not read.
func readInside(path string, roots []string) (data []byte, tooLarge bool, err error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, false, err
	}
	ok := false
	for _, root := range roots {
		r, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		if real == r || strings.HasPrefix(real, r+string(filepath.Separator)) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, false, fmt.Errorf("outside the open folders: %s", path)
	}
	return readFileCapped(real)
}

// readFileCapped reads a regular file, up to MaxImageBytes.
func readFileCapped(real string) ([]byte, bool, error) {
	info, err := os.Stat(real)
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, fmt.Errorf("not a file: %s", filepath.Base(real))
	}
	if info.Size() > MaxImageBytes {
		return nil, true, nil
	}
	data, err := os.ReadFile(real)
	return data, false, err
}

func decodeDataURL(u string) ([]byte, error) {
	head, body, ok := strings.Cut(u, ",")
	if !ok || !strings.HasSuffix(strings.ToLower(head), ";base64") {
		return nil, fmt.Errorf("unsupported data URL")
	}
	return base64.StdEncoding.DecodeString(body)
}

// fetchHTTP is the default remote fetch: GET with a timeout and the size cap.
func fetchHTTP(url string) ([]byte, error) {
	c := http.Client{Timeout: 20 * time.Second}
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
}
