package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/accounts"
	"flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/away"
	"flint/internal/chatimage"
	"flint/internal/cli/clisock"
	"flint/internal/config"
	"flint/internal/dap"
	"flint/internal/feature"
	"flint/internal/features/extensions"
	"flint/internal/fuzzy"
	"flint/internal/git"
	"flint/internal/github"
	"flint/internal/httpfile"
	"flint/internal/lsp"
	"flint/internal/mcpserver"
	"flint/internal/mcptools"
	"flint/internal/orchestrate"
	"flint/internal/remote"
	"flint/internal/remotesession"
	"flint/internal/restore"
	"flint/internal/runner"
	"flint/internal/scratch"
	"flint/internal/sessions"
	"flint/internal/settings"
	"flint/internal/terminal"
	"flint/internal/usage"
	"flint/internal/watcher"
)

const maxRecentFolders = 10

// appState is remembered between launches.
type appState struct {
	RecentFolders []string `json:"recentFolders"`
	// Agent is the preferred coding agent before settings.json existed; read only
	// as a fallback for settings.DefaultAgent.
	Agent string `json:"agent"`
	// AgentPolicy is the approval policy for agent chat sessions (nil = default).
	AgentPolicy *agentsession.Policy `json:"agentPolicy,omitempty"`
	// TrustedFolders the user trusts to run their code (see trust.go).
	TrustedFolders []string `json:"trustedFolders,omitempty"`
	// ToolCheckShown: the tool check has opened on its own once (first launch).
	ToolCheckShown bool `json:"toolCheckShown,omitempty"`
	// AgentSandboxDefault is what agentTasks.sandbox "" means on this
	// installation: "auto" for one that began with this feature, "off" for
	// an existing one. Recorded once, at the first start (sandboxInstallDefault).
	AgentSandboxDefault string `json:"agentSandboxDefault,omitempty"`
	// AgentSandboxNotice is "pending" until the user answered the one-time
	// offer to turn the sandbox on, then "done".
	AgentSandboxNotice string `json:"agentSandboxNotice,omitempty"`
	// AgentTasks are the agent tasks per repository (tasks_state.go).
	AgentTasks agenttask.Store `json:"agentTasks,omitempty"`
	// PreparationsAllowed are the commands that prepare agent tasks' worktrees
	// the user said yes to (preparation.print), the newest last.
	PreparationsAllowed []string `json:"preparationsAllowed,omitempty"`
	// Accounts are the signed-in accounts (api_accounts.go): login, avatar,
	// host and scopes only. Their tokens are in the keyring.
	Accounts []accounts.Account `json:"accounts,omitempty"`

	// features are the state.json keys feature modules keep, as written
	// (features.go); replaced, never changed in place.
	features map[string]json.RawMessage
}

// App holds the services shared by all bound APIs.
type App struct {
	ctx    context.Context // ends when the application shuts down
	wails  *application.App
	window application.Window // the main window
	// pageLoaded is set once the window's page has loaded (window_darwin.go).
	pageLoaded atomic.Bool
	// shuttingDown is set when shutdown begins (beginShutdown, tasks_state.go).
	shuttingDown atomic.Bool
	// taskStateMu serializes saving the tasks' states (taskChanged).
	taskStateMu sync.Mutex
	configDir   string
	argFolder   string
	// unconfinedErr: the last apply could not forget a confirmation
	// (applyUnconfined, unconfined.go).
	unconfinedErrMu sync.Mutex
	unconfinedErr   string
	// opened are files opened from outside Flint (open_files.go).
	opened openedFiles

	scratch   *scratch.Store
	terminals sessions.Terminals // the router (terminals_router.go)
	// termStreams starts Docker/extension stream sessions; same router as terminals.
	termStreams    streamStarter
	termRouter     *terminalsRouter
	localTerminals *terminal.Manager // the in-process shells (terminal.shell applies to them)
	// remote holds the connections to remote machines (api_machines.go); the
	// router sends "<machineId>:<id>" terminal ids to it.
	remote *remote.Hub
	// background runs terminals in the background host (background_terminals.go);
	// nil when sessions.background was off at start.
	background *hostTerminals
	// stopSessionsOnQuit: Quit and Stop Background Sessions was chosen.
	stopSessionsOnQuit atomic.Bool
	runs               *runner.Manager // run configurations and test runs
	runEvents          *runEvents
	containerPrograms  containerPrograms // dev_containers.go
	debugs             *dap.Manager      // debug sessions (dlv dap)
	debugEvents        *debugEvents
	profiles           *profiles // temporary profiles and recordings in progress
	coverage           coverageReports
	testChecks         testChecks
	lsp                *lsp.Manager
	agents             sessions.Agents
	// agentMgr is the in-process manager behind agents, for what only it can
	// do: registering custom agents (syncCustomAgents) and starting a defined
	// agent on the driver of the definitions just read (StartWith).
	agentMgr   *agentsession.Manager
	mcp        *mcpserver.Server // Flint's MCP server for its agents (api_mcp.go)
	mcpSources *mcptools.Sources // what the MCP server's tools read
	// actionGrants and configRuns serve the MCP tools that act (api_mcp_actions.go).
	actionGrants  actionGrants
	configRuns    configRuns
	orchGrants    orchGrants            // what the user allowed each chat to orchestrate (orch_grant.go)
	notices       orchestrate.Notices   // what a chat's children have to tell it (chat_notify.go)
	tasks         *agenttask.Tracker    // state of agent tasks from their chats
	ciRepairs     ciRepairs             // the running loops that keep a task's CI green (tasks_ci_repair.go)
	orch          *orchestrate.Registry // every chat's place in the tree, state and output (chat_open.go)
	sessions      *restore.Store
	chatImages    *chatimage.Store // pictures of agent chats (chat_images.go)
	usage         *usage.Store     // agent usage per day (usage_state.go)
	usageChats    usageChats
	watches       turnWatches      // progress_state.go
	away          away.List        // the chats the user left (away_state.go)
	chatPrompts   sync.Map         // chat id to the message its next turn answers (chat_events.go)
	usageAnnounce working          // usageSettled runs, for tests to wait for
	chatSandboxes chatSandboxes    // the confined chats' views (agents_sandbox.go)
	reopened      reopenedChats    // the conversations resumeChat reopened, one at a time each (chat_open.go)
	queue         taskQueue        // slots of agent tasks being started (tasks_queue.go)
	prepares      prepares         // worktrees being prepared (tasks_prepare.go)
	files         fuzzy.Index      // quick-open file list of the open folder
	http          *httpfile.Client // requests of .http files, sent only on demand
	features      *feature.Set     // the feature modules (features.go)

	projMu   sync.Mutex
	roots    []string                    // open project folders, the primary one first
	watchers map[string]*watcher.Watcher // one per root

	stateMu sync.Mutex
	state   appState

	settingsMu sync.Mutex
	// settingsApplyMu serializes applying settings (saves, reloads of the
	// file) from the read to the end of the side effects; taken before
	// settingsMu and definedMu, never while holding either.
	settingsApplyMu sync.Mutex
	// settingsClosed: quitting, settings.json is no longer followed.
	settingsClosed bool
	// definedMu serializes loadDefinedAgents; taken before settingsMu.
	definedMu sync.Mutex
	settings  settings.Settings // the settings in use (settings_reload.go)
	// settingsRev is the revision of the file whose values are in settings.
	settingsRev string
	// settingsProblem is why the file on disk cannot be applied (nil when it
	// can); problemRev is that file's revision, loggedProblem the last
	// problem logged (each logged once).
	settingsProblem *settings.Problem
	problemRev      string
	loggedProblem   string
	// settingsStarted is what NewApp loaded, for the values read once.
	settingsStarted settings.Settings
	// settingsGone applies the defaults when settings.json stays deleted.
	settingsGone *time.Timer
	// settingsWatch follows settings.json (settings_watch.go); nil when not watched.
	settingsWatch *settingsWatcher
	// definedAgents are the drivers of the agent definitions last read
	// (agents_defined.go); guarded by settingsMu like the custom agents.
	definedAgents []*definedAgent

	accounts *accounts.Store    // tokens of signed-in accounts (keyring)
	registry *accounts.Registry // account providers (GitHub)
	github   *github.Client     // pull requests and CI (api_github.go, api_ci.go)
	// prHub, when set (tests), replaces github for the pull requests of a run
	// across several repositories (features_pr.go).
	prHub prHub

	closeMu      sync.Mutex
	quitting     bool
	closeAskedAt time.Time

	confirmMu sync.Mutex      // one confirmation dialog at a time
	confirmed map[string]bool // custom agent command lines the user allowed a Check of, this session
	// emitHook replaces the Wails event bus in tests.
	emitHook func(name string, data ...any)
	// ask replaces the native confirmation dialog (askNativeAnswered) in tests.
	ask func(title, message, ok string) bool
	// choose is ask for a question with buttons (chooseUser), for tests.
	choose func(title, message string, buttons []string) string
	// attn follows the foreground and Flint's open questions (attention.go);
	// alerts sends desktop notifications (AlertsAPI; a fake in tests).
	attn   *attention
	alerts notifier
	// refreshForeground asks the window whether Flint is in front and tells
	// attn (followForeground; active is the app's activation an event
	// reported, nil for none). Set once, before the app runs.
	refreshForeground func(active *bool)
	// noticeProblems is the last problem told about each chat whose notice
	// from Flint did not arrive (chat id → text), so it is told once.
	noticeProblems sync.Map
	// cliServer serves the flint command line (cli_server.go); nil until
	// launched, and in the server build.
	cliServer atomic.Pointer[clisock.Server]
	// transcript keeps the chats' latest events for flint chat show; set
	// only by a headless daemon started with --allow-desktop.
	transcript atomic.Pointer[transcripts]
	// remoteFeed fans what changed out to the remote workspaces' sessions
	// (remote_changes.go); set only by a headless daemon started with
	// --allow-desktop.
	remoteFeed atomic.Pointer[remotesession.Feed]
	// remoteSearches are the remote workspaces' searches in flight, by machine
	// (api_remote_workspace_files.go).
	remoteSearches remoteSearches
}

// notifier sends a desktop notification; clicking it shows tab ("" for none).
type notifier interface {
	Notify(title, body, tab string) error
}

// NewApp wires services from the config directory.
func NewApp() (*App, error) {
	dir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}
	scratches, err := scratch.Open(dir)
	if err != nil {
		return nil, err
	}
	a := &App{
		configDir:  dir,
		argFolder:  folderFromArgs(os.Args[1:], ""),
		scratch:    scratches,
		sessions:   restore.New(filepath.Join(dir, "sessions")),
		chatImages: chatimage.New(filepath.Join(dir, "chat-images")),
		http:       httpfile.NewClient(),
	}
	a.openFiles(filesFromArgs(os.Args[1:], ""))
	a.runEvents = newRunEvents(a)
	a.runs = runner.NewManager(a.runEvents)
	a.debugEvents = newDebugEvents(a)
	a.debugs = dap.NewManager(a.debugEvents)
	a.lsp = lsp.NewManager()
	a.lsp.Trusted = a.runTrusted  // not a confined agent's worktree
	a.lsp.Place = a.languagePlace // the dev container
	a.lsp.Config = func(language string) lsp.ServerConfig { return a.currentSettings().ServerConfig(language) }
	git.Untrusted = a.gitUntrusted
	git.Guard = a.gitGuard // a confined agent's worktree (agents_sandbox.go)
	a.profiles = newProfiles()
	// Before anything reads settings or state: their sections and keys.
	if err := registerFeatures(); err != nil {
		return nil, err
	}
	_, stateErr := os.Stat(a.statePath())
	_, settingsErr := os.Stat(settings.Path(dir))
	if err := config.LoadJSON(a.statePath(), &a.state); err != nil {
		return nil, err
	}
	// A broken settings file must not keep Flint from starting: what can be
	// read is used, and the file is left alone until the user fixes it.
	a.loadStartupSettings()
	// Before anything else writes state.json: whether this installation is
	// new decides the sandbox default (agents_sandbox_workspace.go).
	if err := a.recordSandboxDefault(stateErr == nil, settingsErr == nil); err != nil {
		a.logf("cannot record the sandbox default: %v", err)
	}
	a.applyUnconfined(a.settings)
	lsp.SetCustomLanguages(a.settings.CustomLanguages())       // no server runs yet, so nothing restarts
	a.wireTerminals(newTerminalEvents(a), dialHost, spawnHost) // after settings: sessions.background picks
	a.openUsage()
	a.wireAccounts()
	a.mcp, a.mcpSources = newMCP(a)
	a.features = feature.New(features, featureHost{a})
	a.tasks = agenttask.NewTracker(a.tasksByFolder, a.taskChanged)
	a.orch = orchestrate.New()
	a.agentMgr = newAgentManager(a)
	// Agent chats stay in this process even with sessions.background on: the
	// host has no MCP server, approval gate, custom agents or per-agent
	// settings yet (steps 3.8, 3.9). Moving them to the host is this switch.
	a.agents = a.agentMgr
	a.attn = a.newAttention()
	return a, nil
}

// newAttention wires the question announcer to the notifier, the settings
// and the UI (attention.go).
func (a *App) newAttention() *attention {
	return newAttention(
		func(title, body string) error {
			if a.alerts == nil {
				return nil
			}
			return a.alerts.Notify(title, body, "")
		},
		func() bool {
			s := a.currentSettings()
			return s.NotifyInBackground && s.NotifyOnApproval
		},
		a.emit,
	)
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if a.background != nil {
		go a.background.connect() // terminal calls wait for it, startup does not
	}
	go sweepTestChecks()
	a.features.Start(ctx)
	a.startCLI() // after the features: their commands are ready
}

func (a *App) shutdown() {
	// Before the agents stop: the turns they cut off stay interrupted.
	a.beginShutdown()
	// Language servers and agents each have grace periods; stop them in parallel
	// so quitting stays fast.
	var wg sync.WaitGroup
	for _, stop := range append([]func(){
		a.closeTerminals, // detaches from background terminals instead of ending them
		a.runs.CloseAll,
		a.debugs.CloseAll,
		a.http.CancelAll,
		a.lsp.Shutdown,
		func() { _ = a.agents.Close() },
		func() { _ = a.mcp.Close() },
		a.profiles.closeAll,
		a.testChecks.close,
		a.closeProject,
		a.closeCLI,
		a.closeSettingsWatch,
	}, a.features.Closers()...) {
		wg.Add(1)
		go func(stop func()) {
			defer wg.Done()
			stop()
		}(stop)
	}
	wg.Wait()
	// After the agents stopped: their last results and turn ends are counted
	// before the store closes (a result that still comes is settled either way).
	a.closeUsage()
}

func (a *App) statePath() string { return filepath.Join(a.configDir, "state.json") }

// rememberFolder moves path to the front of the recent-folders list.
func (a *App) rememberFolder(path string) error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	recent := slices.DeleteFunc(slices.Clone(a.state.RecentFolders), func(p string) bool { return p == path })
	recent = append([]string{path}, recent...)
	if len(recent) > maxRecentFolders {
		recent = recent[:maxRecentFolders]
	}
	next := a.state
	next.RecentFolders = recent
	if err := config.SaveJSON(a.statePath(), next); err != nil {
		return err
	}
	a.state = next
	go a.refreshMenu() // outside stateMu: building the menu reads the list again
	return nil
}

// claimToolCheck is true only the first time it is asked, ever: the tool check
// opens on its own once. A failed save still counts for this run, so a broken
// config directory shows it once per launch rather than never.
func (a *App) claimToolCheck() bool {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.state.ToolCheckShown {
		return false
	}
	next := a.state
	next.ToolCheckShown = true
	if err := config.SaveJSON(a.statePath(), next); err != nil {
		a.logf("save state: %v", err)
	}
	a.state = next
	return true
}

func (a *App) recentFolders() []string {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	return append([]string{}, a.state.RecentFolders...) // never nil: the frontend expects []
}

// folderFromArgs supports `flint <dir>`; flags (e.g. injected by macOS) are
// ignored, and so is the folder of `--install-extension <dir>`, which is an
// extension to install, not a project. Relative paths are resolved against
// cwd ("" = this process's).
func folderFromArgs(args []string, cwd string) string {
	for _, p := range argPaths(args, cwd) {
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			return p
		}
	}
	return ""
}

// argPaths are the absolute paths named by args, in order: flags and the
// extension of `--install-extension` left out, relative paths resolved against
// cwd ("" = this process's). Whether they exist is not checked.
func argPaths(args []string, cwd string) []string {
	var out []string
	for _, arg := range extensions.WithoutInstallArg(args) {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if cwd != "" && !filepath.IsAbs(arg) {
			arg = filepath.Join(cwd, arg)
		}
		if abs, err := filepath.Abs(arg); err == nil {
			out = append(out, abs)
		}
	}
	return out
}
