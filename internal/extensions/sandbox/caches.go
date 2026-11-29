package sandbox

import (
	"path"
	"strings"
)

// The build caches a confined agent's tools use (docs/design/agent-sandbox-
// defaults.md, "Build caches"). A cache is code that later builds load
// without checking it again (compiled Go packages, unpacked module and crate
// sources, built wheels), so a confined agent that could write the user's own
// caches could put code into a build the user runs unconfined. By default
// Flint therefore points each tool at a folder only confined agents use
// (SeparateCaches); "your own caches" (BuildCaches) is a fixed list of the
// user's cache folders and nothing else: never a tool's configuration,
// credentials or programs. Both are constants of the sandbox, not
// preferences, next to ProtectedPaths and ConfigPlaces.

// CacheFolder is one tool's cache folder.
type CacheFolder struct {
	// Tool names the tool ("go-build", "npm").
	Tool string
	// Var is the environment variable that moves the folder (GOCACHE).
	Var string
	// Path is the folder, absolute and clean.
	Path string
}

// BuildCaches is the list "your own caches" grants on goos ("linux" or
// "darwin") for the user home: one entry per tool (two for cargo), each the
// tool's own variable when env sets it to an absolute path, else its default
// there. It is pure: whether a folder exists, or may be granted, is
// BuildAgent's question.
//
// Each entry is the cache itself, never the folder around it: from cargo
// registry and git, not CARGO_HOME (bin, config.toml, credentials.toml);
// from Go pkg/mod, not GOPATH (bin); from npm _cacache, not ~/.npm (_npx
// holds programs npx runs); from pnpm the store, not PNPM_HOME.
func BuildCaches(goos, home string, env func(string) string) []CacheFolder {
	get := func(name string) string {
		if v := env(name); v != "" && path.IsAbs(v) && !strings.ContainsRune(v, 0) {
			return path.Clean(v)
		}
		return ""
	}
	// base is $XDG_<NAME> or its default under home.
	base := func(name, rel string) string {
		if v := get(name); v != "" {
			return v
		}
		return path.Join(home, rel)
	}
	darwin := goos == "darwin"
	pick := func(linux, mac string) string {
		if darwin {
			return path.Join(home, mac)
		}
		return linux
	}
	cache := func() string { return base("XDG_CACHE_HOME", ".cache") }
	var out []CacheFolder
	add := func(tool, v, def string) {
		p := get(v)
		if p == "" {
			p = def
		}
		out = append(out, CacheFolder{Tool: tool, Var: v, Path: path.Clean(p)})
	}
	add("go-build", "GOCACHE", pick(path.Join(cache(), "go-build"), "Library/Caches/go-build"))
	mod := path.Join(home, "go", "pkg", "mod")
	if gp := env("GOPATH"); gp != "" {
		first, _, _ := strings.Cut(gp, ":")
		if path.IsAbs(first) {
			mod = path.Join(first, "pkg", "mod")
		}
	}
	add("go-mod", "GOMODCACHE", mod)
	// npm_config_cache is ~/.npm itself; the cache is _cacache in it.
	npm := path.Join(home, ".npm")
	if v := get("npm_config_cache"); v != "" {
		npm = v
	}
	out = append(out, CacheFolder{Tool: "npm", Var: "npm_config_cache", Path: path.Join(npm, "_cacache")})
	add("pnpm", "npm_config_store_dir", pick(path.Join(base("XDG_DATA_HOME", ".local/share"), "pnpm", "store"), "Library/pnpm/store"))
	add("yarn", "YARN_CACHE_FOLDER", pick(path.Join(cache(), "yarn"), "Library/Caches/Yarn"))
	add("pip", "PIP_CACHE_DIR", pick(path.Join(cache(), "pip"), "Library/Caches/pip"))
	cargo := get("CARGO_HOME")
	if cargo == "" {
		cargo = path.Join(home, ".cargo")
	}
	out = append(out,
		CacheFolder{Tool: "cargo-registry", Var: "CARGO_HOME", Path: path.Join(cargo, "registry")},
		CacheFolder{Tool: "cargo-git", Var: "CARGO_HOME", Path: path.Join(cargo, "git")})
	return out
}

// SeparateCaches are the folders confined agents use by default, in dir (a
// folder of Flint's own: agent-caches), with the variable that points each
// tool at its folder. npm gets the folder itself (its _cacache is made
// inside), pnpm its store, cargo its whole home.
func SeparateCaches(dir string) []CacheFolder {
	var out []CacheFolder
	for _, c := range []struct{ tool, v string }{
		{"go-build", "GOCACHE"}, {"go-mod", "GOMODCACHE"}, {"npm", "npm_config_cache"},
		{"pnpm", "npm_config_store_dir"}, {"yarn", "YARN_CACHE_FOLDER"}, {"pip", "PIP_CACHE_DIR"}, {"cargo", "CARGO_HOME"},
	} {
		out = append(out, CacheFolder{Tool: c.tool, Var: c.v, Path: path.Join(dir, c.tool)})
	}
	return out
}

// CacheVars are the environment entries ("KEY=value") that point each tool
// at its folder in dir (SeparateCaches). They only say where the tools look:
// the boundary is the sandbox, which refuses a write anywhere else.
func CacheVars(dir string) []string {
	var out []string
	for _, c := range SeparateCaches(dir) {
		out = append(out, c.Var+"="+c.Path)
	}
	return out
}
