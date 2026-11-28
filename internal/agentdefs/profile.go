package agentdefs

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	as "flint/internal/agentsession"
)

// Limits of a profile's values (docs/design/agent-profiles.md). The budget
// maximums are the usage budget's (settings.Usage).
const (
	maxTurns       = 1000
	maxDailyUSD    = 1_000_000
	maxDailyTokens = 1_000_000_000_000
	maxFlintTools  = 50
	maxToolName    = 64
)

// profileKeys are the front matter keys of a profile.
var profileKeys = []string{"tools", "auto-approve", "scope", "outside-scope", "flint-tools", "max-turns", "daily-usd", "daily-tokens"}

// parseProfileKey sets key of p from value; ok is false for a key that is
// not a profile's. A bad value is an error: the whole definition is then a
// problem, never an agent without its profile.
func parseProfileKey(p *as.Profile, key, value string) (ok bool, err error) {
	if !slices.Contains(profileKeys, key) {
		return false, nil
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("%s: %w", key, err)
		}
	}()
	switch key {
	case "tools":
		list, err := nameList(value, as.ProfileTools, false)
		if err != nil {
			return true, err
		}
		if !slices.Contains(list, as.ToolSetRead) {
			list = append([]string{as.ToolSetRead}, list...)
		}
		p.Tools = ordered(list, as.ProfileTools)
	case "auto-approve":
		list, err := nameList(value, as.ProfileApprovals, true)
		if err != nil {
			return true, err
		}
		if list == nil {
			p.ApproveNone, p.AutoApprove = true, nil
		} else {
			p.ApproveNone, p.AutoApprove = false, ordered(list, as.ProfileApprovals)
		}
	case "scope":
		globs := split(value)
		if len(globs) == 0 {
			return true, fmt.Errorf("empty")
		}
		if len(globs) > as.MaxScopeGlobs {
			return true, fmt.Errorf("more than %d globs", as.MaxScopeGlobs)
		}
		for _, g := range globs {
			if err := as.CheckScopeGlob(g); err != nil {
				return true, err
			}
		}
		p.Scope = globs
	case "outside-scope":
		if value != as.OutsideAsk && value != as.OutsideRefuse {
			return true, fmt.Errorf("%q: use ask or refuse", value)
		}
		p.OutsideScope = value
	case "flint-tools":
		list := split(value)
		switch {
		case len(list) == 0:
			return true, fmt.Errorf("empty (write none for no tools)")
		case slices.Contains(list, "none"):
			if len(list) > 1 {
				return true, fmt.Errorf("none stands alone")
			}
			p.NoFlintTools, p.FlintTools = true, nil
			return true, nil
		case len(list) > maxFlintTools:
			return true, fmt.Errorf("more than %d tools", maxFlintTools)
		}
		for _, t := range list {
			if !validToolName(t) {
				return true, fmt.Errorf("%q is not a tool name", t)
			}
		}
		p.NoFlintTools, p.FlintTools = false, list
	case "max-turns":
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > maxTurns {
			return true, fmt.Errorf("%q: use a whole number from 1 to %d", value, maxTurns)
		}
		p.MaxTurns = n
	case "daily-usd":
		f, err := strconv.ParseFloat(strings.TrimPrefix(value, "$"), 64)
		if err != nil || math.IsNaN(f) || f <= 0 || f > maxDailyUSD {
			return true, fmt.Errorf("%q: use an amount above 0 and at most %d", value, maxDailyUSD)
		}
		p.DailyUSD = f
	case "daily-tokens":
		n, err := strconv.ParseInt(strings.ReplaceAll(value, "_", ""), 10, 64)
		if err != nil || n < 1 || n > maxDailyTokens {
			return true, fmt.Errorf("%q: use a whole number from 1 to %d", value, int64(maxDailyTokens))
		}
		p.DailyTokens = n
	}
	return true, nil
}

// split reads a comma-separated list; empty items are dropped.
func split(value string) []string {
	var out []string
	for _, s := range strings.Split(value, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// nameList reads a list of names from allowed, each once. With none allowed,
// "none" alone returns a nil list.
func nameList(value string, allowed []string, none bool) ([]string, error) {
	list := split(value)
	if len(list) == 0 {
		return nil, fmt.Errorf("empty")
	}
	if none && slices.Contains(list, "none") {
		if len(list) > 1 {
			return nil, fmt.Errorf("none stands alone")
		}
		return nil, nil
	}
	var out []string
	for _, n := range list {
		if !slices.Contains(allowed, n) {
			return nil, fmt.Errorf("%q: use %s", n, strings.Join(allowed, ", "))
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// ordered sorts list in the order of all.
func ordered(list, all []string) []string {
	out := []string{}
	for _, n := range all {
		if slices.Contains(list, n) {
			out = append(out, n)
		}
	}
	return out
}

// validToolName: an MCP tool name as Flint's server uses them.
func validToolName(s string) bool {
	if s == "" || len(s) > maxToolName {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}
