package devcontainer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"flint/internal/devcontainer"
	"flint/internal/feature"
	"flint/internal/runconfig"
	"flint/internal/shellenv"
)

const (
	stateKey = "devContainers"
	// maxRecords bounds the projects remembered; the oldest go first.
	maxRecords = 50
	// eventChanged tells the frontend that a folder's Status changed.
	eventChanged = "devcontainer:changed"

	// attachTimeout bounds what follows a start: docker inspect and one
	// `devcontainer exec`, which runs the user's shell profile.
	attachTimeout = time.Minute
	checkTimeout  = 10 * time.Second
	stopTimeout   = time.Minute
)

// record is what Flint remembers about a project (state.json).
type record struct {
	Root   string `json:"root"`
	Config string `json:"config"`
	// Allowed is the fingerprint of what the user said yes to.
	Allowed string `json:"allowed"`
	// The container Flint started, to find it again; Made is the
	// configuration's fingerprint when it was created.
	Container string `json:"container,omitempty"`
	User      string `json:"user,omitempty"`
	Folder    string `json:"folder,omitempty"`
	Made      string `json:"made,omitempty"`
}

// The states of a project's container.
const (
	stateStopped  = "stopped"
	stateStarting = "starting"
	stateRunning  = "running"
	stateStopping = "stopping"
)

// project is an open folder's container now.
type project struct {
	state  string
	config string
	// container is set while running.
	container *devcontainer.Container
	// run is the run tab of the last start, err why it failed.
	run, err string
	// attaching: Flint looks for the container of an earlier session.
	attaching bool
}

func (p *project) busy() bool { return p.state == stateStarting || p.state == stateStopping }

type manager struct {
	host feature.Host

	mu       sync.Mutex
	projects map[string]*project
	records  []record
	loaded   bool
}

func newManager(h feature.Host) *manager {
	return &manager{host: h, projects: map[string]*project{}}
}

var (
	errBusy       = errors.New("the dev container is being started or stopped")
	errRestricted = errors.New("the folder is in Restricted Mode: trust it to start its dev container")
	errLost       = errors.New("the dev container is no longer running. Start it again, or run this once more to use this computer")
)

// check refuses what no call may go past: a system without dev containers, a
// folder that is not open, Restricted Mode.
func (m *manager) check(root string) error {
	switch {
	case !devcontainer.Supported():
		return devcontainer.ErrUnsupported
	case !slices.Contains(m.host.Roots(), root):
		return fmt.Errorf("%s is not a folder open in Flint", root)
	case !m.host.RunTrusted(root):
		return errRestricted
	}
	return nil
}

// projectLocked is root's project, made when it has none.
func (m *manager) projectLocked(root string) *project {
	p := m.projects[root]
	if p == nil {
		p = &project{state: stateStopped}
		m.projects[root] = p
	}
	return p
}

// recordLocked is what is remembered about root's configuration ("" config:
// the one with a container).
func (m *manager) recordLocked(root, config string) (record, bool) {
	if !m.loaded {
		m.loaded = true
		_ = m.host.LoadState(stateKey, &m.records) // unreadable: ask again
	}
	for _, r := range m.records {
		if r.Root == root && (r.Config == config || config == "" && r.Container != "") {
			return r, true
		}
	}
	return record{Root: root, Config: config}, false
}

// remember stores r; a project has one container, so the records of its
// other configurations lose theirs.
func (m *manager) remember(r record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recordLocked(r.Root, r.Config) // loaded
	next := []record{r}
	for _, old := range m.records {
		if old.Root == r.Root && old.Config == r.Config || len(next) == maxRecords {
			continue
		}
		if old.Root == r.Root && r.Container != "" {
			old.Container, old.User, old.Folder, old.Made = "", "", "", ""
		}
		next = append(next, old)
	}
	if err := m.host.SaveState(stateKey, next); err != nil {
		return err
	}
	m.records = next
	return nil
}

func (m *manager) changed(root string) { m.host.Emit(eventChanged, root) }

func (m *manager) tools() (devcontainer.Tools, error) {
	shellenv.Wait() // PATH from the login shell
	s := Section.Get(m.host.Settings())
	return devcontainer.FindTools(s.CLI, s.Docker)
}

// up starts root's container from config, after asking when that is due;
// rebuild makes a new one. It returns when the container runs.
func (m *manager) up(ctx context.Context, root, config string, rebuild bool) error {
	if err := m.check(root); err != nil {
		return err
	}
	m.mu.Lock()
	p := m.projectLocked(root)
	switch {
	case p.busy():
		m.mu.Unlock()
		return errBusy
	case p.container != nil && (!rebuild || p.config != config):
		m.mu.Unlock()
		return errors.New("a dev container of this folder runs already: stop it first")
	}
	before := *p
	*p = project{state: stateStarting, config: config}
	m.mu.Unlock()
	m.changed(root)

	c, launched, err := m.launch(ctx, root, config, rebuild)
	m.mu.Lock()
	switch {
	case err == nil:
		p.state, p.container = stateRunning, c
	case !launched: // nothing was started: the running container stays in use
		run := p.run
		*p = before
		p.run = run
	default:
		p.state, p.err = stateStopped, err.Error()
		if errors.Is(err, errCancelled) {
			p.err = ""
		}
	}
	m.mu.Unlock()
	if err == nil || launched {
		m.host.ContainerChanged(root)
	}
	m.changed(root)
	return err
}

// errCancelled: the user said no, or stopped the start in its tab.
var errCancelled = errors.New("the dev container was not started")

// launch does up's work; launched says that the CLI ran.
func (m *manager) launch(ctx context.Context, root, config string, rebuild bool) (c *devcontainer.Container, launched bool, err error) {
	def, err := devcontainer.Load(root, config)
	if err != nil {
		return nil, false, err
	}
	tools, err := m.tools()
	if err != nil {
		return nil, false, err
	}
	rec, err := m.consent(def)
	if err != nil {
		return nil, false, err
	}
	env := devcontainer.Env(def.Review().HostEnv, shellenv.Lookup)

	var started devcontainer.Started
	answered, upErr := false, error(nil)
	res, err := m.host.RunTool(ctx, feature.ToolRun{
		Title: "Dev container", Root: root, Command: def.Up(tools, rebuild), Env: env,
		Started: func(id string) {
			m.mu.Lock()
			m.projectLocked(root).run = id
			m.mu.Unlock()
			m.changed(root)
		},
		Line: func(line []byte) bool {
			s, ok, err := devcontainer.ParseUp(line)
			if ok {
				answered, started, upErr = true, s, err
			}
			return !ok
		},
	})
	switch {
	case err != nil:
		return nil, true, err
	case res.Stopped:
		return nil, true, errCancelled
	case res.Error != "":
		return nil, true, errors.New(res.Error)
	case upErr != nil:
		return nil, true, upErr
	case !answered:
		return nil, true, fmt.Errorf("the Dev Container CLI ended with exit code %d and no answer", res.Code)
	}
	actx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	c, err = def.Attach(actx, tools, started, env, m.envFile(root))
	if err != nil {
		return nil, true, err
	}
	if rec.Container != started.ID {
		rec.Made = rec.Allowed
	}
	rec.Container, rec.User, rec.Folder = started.ID, started.User, started.Folder
	return c, true, m.remember(rec)
}

// consent asks before the first start of def and whenever what it runs
// changed since the last yes. Everything shown is read from the files here,
// and what was read is compared after the answer.
func (m *manager) consent(def *devcontainer.Definition) (record, error) {
	m.mu.Lock()
	rec, _ := m.recordLocked(def.Root, def.Path)
	m.mu.Unlock()
	sum, sumErr := def.Fingerprint() // an error: too much to compare, so ask
	if sumErr == nil && rec.Allowed == sum {
		return rec, nil
	}
	title, message := def.Question(rec.Allowed != "")
	if !m.host.Confirm(title, message, "Start") {
		return rec, errCancelled
	}
	again, err := devcontainer.Load(def.Root, def.Path)
	if err != nil {
		return rec, err
	}
	sum2, sumErr2 := again.Fingerprint()
	if _, message2 := again.Question(rec.Allowed != ""); sum2 != sum || message2 != message || (sumErr == nil) != (sumErr2 == nil) {
		return rec, errors.New("the dev container's files changed while the question was open: start it again")
	}
	rec.Allowed = sum
	return rec, m.remember(rec)
}

// envFile holds the variables of root's container (Container.EnvFile).
func (m *manager) envFile(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(m.host.ConfigDir(), "devcontainer", hex.EncodeToString(sum[:8])+".env")
}

// down stops root's container.
func (m *manager) down(ctx context.Context, root string) error {
	if err := m.check(root); err != nil {
		return err
	}
	m.mu.Lock()
	p := m.projectLocked(root)
	c := p.container
	if p.busy() || c == nil {
		m.mu.Unlock()
		if c == nil && !p.busy() {
			return errors.New("the dev container is not running")
		}
		return errBusy
	}
	p.state = stateStopping
	m.mu.Unlock()
	m.changed(root)
	// The language servers leave first, so they are not seen to crash.
	m.drop(root, c, stateStopping)
	ctx, cancel := context.WithTimeout(ctx, stopTimeout)
	defer cancel()
	err := c.Stop(ctx)
	m.mu.Lock()
	p.state = stateStopped
	if err != nil {
		p.err = err.Error()
	}
	m.mu.Unlock()
	m.changed(root)
	return err
}

// drop stops using root's container c, which leaves the project in state.
func (m *manager) drop(root string, c *devcontainer.Container, state string) {
	m.mu.Lock()
	p := m.projects[root]
	if p == nil || p.container != c {
		m.mu.Unlock()
		return
	}
	p.container, p.state, p.err = nil, state, ""
	m.mu.Unlock()
	c.Forget()
	m.host.ContainerChanged(root)
	m.changed(root)
}

// close removes the containers' variables from this computer. The containers
// keep running, and the next session reads the variables again.
func (m *manager) close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.projects {
		if p.container != nil {
			p.container.Forget()
		}
	}
}

// use is feature.Instance.Container.
func (m *manager) use(ctx context.Context, root string) (*devcontainer.Container, error) {
	m.mu.Lock()
	var c *devcontainer.Container
	if p := m.projects[root]; p != nil {
		c = p.container
	}
	m.mu.Unlock()
	if c == nil || !m.host.RunTrusted(root) {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	if err := c.Running(ctx); errors.Is(err, devcontainer.ErrNotRunning) {
		m.drop(root, c, stateStopped)
		return nil, errLost
	} else if err != nil {
		return nil, err
	}
	return c, nil
}

// start and rootsChanged look for the containers of an earlier session, and
// leave those of folders that were closed or are no longer trusted.
func (m *manager) start(context.Context) { m.rootsChanged() }

func (m *manager) rootsChanged() {
	if !devcontainer.Supported() || m.host.Context() == nil {
		return
	}
	roots := m.host.Roots()
	m.mu.Lock()
	type gone struct {
		root string
		c    *devcontainer.Container
	}
	var leave []gone
	for root, p := range m.projects {
		if p.container != nil && !(slices.Contains(roots, root) && m.host.RunTrusted(root)) {
			leave = append(leave, gone{root, p.container})
		}
	}
	var attach []record
	for _, root := range roots {
		r, ok := m.recordLocked(root, "")
		if p := m.projects[root]; !ok || p != nil && (p.busy() || p.container != nil || p.attaching) || !m.host.RunTrusted(root) {
			continue
		}
		m.projectLocked(root).attaching = true
		attach = append(attach, r)
	}
	m.mu.Unlock()
	for _, g := range leave {
		go m.drop(g.root, g.c, stateStopped)
	}
	for _, r := range attach {
		go m.attach(m.host.Context(), r)
	}
}

// attach uses the container of an earlier session again when it still runs.
// It starts nothing.
func (m *manager) attach(ctx context.Context, r record) {
	ctx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	c := m.find(ctx, r)
	m.mu.Lock()
	p := m.projectLocked(r.Root)
	p.attaching = false
	if c == nil || p.busy() || p.container != nil || !slices.Contains(m.host.Roots(), r.Root) || !m.host.RunTrusted(r.Root) {
		m.mu.Unlock()
		return
	}
	p.state, p.config, p.container, p.err = stateRunning, r.Config, c, ""
	m.mu.Unlock()
	m.host.ContainerChanged(r.Root)
	m.changed(r.Root)
}

func (m *manager) find(ctx context.Context, r record) *devcontainer.Container {
	def, err := devcontainer.Load(r.Root, r.Config)
	if err != nil {
		return nil
	}
	tools, err := m.tools()
	if err != nil {
		return nil
	}
	// Variables of this computer only for the files the user allowed.
	var names []string
	if sum, err := def.Fingerprint(); err == nil && sum == r.Allowed {
		names = def.Review().HostEnv
	}
	s := devcontainer.Started{ID: r.Container, User: r.User, Folder: r.Folder}
	c, err := def.Attach(ctx, tools, s, devcontainer.Env(names, shellenv.Lookup), m.envFile(r.Root))
	if err != nil {
		return nil
	}
	return c
}

// shell is a login shell in root's container.
func (m *manager) shell(ctx context.Context, root, mark string) (*devcontainer.Container, runconfig.Command, error) {
	if err := m.check(root); err != nil {
		return nil, runconfig.Command{}, err
	}
	c, err := m.use(ctx, root)
	if err == nil && c == nil {
		err = errors.New("the dev container is not running")
	}
	if err != nil {
		return nil, runconfig.Command{}, err
	}
	return c, c.Shell(mark), nil
}
