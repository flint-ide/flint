//go:build windows

package shellenv

import (
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// maxRegistryPath bounds a PATH value read from the registry (the system's own
// limit for an environment variable is 32 KiB).
const maxRegistryPath = 32 * 1024

// systemDirectory is C:\Windows\System32, from the system and never from
// PATH or %ComSpec%.
func systemDirectory() string {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return `C:\Windows\System32`
	}
	return dir
}

// registryPath is the PATH of the system and of the user as the registry holds
// it now, joined with ";": a tool installed after Explorer started is on it.
func registryPath() string {
	var parts []string
	for _, src := range []struct {
		root registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`},
		{registry.CURRENT_USER, `Environment`},
	} {
		if v := readPathValue(src.root, src.path); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, ";")
}

func readPathValue(root registry.Key, path string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	val, typ, err := k.GetStringValue("Path")
	if err != nil || len(val) > maxRegistryPath {
		return ""
	}
	switch typ {
	case registry.EXPAND_SZ:
		if exp, err := registry.ExpandString(val); err == nil {
			return exp
		}
		return ""
	case registry.SZ:
		return val
	}
	return ""
}
