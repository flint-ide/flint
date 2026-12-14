package shell

import (
	"path/filepath"
	"slices"
	"strings"
)

// The workspace the window shows: its folders (the first is the main one)
// and whether each is trusted (Restricted Mode). The workspace area sets it
// (SetWorkspace) as folders are opened and added; every area reads it and
// subscribes to WorkspaceChanged on the bus. It is shared state rather than
// an area's so that areas need not import each other.

// Workspace is the open folders.
type Workspace struct {
	// Roots are the folders, the main one first; empty with no folder.
	Roots []string
	// Trusted says which roots are trusted (absent: not known yet).
	Trusted map[string]bool
}

// Root is the main folder, "" for none.
func (w Workspace) Root() string {
	if len(w.Roots) == 0 {
		return ""
	}
	return w.Roots[0]
}

// WorkspaceChanged is published on the bus (to Subscribe handlers, on the
// UI goroutine) when SetWorkspace changed the workspace.
type WorkspaceChanged struct{ Workspace Workspace }

// Workspace returns the open folders.
func (s *Shell) Workspace() Workspace { return s.ws }

// SetWorkspace replaces the open folders and tells the areas.
func (s *Shell) SetWorkspace(w Workspace) {
	s.ws = Workspace{Roots: slices.Clone(w.Roots), Trusted: map[string]bool{}}
	for k, v := range w.Trusted {
		s.ws.Trusted[k] = v
	}
	s.Bus.Publish(WorkspaceChanged{Workspace: s.ws})
	s.Invalidate()
}

// ActiveRoot is the folder of the active tab (its Path), else the main
// folder (store/activeRoot.ts).
func (s *Shell) ActiveRoot() string {
	if t := s.tabs.tabs[s.ActiveTab()]; t != nil && t.Path != "" {
		if r := RootOf(s.ws.Roots, t.Path); r != "" {
			return r
		}
	}
	return s.ws.Root()
}

// RootOf is the innermost root that holds path, "" for none.
func RootOf(roots []string, path string) string {
	best := ""
	for _, r := range roots {
		if path == r || strings.HasPrefix(path, strings.TrimSuffix(r, string(filepath.Separator))+string(filepath.Separator)) {
			if len(r) > len(best) {
				best = r
			}
		}
	}
	return best
}

// RootLabels names the roots for display: the folder's name, with its
// parent's when two share one, numbered when still equal
// (lib/workspaceRoots.ts).
func RootLabels(roots []string) []string {
	base := make([]string, len(roots))
	count := map[string]int{}
	for i, r := range roots {
		base[i] = filepath.Base(r)
		count[base[i]]++
	}
	used := map[string]bool{}
	out := make([]string, len(roots))
	for i, r := range roots {
		label := base[i]
		if count[label] > 1 {
			label += " (" + filepath.Base(filepath.Dir(r)) + ")"
		}
		for n := 2; used[label]; n++ {
			label = base[i] + " " + itoa(n)
		}
		used[label] = true
		out[i] = label
	}
	return out
}

// DisplayPath is path as the status bar shows it: relative to its root,
// behind the root's label when there are several roots.
func DisplayPath(roots []string, path string) string {
	root := RootOf(roots, path)
	if root == "" {
		return path
	}
	rel := ""
	if path != root {
		rel = path[len(root)+1:]
	}
	label := RootLabels(roots)[slices.Index(roots, root)]
	if len(roots) < 2 {
		if rel != "" {
			return rel
		}
		return label
	}
	if rel != "" {
		return label + "/" + rel
	}
	return label
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
