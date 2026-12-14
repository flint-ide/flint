package run

import (
	"path"
	"strconv"
	"strings"
	"sync"

	"flint/internal/runconfig"
	"flint/internal/runner"
	"flint/internal/testrun"
	"flint/nativeui/shell"
)

// profileFile is one file of a profile tab: CPU and memory profiles of a
// test run are two (ProfileFile).
type profileFile struct {
	label, path string
	// sampleType is shown first ("" = the profile's default).
	sampleType string
}

// profileDoc is a profile tab's data (ProfileDoc).
type profileDoc struct {
	id, title string
	files     []profileFile
	// dir is the temporary directory Flint made for the files; removed
	// with the tab.
	dir        string
	file       int
	sampleType string
	report     *Report
	loading    bool
	err        string
	// seq is the latest report request, so a slow load doesn't overwrite
	// a newer one.
	seq  int
	view *profileView
}

type profileState struct {
	docs map[string]*profileDoc
	// collecting: recordings in progress, run session key → recording id.
	collecting map[string]string
}

// OpenProfile opens a profile tab; report is already loaded for files[0]
// when not nil (openProfile). It returns the profile's id.
func (a *Area) openProfile(title string, files []profileFile, dir string, report *Report) string {
	id := a.NewID()
	doc := &profileDoc{id: id, title: title, files: files, dir: dir, report: report, loading: report == nil}
	if report != nil {
		doc.sampleType = report.SampleType
	} else if len(files) > 0 {
		doc.sampleType = files[0].sampleType
	}
	doc.view = newProfileView(a, doc)
	a.prof.docs[id] = doc
	a.s.OpenTab(shell.Tab{ID: ProfileTabID(id), Kind: ProfileTabKind, Title: title, Content: doc.view})
	if report == nil {
		a.loadReport(doc)
	}
	return id
}

// loadReport loads the report of the shown file and sample type.
func (a *Area) loadReport(doc *profileDoc) {
	if doc.file >= len(doc.files) {
		return
	}
	f := doc.files[doc.file]
	doc.seq++
	seq, st := doc.seq, doc.sampleType
	doc.loading, doc.err = true, ""
	shell.Go(a.s, func() (Report, error) { return a.b.Open(f.path, st) }, func(r Report, err error) {
		if doc.seq != seq || a.prof.docs[doc.id] != doc {
			return
		}
		doc.loading = false
		if err != nil {
			doc.report, doc.err = nil, err.Error()
		} else {
			doc.report, doc.sampleType = &r, r.SampleType
		}
		doc.view.reportChanged()
		a.s.Invalidate()
	})
}

// selectProfileFile shows another file (CPU / memory) in its preferred
// sample type.
func (a *Area) selectProfileFile(doc *profileDoc, i int) {
	if doc.file == i || i < 0 || i >= len(doc.files) {
		return
	}
	doc.file, doc.sampleType = i, doc.files[i].sampleType
	a.loadReport(doc)
}

func (a *Area) selectSampleType(doc *profileDoc, st string) {
	if doc.sampleType == st {
		return
	}
	doc.sampleType = st
	a.loadReport(doc)
}

// closeProfile forgets a closed profile and deletes its temporary files.
func (a *Area) closeProfile(id string) {
	doc := a.prof.docs[id]
	delete(a.prof.docs, id)
	if doc != nil && doc.dir != "" {
		dir := doc.dir
		go func() { _ = a.b.Discard(dir) }()
	}
}

// ProfileTests runs Go tests with CPU and memory profiling in the Tests
// tab, then opens the profile (profileTests).
func (a *Area) ProfileTests(req testrun.Request) {
	if req.Lang != testrun.LangGo {
		a.s.Toast("Profiling is supported for Go tests", shell.ToastError)
		return
	}
	var mu sync.Mutex
	var started *ProfiledTests
	a.RunTests(req, &testLaunch{
		start: func(runID string, _, _ int) (string, error) {
			p, err := a.b.ProfileStartTests(runID, req, true)
			if err != nil {
				return "", err
			}
			mu.Lock()
			started = &p
			mu.Unlock()
			return p.Title, nil
		},
		onExit: func(exit *runner.Result) {
			mu.Lock()
			run := started
			mu.Unlock()
			if run != nil {
				a.openTestProfile(*run, exit)
			}
		},
		again: func() { a.ProfileTests(req) },
	})
}

func (a *Area) openTestProfile(run ProfiledTests, exit *runner.Result) {
	discard := func() { go func() { _ = a.b.Discard(run.Dir) }() }
	if exit == nil || exit.Stopped || exit.Error != "" {
		discard()
		return
	}
	shell.Go(a.s, func() (Report, error) { return a.b.Open(run.Files.CPU, "") }, func(r Report, err error) {
		if err != nil {
			discard()
			a.s.Toast("No profile was written (did the tests build?)", shell.ToastError)
			return
		}
		files := []profileFile{{label: "CPU", path: run.Files.CPU}}
		// alloc_space: what the tests allocated; in-use memory at exit says little about a test.
		if run.Files.Mem != "" {
			files = append(files, profileFile{label: "Memory", path: run.Files.Mem, sampleType: "alloc_space"})
		}
		title := run.Title
		if strings.HasPrefix(title, "Profile ") {
			title = "Profile: " + strings.TrimPrefix(title, "Profile ")
		}
		a.openProfile(title, files, run.Dir, &r)
	})
}

// ProfileTestAt profiles one Go test.
func (a *Area) ProfileTestAt(p, name string) {
	a.ProfileTests(testrun.Request{Lang: testrun.LangGo, Dirs: []string{dirOf(p)}, Tests: []string{name}})
}

// ProfileTestsInFile profiles a Go test file's tests.
func (a *Area) ProfileTestsInFile(p string) {
	a.ProfileTests(testrun.Request{Lang: testrun.LangGo, Dirs: []string{dirOf(p)}, File: p})
}

// ProfileTestsInPackage profiles the file's package's tests.
func (a *Area) ProfileTestsInPackage(p string) {
	a.ProfileTests(testrun.Request{Lang: testrun.LangGo, Dirs: []string{dirOf(p)}})
}

// ProfileSelected profiles the selected configuration.
func (a *Area) ProfileSelected() {
	if c, ok := a.Selected(); ok {
		a.ProfileConfiguration(c, a.root)
	}
}

// ProfileConfiguration records a CPU profile from c's profileURL, starting
// it first when it isn't running (profileConfiguration). Without a
// profileURL the editor opens.
func (a *Area) ProfileConfiguration(c runconfig.Config, root string) {
	if root == "" {
		return
	}
	if c.ProfileURL == "" {
		a.s.Toast("Set a Profile URL (the program's net/http/pprof endpoint) to profile "+c.Name, shell.ToastError)
		a.EditConfig(c)
		return
	}
	key := ConfigKey(root, c.ID)
	if a.prof.collecting[key] != "" {
		a.s.Toast("Already profiling "+c.Name, shell.ToastInfo)
		return
	}
	collect := func() {
		sess := a.sessions[key]
		if sess == nil || !sess.running {
			return // failed to start; the run tab says why
		}
		recording := a.NewID()
		a.prof.collecting[key] = recording
		a.s.Toast("Profiling "+c.Name+"…", shell.ToastInfo)
		runID := sess.runID
		shell.Go(a.s, func() (Collected, error) { return a.b.Collect(recording, runID, c) }, func(got Collected, err error) {
			delete(a.prof.collecting, key)
			if err != nil {
				a.s.Toast("Profile "+c.Name+": "+err.Error(), shell.ToastError)
				return
			}
			label := path.Base(got.Path)
			if got.Seconds > 0 {
				label = "CPU (" + strconv.Itoa(got.Seconds) + " s)"
			}
			a.openProfile("Profile: "+c.Name, []profileFile{{label: label, path: got.Path}}, got.Dir, nil)
		})
	}
	if sess := a.sessions[key]; sess == nil || !sess.running {
		a.RunConfiguration(c, root, collect)
		return
	}
	collect()
}

// isProfiling: a recording of key ("" for any) is in progress.
func (a *Area) isProfiling(key string) bool {
	if key == "" {
		return len(a.prof.collecting) > 0
	}
	return a.prof.collecting[key] != ""
}

// cancelProfiling stops recordings (of one session, or all for "").
func (a *Area) cancelProfiling(key string) {
	for k, id := range a.prof.collecting {
		if key == "" || k == key {
			go a.b.ProfileCancel(id)
		}
	}
}

// OpenProfileFile opens a .pprof file from disk (never deleted by Flint).
func (a *Area) OpenProfileFile() {
	shell.Go(a.s, a.b.ChooseFile, func(p string, err error) {
		if err != nil {
			a.s.Toast("Open profile: "+err.Error(), shell.ToastError)
			return
		}
		if p != "" {
			a.openProfile(path.Base(p), []profileFile{{label: path.Base(p), path: p}}, "", nil)
		}
	})
}
