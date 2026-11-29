package sandbox

import (
	"path"
	"slices"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func cachePaths(cs []CacheFolder) map[string]string {
	out := map[string]string{}
	for _, c := range cs {
		out[c.Tool] = c.Path
	}
	return out
}

func TestBuildCaches(t *testing.T) {
	tests := []struct {
		name string
		goos string
		env  map[string]string
		want map[string]string
	}{
		{"linux defaults", "linux", nil, map[string]string{
			"go-build": "/home/me/.cache/go-build", "go-mod": "/home/me/go/pkg/mod", "npm": "/home/me/.npm/_cacache",
			"pnpm": "/home/me/.local/share/pnpm/store", "yarn": "/home/me/.cache/yarn", "pip": "/home/me/.cache/pip",
			"cargo-registry": "/home/me/.cargo/registry", "cargo-git": "/home/me/.cargo/git"}},
		{"macOS defaults", "darwin", nil, map[string]string{
			"go-build": "/home/me/Library/Caches/go-build", "go-mod": "/home/me/go/pkg/mod", "npm": "/home/me/.npm/_cacache",
			"pnpm": "/home/me/Library/pnpm/store", "yarn": "/home/me/Library/Caches/Yarn", "pip": "/home/me/Library/Caches/pip",
			"cargo-registry": "/home/me/.cargo/registry", "cargo-git": "/home/me/.cargo/git"}},
		{"the XDG folders", "linux", map[string]string{"XDG_CACHE_HOME": "/xc", "XDG_DATA_HOME": "/xd"}, map[string]string{
			"go-build": "/xc/go-build", "go-mod": "/home/me/go/pkg/mod", "npm": "/home/me/.npm/_cacache",
			"pnpm": "/xd/pnpm/store", "yarn": "/xc/yarn", "pip": "/xc/pip",
			"cargo-registry": "/home/me/.cargo/registry", "cargo-git": "/home/me/.cargo/git"}},
		{"each tool's own variable", "linux", map[string]string{
			"GOCACHE": "/c/gb", "GOMODCACHE": "/c/gm", "GOPATH": "/ignored", "npm_config_cache": "/c/npm", "npm_config_store_dir": "/c/pnpm",
			"YARN_CACHE_FOLDER": "/c/yarn", "PIP_CACHE_DIR": "/c/pip", "CARGO_HOME": "/c/cargo"}, map[string]string{
			"go-build": "/c/gb", "go-mod": "/c/gm", "npm": "/c/npm/_cacache", "pnpm": "/c/pnpm", "yarn": "/c/yarn", "pip": "/c/pip",
			"cargo-registry": "/c/cargo/registry", "cargo-git": "/c/cargo/git"}},
		{"the first GOPATH entry", "linux", map[string]string{"GOPATH": "/gp/one:/gp/two"}, map[string]string{
			"go-build": "/home/me/.cache/go-build", "go-mod": "/gp/one/pkg/mod", "npm": "/home/me/.npm/_cacache",
			"pnpm": "/home/me/.local/share/pnpm/store", "yarn": "/home/me/.cache/yarn", "pip": "/home/me/.cache/pip",
			"cargo-registry": "/home/me/.cargo/registry", "cargo-git": "/home/me/.cargo/git"}},
		{"a relative variable is ignored", "linux", map[string]string{"GOCACHE": "rel/x", "GOPATH": "rel", "CARGO_HOME": "."}, map[string]string{
			"go-build": "/home/me/.cache/go-build", "go-mod": "/home/me/go/pkg/mod", "npm": "/home/me/.npm/_cacache",
			"pnpm": "/home/me/.local/share/pnpm/store", "yarn": "/home/me/.cache/yarn", "pip": "/home/me/.cache/pip",
			"cargo-registry": "/home/me/.cargo/registry", "cargo-git": "/home/me/.cargo/git"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := BuildCaches(tt.goos, "/home/me", envOf(tt.env))
			if m := cachePaths(got); !mapsEqual(m, tt.want) {
				t.Errorf("got %v\nwant %v", m, tt.want)
			}
			for _, c := range got {
				if !path.IsAbs(c.Path) || path.Clean(c.Path) != c.Path || c.Var == "" {
					t.Errorf("%+v is not a clean absolute path with a variable", c)
				}
			}
		})
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// A cache entry is never the folder around it: not the home folder,
// $GOPATH, ~/.cargo, ~/.npm, and none holds or is a protected or
// configuration place, whatever the environment says.
func TestBuildCachesNeverWiderThanACache(t *testing.T) {
	home := "/home/me"
	around := []string{home, home + "/go", home + "/.cargo", home + "/.npm", home + "/.local/share/pnpm"}
	for _, goos := range []string{"linux", "darwin"} {
		for _, c := range BuildCaches(goos, home, envOf(nil)) {
			if slices.Contains(around, c.Path) {
				t.Errorf("%s: %s is %s", goos, c.Tool, c.Path)
			}
		}
	}
	hostile := []string{home + "/.ssh", home + "/.config/x", home + "/.claude", home + "/.cargo", home + "/.config/flint", home}
	config := "/home/me/.config/flint"
	m := machineWith(append([]string{home + "/.cache", home + "/.config"}, hostile...)...)
	for _, goos := range []string{"linux", "darwin"} {
		for _, bad := range hostile {
			env := map[string]string{}
			for _, v := range []string{"GOCACHE", "GOMODCACHE", "npm_config_cache", "npm_config_store_dir", "YARN_CACHE_FOLDER", "PIP_CACHE_DIR", "CARGO_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME"} {
				env[v] = bad
			}
			var paths []string
			for _, c := range BuildCaches(goos, home, envOf(env)) {
				paths = append(paths, c.Path)
			}
			p, _, err := BuildAgent(AgentRequest{
				GOOS: goos, Home: home, ConfigDir: config,
				Worktrees: []AgentWorktree{{Path: home + "/code/app.worktrees/fix"}},
				Caches:    paths, EngineRoots: []string{home + "/.claude"},
				Resolve: m.resolve, ReadDir: m.readDir,
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range p.Write {
				if w == home+"/code/app.worktrees/fix" {
					continue
				}
				for _, prot := range append(ProtectedPaths(goos, home, config), ConfigPlaces(goos, home)...) {
					if within(prot, w) || within(w, prot) {
						t.Errorf("%s with %s: %s is granted, it is or holds %s", goos, bad, w, prot)
					}
				}
				if w == home {
					t.Errorf("the home folder is granted")
				}
			}
		}
	}
}

// machineWith is a machine in which each path (and its parents) exists.
func machineWith(paths ...string) machine {
	m := machine{dirs: map[string][]string{"/": {"home"}}}
	add := func(p string) {
		for ; p != "/" && p != "."; p = path.Dir(p) {
			dir := path.Dir(p)
			if !slices.Contains(m.dirs[dir], path.Base(p)) {
				m.dirs[dir] = append(m.dirs[dir], path.Base(p))
			}
			if _, ok := m.dirs[p]; !ok {
				m.dirs[p] = nil
			}
		}
	}
	for _, p := range paths {
		add(p)
	}
	add("/home/me/code/app.worktrees/fix")
	return m
}

func TestSeparateCaches(t *testing.T) {
	dir := "/cache/Flint/agent-caches"
	cs := SeparateCaches(dir)
	vars := CacheVars(dir)
	if len(cs) != 7 || len(vars) != len(cs) {
		t.Fatalf("%d caches, %d variables", len(cs), len(vars))
	}
	want := []string{"GOCACHE", "GOMODCACHE", "npm_config_cache", "npm_config_store_dir", "YARN_CACHE_FOLDER", "PIP_CACHE_DIR", "CARGO_HOME"}
	for i, v := range vars {
		name, val, _ := strings.Cut(v, "=")
		if name != want[i] || path.Dir(val) != dir || val != cs[i].Path {
			t.Errorf("%s", v)
		}
	}
}
