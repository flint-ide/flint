// Package unconfined decides which kinds of process may run without a sandbox
// on Windows: the user's switch (settings windows.allowUnconfined) counts only
// when this machine also recorded the user's yes to a native dialog, in a file
// only Go writes (docs/design/windows.md, stage c). The web view saves
// settings.json and other programs can edit it, so it alone never decides.
package unconfined

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"flint/internal/config"
	"flint/internal/extensions/sandbox"
	"flint/internal/settings"
)

// FileName is the confirmation file inside the config directory.
const FileName = "unconfined.json"

type record struct {
	Confirmed []string `json:"confirmed"`
}

var mu sync.Mutex // serializes read-modify-write of the file in this process

// Allowed is which kinds may run unconfined: setting on and confirmed.
type Allowed struct{ kinds map[sandbox.Kind]bool }

// Has reports whether kind k may run unconfined.
func (a Allowed) Has(k sandbox.Kind) bool { return a.kinds[k] }

// Confirmed reads the kinds the user confirmed. A missing, unreadable or
// garbled file confirms nothing; unknown kinds are ignored.
func Confirmed(configDir string) map[sandbox.Kind]bool {
	out := map[sandbox.Kind]bool{}
	data, err := os.ReadFile(filepath.Join(configDir, FileName))
	if err != nil {
		return out
	}
	var r record
	if json.Unmarshal(data, &r) != nil {
		return out
	}
	for _, name := range r.Confirmed {
		if k := sandbox.Kind(name); k.Valid() {
			out[k] = true
		}
	}
	return out
}

// Load reports which kinds may run unconfined: the setting is on and its
// confirmation is recorded.
func Load(configDir string, s settings.Settings) Allowed {
	return decideAll(s.Windows.AllowUnconfined, Confirmed(configDir))
}

func decideAll(set settings.AllowUnconfined, confirmed map[sandbox.Kind]bool) Allowed {
	a := Allowed{kinds: map[sandbox.Kind]bool{}}
	for _, k := range sandbox.Kinds {
		if set.Kind(string(k)) && confirmed[k] {
			a.kinds[k] = true
		}
	}
	return a
}

// Confirm records k after the user said yes in the native dialog. Only the
// app calls it.
func Confirm(configDir string, k sandbox.Kind) error { return update(configDir, k, true) }

// Revoke forgets the confirmation of k.
func Revoke(configDir string, k sandbox.Kind) error { return update(configDir, k, false) }

func update(configDir string, k sandbox.Kind, on bool) error {
	if !k.Valid() {
		return fmt.Errorf("unknown kind %q", k)
	}
	mu.Lock()
	defer mu.Unlock()
	cur := Confirmed(configDir)
	if cur[k] == on {
		return nil
	}
	if on {
		cur[k] = true
	} else {
		delete(cur, k)
	}
	var names []string
	for _, kk := range sandbox.Kinds {
		if cur[kk] {
			names = append(names, string(kk))
		}
	}
	slices.Sort(names)
	path := filepath.Join(configDir, FileName)
	if len(names) == 0 {
		err := removeFile(path)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		// Windows refuses to delete a file another process holds open
		// without FILE_SHARE_DELETE: write it with nothing confirmed instead.
		if werr := write(path, record{Confirmed: []string{}}); werr != nil {
			return fmt.Errorf("forget the confirmation in %s: %w", FileName, errors.Join(err, werr))
		}
		return nil
	}
	if err := write(path, record{Confirmed: names}); err != nil {
		return fmt.Errorf("record the confirmation in %s: %w", FileName, err)
	}
	return nil
}

// File operations, variables for tests.
var (
	removeFile = os.Remove
	saveJSON   = config.SaveJSON
	rewrite    = func(path string, data []byte) error {
		return os.WriteFile(path, data, 0o600) // truncates in place
	}
)

// write replaces the file atomically or, when that fails (a rename over a
// file held open on Windows), rewrites it in place. Revoking must never
// leave a stale confirmation behind.
func write(path string, r record) error {
	err := saveJSON(path, r)
	if err == nil {
		return nil
	}
	data, merr := json.Marshal(r)
	if merr != nil {
		return merr
	}
	if werr := rewrite(path, data); werr != nil {
		return errors.Join(err, werr)
	}
	return nil
}

// Install loads what is allowed and installs it as the sandbox package's
// policy, which every start of an agent, script step or extension program
// consults. Settings apply and startup call it.
func Install(configDir string, s settings.Settings) Allowed {
	a := Load(configDir, s)
	sandbox.SetUnconfinedPolicy(a.Has)
	return a
}

// InstallFromFile is Install for a process that reads settings.json itself
// (the background host); it never writes anything. An unreadable file allows
// nothing.
func InstallFromFile(configDir string) Allowed {
	s, _ := settings.Load(settings.Path(configDir))
	return Install(configDir, s)
}
