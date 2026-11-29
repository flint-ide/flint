package git

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

// ReviewRisk is what git's configuration in a folder can make the read-only
// commands of a reviewer chat (git diff, log, show, status, blame) run.
type ReviewRisk struct {
	// Program is the configuration key (or GIT_EXTERNAL_DIFF) that names a
	// program for diffs: an external diff or a text conversion; "" none.
	Program string
	// ShowSignature: log.showSignature is on, so log and show run GPG.
	ShowSignature bool
	// FSMonitor: core.fsmonitor names a hook program git status runs.
	FSMonitor bool
}

// reviewRiskKeys are the keys ReviewRisks reads.
const reviewRiskKeys = `^(diff\..*|log\.showsignature|core\.fsmonitor)$`

// ReviewRisks reads the effective git configuration in dir as an agent's
// git would see it (system, global, repository, worktree and included
// files, with Flint's environment, which agents inherit) and reports what
// in it runs a program. It runs nothing but git config, and caches
// nothing: a change made beside the reviewer is seen on its next command.
func ReviewRisks(ctx context.Context, dir string) (ReviewRisk, error) {
	var r ReviewRisk
	if os.Getenv("GIT_EXTERNAL_DIFF") != "" {
		r.Program = "GIT_EXTERNAL_DIFF"
	}
	cmd := exec.CommandContext(ctx, gitBinary(), "config", "--null", "--get-regexp", reviewRiskKeys)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1 && stderr.Len() == 0) {
		// Exit 1 without a message: no key matched.
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return ReviewRisk{}, errors.New(msg)
		}
		return ReviewRisk{}, err
	}
	for _, entry := range strings.Split(string(out), "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		key = strings.ToLower(key)
		switch {
		case key == "":
		case key == "diff.external" || strings.HasPrefix(key, "diff.") && (strings.HasSuffix(key, ".command") || strings.HasSuffix(key, ".textconv")):
			if r.Program == "" && value != "" {
				r.Program = key
			}
		case key == "log.showsignature":
			r.ShowSignature = gitBool(value)
		case key == "core.fsmonitor":
			// A boolean is git's own daemon (or none); anything else a hook.
			r.FSMonitor = !isGitBool(value)
		}
	}
	return r, nil
}

// gitBool reads a boolean value as git does ("" is true for a key given
// without "=").
func gitBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "true", "yes", "on", "1":
		return true
	}
	return false
}

// isGitBool reports whether v is one of git's boolean spellings.
func isGitBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "yes", "on", "1", "false", "no", "off", "0", "":
		return true
	}
	return false
}
