//go:build !windows

package shellenv

// systemDirectory is the Windows system directory; empty elsewhere.
func systemDirectory() string { return "" }

// registryPath is the PATH the Windows registry holds; empty elsewhere.
func registryPath() string { return "" }
