package shell

import (
	"slices"
	"sync"
)

// Scope is where the keyboard focus is, for shortcuts that belong to the
// focused widget there (the web UI's keysIgnoredIn: ⌘B in an editor is Go to
// Declaration, ⌘K in a terminal clears it). A tab's content reports it
// (FocusScoper).
type Scope uint8

const (
	// ScopeEditor: a code editor has the focus (the web UI's '.cm-editor').
	ScopeEditor Scope = 1 << iota
	// ScopeTerminal: a terminal has the focus (the web UI's '.terminal-view').
	ScopeTerminal
)

// Command is one user-facing action: a palette entry and, optionally, a
// shortcut. It ports frontend/src/lib/commands.ts's Command.
type Command struct {
	// ID is unique, "<area>.<action>" ("git.push"). The keymap stores
	// overrides by id: keep the web UI's ids.
	ID string
	// Title is the palette title in Title Case ("Push…").
	Title string
	// Category is the palette group shown next to the title ("Git").
	Category string
	// Keys is the default shortcut ("Mod+Shift+P", ParseKeys). Empty takes
	// the web UI's default for ID (DefaultKeys), if it has one.
	Keys string
	// IgnoredIn leaves the shortcut to the focused widget in these scopes.
	IgnoredIn Scope
	// HintKeys is a shortcut a widget handles itself (an editor's Mod+F):
	// shown in the palette, never dispatched, not rebindable.
	HintKeys string
	// Keywords are more words the palette matches.
	Keywords string
	// When reports availability: false hides it from the palette and
	// skips its shortcut. Called on the UI goroutine; keep it cheap.
	When func() bool
	// Run runs the command on the UI goroutine. Blocking work goes through
	// Shell.Go.
	Run func()
}

// Commands is the command registry. Used on the UI goroutine, except
// Register / Unregister which may be called from any goroutine.
type Commands struct {
	mac bool

	mu        sync.Mutex
	list      []*Command // registration order
	overrides map[string]string
	gen       int // changes with the list or the overrides
	cache     struct {
		gen int
		ok  bool
		b   []binding
	}
}

// NewCommands makes a registry; mac selects the platform's meaning of Mod.
func NewCommands(mac bool) *Commands {
	return &Commands{mac: mac, overrides: map[string]string{}}
}

// Register adds (or replaces, by id) a command and returns the function that
// removes exactly this registration. A later registration with a shortcut
// wins over an earlier one with the same keys (lib/commands.ts). A command
// without Keys and HintKeys gets the web UI's default keys for its id.
func (c *Commands) Register(cmd Command) (unregister func()) {
	if cmd.Keys == "" && cmd.HintKeys == "" {
		cmd.Keys = DefaultKeys(c.mac)[cmd.ID]
		cmd.HintKeys = DefaultHintKeys[cmd.ID]
	}
	if cmd.IgnoredIn == 0 {
		cmd.IgnoredIn = DefaultIgnoredIn[cmd.ID]
	}
	p := &cmd
	c.mu.Lock()
	c.list = slices.DeleteFunc(c.list, func(x *Command) bool { return x.ID == cmd.ID })
	c.list = append(c.list, p)
	c.gen++
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if i := slices.Index(c.list, p); i >= 0 {
			c.list = slices.Delete(c.list, i, i+1)
			c.gen++
		}
	}
}

// RegisterAll registers a list; the function returned removes them all.
func (c *Commands) RegisterAll(cmds ...Command) (unregister func()) {
	offs := make([]func(), len(cmds))
	for i, cmd := range cmds {
		offs[i] = c.Register(cmd)
	}
	return func() {
		for _, off := range offs {
			off()
		}
	}
}

// List returns every command in registration order, available or not.
func (c *Commands) List() []Command {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Command, len(c.list))
	for i, p := range c.list {
		out[i] = *p
	}
	return out
}

// Get returns the command with this id.
func (c *Commands) Get(id string) (Command, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.list {
		if p.ID == id {
			return *p, true
		}
	}
	return Command{}, false
}

// Available reports whether the command may run now (When).
func Available(cmd Command) (ok bool) {
	if cmd.When == nil {
		return true
	}
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return cmd.When()
}

// Run runs the command with this id if it exists and is available (the way
// one area starts another's command without importing it); call it on the
// UI goroutine.
func (c *Commands) Run(id string) bool {
	cmd, ok := c.Get(id)
	if !ok || !Available(cmd) || cmd.Run == nil {
		return false
	}
	cmd.Run()
	return true
}

// SetKeyOverrides replaces the user's keymap (Settings ▸ Keymap): command id
// → keys, "" for none. Keys that don't parse are ignored.
func (c *Commands) SetKeyOverrides(m map[string]string) {
	next := map[string]string{}
	for id, k := range m {
		if k == "" {
			next[id] = ""
		} else if _, err := ParseKeys(k, c.mac); err == nil {
			next[id] = k
		}
	}
	c.mu.Lock()
	c.overrides = next
	c.gen++
	c.mu.Unlock()
}

// EffectiveKeys is the shortcut the dispatcher runs: the user's override,
// else the default; never a HintKeys command's.
func (c *Commands) EffectiveKeys(cmd Command) string {
	if cmd.HintKeys != "" {
		return cmd.Keys
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if k, ok := c.overrides[cmd.ID]; ok {
		return k
	}
	return cmd.Keys
}

// ShownKeys is the shortcut to display: the effective keys or the hint.
func (c *Commands) ShownKeys(cmd Command) string {
	if k := c.EffectiveKeys(cmd); k != "" {
		return k
	}
	return cmd.HintKeys
}

// Mac reports the platform the registry was made for.
func (c *Commands) Mac() bool { return c.mac }

func (c *Commands) generation() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}
