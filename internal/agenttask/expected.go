package agenttask

import (
	"fmt"
	"slices"
	"strings"

	as "flint/internal/agentsession"
)

// MaxExpected bounds Task.ExpectedPaths: as many globs as a defined agent's
// profile may declare in its scope, each as long.
const MaxExpected = as.MaxScopeGlobs

// MaxExpectedText bounds the text SplitExpected reads (bytes): MaxExpected
// globs of the longest length, with their separators.
const MaxExpectedText = MaxExpected * (as.MaxScopeGlob + 1)

// SplitExpected splits what a user typed for a task's expected paths (globs
// separated by commas or new lines) into globs, trimmed, empty ones dropped.
// It checks nothing: CheckExpected does.
func SplitExpected(s string) []string {
	var out []string
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

// CheckExpected checks a task's expected paths with the rules of a profile's
// scope (agentsession.CheckScopeGlob: the same syntax and limits, and the
// same matcher reads them, MatchScope) and returns them trimmed, without
// empty entries or duplicates; nil for none. They are a review aid only: the
// task's changes outside them are marked for the reviewer, nothing is
// refused to the agent.
func CheckExpected(globs []string) ([]string, error) {
	var out []string
	for _, g := range globs {
		g = strings.TrimSpace(g)
		if g == "" || slices.Contains(out, g) {
			continue
		}
		if err := as.CheckScopeGlob(g); err != nil {
			return nil, fmt.Errorf("expected paths: %w", err)
		}
		if out = append(out, g); len(out) > MaxExpected {
			return nil, fmt.Errorf("expected paths: at most %d globs", MaxExpected)
		}
	}
	return out, nil
}
