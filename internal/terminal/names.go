package terminal

import (
	"runtime"
	"strings"
)

// programName is the program a command line runs and its arguments:
// "node /opt/homebrew/bin/claude --resume" is claude (see commandLabel).
func programName(args []string) (string, []string) {
	return programNameFor(runtime.GOOS, args)
}

// windowsExts are the extensions a Windows program name loses.
var windowsExts = []string{".exe", ".cmd", ".bat", ".com", ".ps1"}

// programNameFor names a command line for goos (a parameter so tests cover
// every system). On Windows names are taken with \ and / as separators, in
// lower case and without .exe, .cmd, .bat, .com or .ps1; "cmd.exe /c claude.cmd"
// is named after claude.cmd (npm's shims run that way); and a script inside
// node_modules\<package>\ is named after the package, because npm's
// PowerShell shims start node.exe with the script's real path.
func programNameFor(goos string, args []string) (string, []string) {
	if len(args) == 0 {
		return "", nil
	}
	win := goos == "windows"
	name := baseName(win, args[0])
	rest := args[1:]
	if win && name == "cmd" {
		i := 0
		for i < len(rest) && isCmdFlag(rest[i]) {
			i++
		}
		if i > 0 && i < len(rest) {
			prog := unquote(rest[i])
			return programNameFor(goos, append([]string{prog}, rest[i+1:]...))
		}
	}
	if interpreters[strings.TrimRight(name, "0123456789.")] && len(rest) > 0 && isAbsPath(win, rest[0]) {
		if win {
			if pkg := npmPackage(rest[0]); pkg != "" {
				return pkg, rest[1:]
			}
		}
		if extOf(win, rest[0]) == "" {
			return baseName(win, rest[0]), rest[1:]
		}
	}
	return name, rest
}

// baseName is the last path element, with "-" (a login shell) dropped and,
// on Windows, lower-cased and without its executable extension.
func baseName(win bool, path string) string {
	cut := "/"
	if win {
		cut = `/\`
	}
	if i := strings.LastIndexAny(path, cut); i >= 0 {
		path = path[i+1:]
	}
	path = strings.TrimPrefix(path, "-")
	if win {
		path = strings.ToLower(path)
		for _, ext := range windowsExts {
			if strings.HasSuffix(path, ext) {
				return strings.TrimSuffix(path, ext)
			}
		}
	}
	return path
}

// extOf is the extension of the last path element ("" when none).
func extOf(win bool, path string) string {
	cut := "/"
	if win {
		cut = `/\`
	}
	if i := strings.LastIndexAny(path, cut); i >= 0 {
		path = path[i+1:]
	}
	if i := strings.LastIndexByte(path, '.'); i > 0 {
		return path[i:]
	}
	return ""
}

func isAbsPath(win bool, p string) bool {
	if strings.HasPrefix(p, "/") {
		return len(p) > 1
	}
	if !win {
		return false
	}
	return strings.HasPrefix(p, `\\`) || (len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/'))
}

func isCmdFlag(a string) bool {
	switch strings.ToLower(a) {
	case "/d", "/s", "/c", "/k", "/q", "/v:off", "/v:on", "/e:on", "/e:off":
		return true
	}
	return false
}

// unquote takes the program out of a quoted command ("\"C:\\a b\\claude.cmd\" --resume").
func unquote(s string) string {
	s = strings.TrimLeft(s, `"`)
	if i := strings.IndexByte(s, '"'); i >= 0 {
		return s[:i]
	}
	return s
}

// npmPackage is the package a script in node_modules\<package>\… belongs to,
// without a trailing -code or -cli ("@anthropic-ai\claude-code\cli.js" is
// claude); "" when the path is not inside node_modules.
func npmPackage(path string) string {
	parts := strings.FieldsFunc(strings.ToLower(path), func(r rune) bool { return r == '\\' || r == '/' })
	for i := len(parts) - 2; i >= 0; i-- {
		if parts[i] != "node_modules" {
			continue
		}
		pkg := parts[i+1]
		if strings.HasPrefix(pkg, "@") {
			if i+3 >= len(parts) {
				return ""
			}
			pkg = parts[i+2]
		} else if i+2 >= len(parts) {
			return ""
		}
		pkg = strings.TrimSuffix(strings.TrimSuffix(pkg, "-code"), "-cli")
		return pkg
	}
	return ""
}
