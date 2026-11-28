package sandbox

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// A confined agent may write its worktree and the worktree's own git folder
// (<common>/worktrees/<name>), so it could repoint the links git follows (the
// worktree's .git file, the git folder's commondir and gitdir) at a
// repository of its own whose configuration names hooks or an fsmonitor, or
// add a config.worktree to the real one. Flint's own git in that worktree,
// which runs unconfined, would then run them. GitLinks checks the links are
// still what git created, before Flint runs git there.

// maxLinkFile bounds what GitLinks reads of one link file.
const maxLinkFile = 4096

// GitLinks checks that worktree is still linked to the repository whose git
// folder is common as git links a worktree: its .git is a regular file
// reading "gitdir: <common>/worktrees/<name>", that folder is a real folder
// whose gitdir file points back at <worktree>/.git and whose commondir is
// ../.. (or common itself), and it has no config.worktree while the
// repository reads one (extensions.worktreeConfig). worktree and common are
// absolute paths with links resolved.
func GitLinks(worktree, common string) error {
	dotGit := filepath.Join(worktree, ".git")
	info, err := os.Lstat(dotGit)
	if err != nil {
		return fmt.Errorf("%s: %w", dotGit, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is no longer a file", dotGit)
	}
	line, err := readLink(dotGit)
	if err != nil {
		return err
	}
	target, ok := strings.CutPrefix(line, "gitdir: ")
	if !ok || !filepath.IsAbs(target) {
		return fmt.Errorf("%s does not name an absolute git folder", dotGit)
	}
	// Git writes the path as it was given, links and all; judged by where
	// it leads (the agent cannot write <common>/worktrees itself).
	gitDir, err := filepath.EvalSymlinks(filepath.Clean(target))
	if err != nil {
		return fmt.Errorf("%s names a git folder that doesn't exist", dotGit)
	}
	if filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
		return fmt.Errorf("%s points outside %s", dotGit, filepath.Join(common, "worktrees"))
	}
	if info, err := os.Lstat(gitDir); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder", gitDir)
	}
	back, err := readLink(filepath.Join(gitDir, "gitdir"))
	if err != nil {
		return err
	}
	if filepath.Clean(back) != dotGit && realOr(back) != dotGit {
		return fmt.Errorf("%s does not point back at %s", filepath.Join(gitDir, "gitdir"), dotGit)
	}
	commondir, err := readLink(filepath.Join(gitDir, "commondir"))
	if err != nil {
		return err
	}
	if commondir != "../.." && commondir != "../../" && realOr(commondir) != common {
		return fmt.Errorf("%s was changed", filepath.Join(gitDir, "commondir"))
	}
	worktreeConfig := filepath.Join(gitDir, "config.worktree")
	if _, err := os.Lstat(worktreeConfig); err == nil && readsWorktreeConfig(filepath.Join(common, "config")) {
		return fmt.Errorf("%s was added", worktreeConfig)
	}
	return nil
}

// readLink reads the one line of a git link file, through no symbolic link.
func readLink(name string) (string, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxLinkFile {
		return "", fmt.Errorf("%s is not a git link file", name)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return strings.TrimSpace(string(data)), nil
}

// readsWorktreeConfig reports whether the repository configuration at name
// sets extensions.worktreeConfig (an unreadable one counts as yes, the safe
// answer).
func readsWorktreeConfig(name string) bool {
	data, err := os.ReadFile(name)
	if err != nil {
		return !os.IsNotExist(err)
	}
	section := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.Trim(strings.Fields(line + " ")[0], "[]"))
			continue
		}
		key, value, hasValue := strings.Cut(line, "=")
		if section != "extensions" || !strings.EqualFold(strings.TrimSpace(key), "worktreeconfig") {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "on", "1":
			return true
		case "":
			return !hasValue // a bare key is true
		}
	}
	return false
}

// realOr is p with its links resolved, or "" when it doesn't exist or is
// relative.
func realOr(p string) string {
	if !filepath.IsAbs(p) {
		return ""
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return ""
	}
	return real
}
