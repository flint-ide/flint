//go:build !windows

package git

// noHooks is a core.hooksPath in which Git finds no hook.
const noHooks = "/dev/null"
