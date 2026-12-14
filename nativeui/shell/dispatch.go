package shell

import (
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/key"
)

// The shortcut dispatcher (lib/commands.ts handleGlobalKey): the shell asks
// for the bound chords' key events at the start of each frame, before any
// widget, so editors and terminals never see a shortcut a command took.
// Only chords of commands available now are asked for; a chord the focused
// widget owns (IgnoredIn, TerminalOwnsKey) is left to it.

type binding struct {
	cmd   *Command
	chord Chord
}

// bindings are the commands with an effective shortcut, registration order.
func (c *Commands) bindings() []binding {
	c.mu.Lock()
	gen, list, overrides := c.gen, slices.Clone(c.list), c.overrides
	if c.cache.gen == gen && c.cache.ok {
		b := c.cache.b
		c.mu.Unlock()
		return b
	}
	c.mu.Unlock()
	var out []binding
	for _, p := range list {
		keys := p.Keys
		if p.HintKeys == "" {
			if k, ok := overrides[p.ID]; ok {
				keys = k
			}
		}
		if keys == "" {
			continue
		}
		ch, err := ParseKeys(keys, c.mac)
		if err != nil {
			continue
		}
		out = append(out, binding{cmd: p, chord: ch})
	}
	c.mu.Lock()
	if c.gen == gen {
		c.cache.gen, c.cache.ok, c.cache.b = gen, true, out
	}
	c.mu.Unlock()
	return out
}

// live reports whether b may take its chord now, with the focus in scope.
func (c *Commands) live(b binding, scope Scope) bool {
	if b.cmd.IgnoredIn&scope != 0 {
		return false
	}
	if scope&ScopeTerminal != 0 && TerminalOwnsKey(b.chord, c.mac) {
		return false
	}
	return Available(*b.cmd)
}

// KeyFilters are the filters of the shortcuts that may run now.
func (c *Commands) KeyFilters(scope Scope) []event.Filter {
	var out []event.Filter
	for _, b := range c.bindings() {
		if c.live(b, scope) {
			out = append(out, b.chord.Filter())
		}
	}
	return out
}

// ForKey returns the command a key press runs: of the live commands bound
// to it, the latest registered.
func (c *Commands) ForKey(e key.Event, scope Scope) (Command, bool) {
	bs := c.bindings()
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].chord.Matches(e) && c.live(bs[i], scope) {
			return *bs[i].cmd, true
		}
	}
	return Command{}, false
}
