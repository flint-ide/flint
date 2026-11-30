package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"unicode/utf8"

	"flint/internal/cli"
	"flint/internal/redact"
	"flint/internal/remote"
	"flint/internal/remoteproto"
)

// Remote workspaces, stage (b) (docs/design/remote-workspaces-files.md): the
// folder's files, search and git. Each binding checks the machine against the
// settings, the folder against the daemon's hello and the path's shape, bounds
// its texts and builds its protocol params in Go; the daemon checks again and
// resolves the path inside the folder. What comes back is checked by
// remoteproto and is data: it is never written to the local disk, executed or
// rendered as HTML. Logs say the method, the machine and the kind of result,
// never contents, queries, messages or paths.

// Frontend events of a search.
const (
	// eventRemoteSearch carries a RemoteSearchBatch.
	eventRemoteSearch = "remote:search"
	// eventRemoteSearchDone carries a RemoteSearchDone.
	eventRemoteSearchDone = "remote:search-done"
)

// Error prefixes the frontend recognises (like settings-changed:).
const (
	remoteChangedPrefix      = "remote-changed: "
	remoteNotConnectedPrefix = "remote-not-connected: "
	remoteTooLargePrefix     = "remote-too-large: "
	remoteRefusedPrefix      = "remote-refused: "
	remoteTooOldPrefix       = "remote-too-old: "
	remoteBusyPrefix         = "remote-busy: "
)

// RemoteEntry is one entry of a remote directory.
type RemoteEntry struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // file, dir, outside, other
	Size int64  `json:"size"`
}

// RemoteListing is a remote directory.
type RemoteListing struct {
	Entries   []RemoteEntry `json:"entries"`
	Truncated bool          `json:"truncated"`
	Dropped   int           `json:"dropped"`
}

// RemoteStat describes a remote path.
type RemoteStat struct {
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	MTime   int64  `json:"mtime"`
	Version string `json:"version"`
}

// RemoteFile is a remote file's text. Binary: not valid UTF-8 text, Content
// is empty. ReadOnly: only the first MaxEdit bytes are shown (Truncated).
type RemoteFile struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Version   string `json:"version"`
	Binary    bool   `json:"binary"`
	ReadOnly  bool   `json:"readOnly"`
	Truncated bool   `json:"truncated"`
	// Exists is a revision's: the path exists there.
	Exists bool `json:"exists"`
}

// RemoteSaved is the version after a save.
type RemoteSaved struct {
	Version string `json:"version"`
	Size    int64  `json:"size"`
}

// RemoteSearchOptions are a search's fields, as the local search has them.
type RemoteSearchOptions struct {
	Query         string `json:"query"`
	Regex         bool   `json:"regex"`
	CaseSensitive bool   `json:"caseSensitive"`
	WholeWord     bool   `json:"wholeWord"`
	Include       string `json:"include"`
	Exclude       string `json:"exclude"`
}

// RemoteSearchBatch is the event with matches.
type RemoteSearchBatch struct {
	Machine string              `json:"machine"`
	ID      string              `json:"id"`
	Matches []remoteproto.Match `json:"matches"`
}

// RemoteSearchDone is the event that ends a search.
type RemoteSearchDone struct {
	Machine string                    `json:"machine"`
	ID      string                    `json:"id"`
	Summary remoteproto.SearchSummary `json:"summary"`
	Error   string                    `json:"error"`
}

// remoteSearches holds each machine's search in flight, to cancel it.
type remoteSearches struct {
	mu   sync.Mutex
	m    map[string]context.CancelFunc
	last map[string]chan struct{} // closed when the machine's latest search has ended
}

// files checks machine, folder and that the daemon serves files, and returns
// the link and the machine's name.
func (w *RemoteWorkspaceAPI) files(machine, folder string) (*remote.DaemonLink, string, error) {
	l, m, err := w.link(machine)
	if err != nil {
		return nil, "", err
	}
	name := cli.Clean(machineName(m))
	h, ok := l.Hello()
	if !ok {
		return nil, name, fmt.Errorf("%s%w: %s is not connected", remoteNotConnectedPrefix, remote.ErrNotConnected, name)
	}
	if !h.HasFiles() {
		return nil, name, fmt.Errorf("%sFlint on %s is too old to show its files: update it", remoteTooOldPrefix, name)
	}
	if !hasRemoteFolder(h, folder) {
		return nil, name, errors.New("that folder is not one of the folders Flint on the machine serves")
	}
	return l, name, nil
}

func hasRemoteFolder(h remoteproto.HelloResult, folder string) bool {
	for _, f := range h.Folders {
		if f.Path == folder {
			return true
		}
	}
	return false
}

// request runs one method and maps its failure to the sentence the UI shows.
func (w *RemoteWorkspaceAPI) request(machine, folder, method string, params, result any) error {
	l, name, err := w.files(machine, folder)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(w.app.quitContextOrBackground())
	defer cancel()
	err = l.Request(ctx, method, params, result)
	kind := "ok"
	if err != nil {
		err, kind = w.fileError(name, err)
	}
	slog.Info("remote files", "machine", machine, "method", method, "result", kind)
	return err
}

// fileError maps an error of a stage (b) call: the code's prefix, then a
// cleaned, bounded sentence.
func (w *RemoteWorkspaceAPI) fileError(name string, err error) (error, string) {
	var ref *remoteproto.Refusal
	switch {
	case errors.As(err, &ref):
		msg := cli.Clean(redact.String(ref.Message))
		switch ref.Code {
		case remoteproto.CodeConflict:
			if ref.Version != nil {
				return errors.New(remoteChangedPrefix + ref.Version.Version), "conflict"
			}
			return errors.New(remoteChangedPrefix), "conflict"
		case remoteproto.CodeTooLarge:
			return errors.New(remoteTooLargePrefix + msg), "too large"
		case remoteproto.CodeRefused:
			return errors.New(remoteRefusedPrefix + msg), "refused"
		case remoteproto.CodeBusy:
			return fmt.Errorf("%sFlint on %s is busy: try again", remoteBusyPrefix, name), "busy"
		}
		return fmt.Errorf("Flint on %s refused: %s", name, msg), "error"
	case errors.Is(err, remote.ErrNotConnected), errors.Is(err, remote.ErrClosed):
		return fmt.Errorf("%sNot connected to %s", remoteNotConnectedPrefix, name), "not connected"
	case errors.Is(err, remote.ErrNoCode):
		return fmt.Errorf("%sFlint on %s is too old for language servers and debugging: update it", remoteTooOldPrefix, name), "too old"
	case errors.Is(err, remote.ErrNoFiles):
		return fmt.Errorf("%sFlint on %s is too old to show its files: update it", remoteTooOldPrefix, name), "too old"
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s did not answer in time", name), "timeout"
	}
	return errors.New(cli.Clean(redact.String(err.Error()))), "error"
}

func checkTarget(path string) error {
	if err := remoteproto.CheckPath(path); err != nil {
		return fmt.Errorf("invalid path: %w", err)
	}
	return nil
}

// ListDir lists one directory of the folder ("" is the folder itself).
func (w *RemoteWorkspaceAPI) ListDir(machine, folder, path string) (RemoteListing, error) {
	if err := checkTarget(path); err != nil {
		return RemoteListing{}, err
	}
	var res remoteproto.ListResult
	if err := w.request(machine, folder, remoteproto.MethodList, remoteproto.Target{Folder: folder, Path: path}, &res); err != nil {
		return RemoteListing{}, err
	}
	if err := res.Check(); err != nil {
		return RemoteListing{}, w.notUnderstood(machine, remoteproto.MethodList)
	}
	out := RemoteListing{Entries: make([]RemoteEntry, 0, len(res.Entries)), Truncated: res.Truncated, Dropped: res.Dropped}
	for _, e := range res.Entries {
		out.Entries = append(out.Entries, RemoteEntry{Name: e.Name, Kind: e.Kind, Size: e.Size})
	}
	return out, nil
}

func (w *RemoteWorkspaceAPI) notUnderstood(machine, method string) error {
	name := machine
	if m, ok := w.machine(machine); ok {
		name = machineName(m)
	}
	slog.Warn("remote reply not understood", "machine", machine, "method", method)
	return fmt.Errorf("Flint on %s %w", cli.Clean(name), remoteproto.ErrUnderstand)
}

// StatFile describes a path of the folder.
func (w *RemoteWorkspaceAPI) StatFile(machine, folder, path string) (RemoteStat, error) {
	if err := checkTarget(path); err != nil {
		return RemoteStat{}, err
	}
	var res remoteproto.StatResult
	if err := w.request(machine, folder, remoteproto.MethodStat, remoteproto.Target{Folder: folder, Path: path}, &res); err != nil {
		return RemoteStat{}, err
	}
	if res.Check() != nil {
		return RemoteStat{}, w.notUnderstood(machine, remoteproto.MethodStat)
	}
	return RemoteStat{Kind: res.Kind, Size: res.Size, MTime: res.MTime, Version: res.Version}, nil
}

// text turns a reply's bytes into what the editor shows: valid UTF-8 without
// NUL, or binary, whatever the remote said. A truncated text is cut at a
// character boundary.
func remoteText(res remoteproto.ReadResult, b []byte) RemoteFile {
	f := RemoteFile{Size: res.Size, Binary: res.Binary, Truncated: res.Truncated, Version: res.Version, Exists: res.Exists || res.Data != ""}
	if res.Binary {
		return f
	}
	if res.Truncated {
		for i := 0; i < utf8.UTFMax && len(b) > 0 && !utf8.Valid(b); i++ {
			b = b[:len(b)-1]
		}
	}
	if !utf8.Valid(b) || strings.IndexByte(string(b[:min(len(b), 8000)]), 0) >= 0 {
		f.Binary, f.Version, f.Truncated = true, "", false
		return f
	}
	f.Content = string(b)
	f.ReadOnly = res.Truncated
	if res.Truncated {
		f.Version = "" // a part of the file has no version to save against
	}
	return f
}

// ReadFile reads a regular file of the folder: at most 512 KiB, shown
// read-only when the file is bigger.
func (w *RemoteWorkspaceAPI) ReadFile(machine, folder, path string) (RemoteFile, error) {
	if err := checkTarget(path); err != nil {
		return RemoteFile{}, err
	}
	if path == "" {
		return RemoteFile{}, errors.New("a file is needed")
	}
	var res remoteproto.ReadResult
	if err := w.request(machine, folder, remoteproto.MethodRead, remoteproto.Target{Folder: folder, Path: path}, &res); err != nil {
		return RemoteFile{}, err
	}
	b, err := res.Decode()
	if err != nil || (res.Binary && len(b) > 0) {
		return RemoteFile{}, w.notUnderstood(machine, remoteproto.MethodRead)
	}
	f := remoteText(res, b)
	f.Path, f.Exists = path, true
	return f, nil
}

// WriteFile saves a file of the folder, when it is still at version expect on
// the machine; a changed file is the error "remote-changed: <version>".
func (w *RemoteWorkspaceAPI) WriteFile(machine, folder, path, content, expect string) (RemoteSaved, error) {
	if err := checkTarget(path); err != nil {
		return RemoteSaved{}, err
	}
	switch {
	case path == "":
		return RemoteSaved{}, errors.New("a file is needed")
	case len(content) > remoteproto.MaxEdit:
		return RemoteSaved{}, fmt.Errorf("%sthe file is more than a remote workspace can edit (%d KiB)", remoteTooLargePrefix, remoteproto.MaxEdit>>10)
	case !utf8.ValidString(content):
		return RemoteSaved{}, errors.New("the text is not valid UTF-8")
	case remoteproto.CheckVersion(expect) != nil:
		return RemoteSaved{}, errors.New("this tab has no version of the file to save against: reload it")
	}
	p := remoteproto.WriteParams{
		Target: remoteproto.Target{Folder: folder, Path: path}, Data: base64.StdEncoding.EncodeToString([]byte(content)), Expect: expect,
	}
	var res remoteproto.Version
	if err := w.request(machine, folder, remoteproto.MethodWrite, p, &res); err != nil {
		return RemoteSaved{}, err
	}
	if res.Check() != nil {
		return RemoteSaved{}, w.notUnderstood(machine, remoteproto.MethodWrite)
	}
	return RemoteSaved{Version: res.Version, Size: res.Size}, nil
}

// GitStatus is the folder's `git status` on the machine.
func (w *RemoteWorkspaceAPI) GitStatus(machine, folder string) (remoteproto.GitStatus, error) {
	var res remoteproto.GitStatus
	if err := w.request(machine, folder, remoteproto.MethodGitStatus, struct {
		Folder string `json:"folder"`
	}{folder}, &res); err != nil {
		return remoteproto.GitStatus{}, err
	}
	if res.Check() != nil {
		return remoteproto.GitStatus{}, w.notUnderstood(machine, remoteproto.MethodGitStatus)
	}
	if res.Files == nil {
		res.Files = []remoteproto.GitFile{}
	}
	return res, nil
}

// GitShow is a file's text at HEAD (the left side of a diff).
func (w *RemoteWorkspaceAPI) GitShow(machine, folder, path string) (RemoteFile, error) {
	p := remoteproto.GitShowParams{Target: remoteproto.Target{Folder: folder, Path: path}, Rev: "HEAD"}
	if err := p.Check(); err != nil {
		return RemoteFile{}, fmt.Errorf("invalid path: %w", err)
	}
	var res remoteproto.ReadResult
	if err := w.request(machine, folder, remoteproto.MethodGitShow, p, &res); err != nil {
		return RemoteFile{}, err
	}
	b, err := res.Decode()
	if err != nil {
		return RemoteFile{}, w.notUnderstood(machine, remoteproto.MethodGitShow)
	}
	f := remoteText(res, b)
	f.Path, f.Version = path, ""
	return f, nil
}

// GitCommit commits the paths of the folder with message. The machine
// refuses it in a folder in Restricted Mode there, as a commit runs hooks.
func (w *RemoteWorkspaceAPI) GitCommit(machine, folder, message string, paths []string) (string, error) {
	p := remoteproto.GitCommitParams{Folder: folder, Message: message, Paths: paths}
	if err := p.Check(); err != nil {
		return "", err
	}
	var res remoteproto.GitCommitResult
	if err := w.request(machine, folder, remoteproto.MethodGitCommit, p, &res); err != nil {
		return "", err
	}
	if res.Check() != nil {
		return "", w.notUnderstood(machine, remoteproto.MethodGitCommit)
	}
	return res.Hash, nil
}

// StartSearch starts a search of the folder, ending the machine's running
// one. Matches arrive as remote:search events with id, and remote:search-done
// ends it (also when it was cancelled).
func (w *RemoteWorkspaceAPI) StartSearch(machine, folder, id string, opts RemoteSearchOptions) error {
	if err := checkRemoteID(id, "search id"); err != nil {
		return err
	}
	p := remoteproto.SearchParams{
		Folder: folder, Query: opts.Query, Regex: opts.Regex, CaseSensitive: opts.CaseSensitive, WholeWord: opts.WholeWord,
		Include: opts.Include, Exclude: opts.Exclude,
	}
	p.Token = "00000000" // the link sets its own; the shape is checked here
	if err := p.Check(); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	l, name, err := w.files(machine, folder)
	if err != nil {
		return err
	}
	ss := &w.app.remoteSearches
	ctx, cancel := context.WithCancel(w.app.quitContextOrBackground())
	ss.mu.Lock()
	if ss.m == nil {
		ss.m, ss.last = map[string]context.CancelFunc{}, map[string]chan struct{}{}
	}
	if old := ss.m[machine]; old != nil {
		old()
	}
	ss.m[machine] = cancel
	prev, ended := ss.last[machine], make(chan struct{})
	ss.last[machine] = ended
	ss.mu.Unlock()
	go func() {
		defer close(ended)
		defer cancel()
		if prev != nil { // the link takes searches in order: the one this ends has gone
			<-prev
		}
		sum, err := l.Search(ctx, p, func(ms []remoteproto.Match) {
			w.app.emit(eventRemoteSearch, RemoteSearchBatch{Machine: machine, ID: id, Matches: ms})
		})
		done := RemoteSearchDone{Machine: machine, ID: id, Summary: sum}
		kind := "ok"
		if err != nil {
			e, k := w.fileError(name, err)
			if errors.Is(err, context.Canceled) {
				e, k = errors.New("cancelled"), "cancelled"
			}
			done.Error, kind = e.Error(), k
		}
		slog.Info("remote files", "machine", machine, "method", remoteproto.MethodSearch, "result", kind)
		w.app.emit(eventRemoteSearchDone, done)
	}()
	return nil
}

// CancelSearch ends the machine's running search.
func (w *RemoteWorkspaceAPI) CancelSearch(machine string) error {
	if !remoteMachineID.MatchString(machine) {
		return errors.New("unknown machine")
	}
	ss := &w.app.remoteSearches
	ss.mu.Lock()
	cancel := ss.m[machine]
	delete(ss.m, machine)
	ss.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}
