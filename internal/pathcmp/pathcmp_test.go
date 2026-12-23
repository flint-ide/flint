package pathcmp

import "testing"

func TestWithinAndSame(t *testing.T) {
	for _, tc := range []struct {
		goos, root, p string
		within, same  bool
	}{
		{"windows", `C:\Src`, `c:\src\app`, true, false},
		{"windows", `C:\Src\App`, `c:/src/app`, true, true},
		{"windows", `C:\Src`, `C:\Src\a\..\b\c`, true, false},
		{"windows", `C:\a`, `C:\ab`, false, false},
		{"windows", `C:\`, `C:\x\y`, true, false},
		{"windows", `C:\`, `c:\`, true, true},
		{"windows", `C:\a`, `D:\a`, false, false},
		{"windows", `\\?\C:\Src`, `c:\src\x`, true, false},
		{"windows", `\\?\UNC\srv\share\a`, `\\SRV\Share\A\b`, true, false},
		{"windows", `\\srv\share\a`, `\\SRV\Share\a`, true, true},
		{"windows", `\\srv\share`, `\\srv\other\a`, false, false},
		{"windows", `C:\a`, `C:\a\..\..\..\b`, false, false},
		{"windows", `C:\a\b`, `C:\a\..`, false, false},
		{"windows", `C:\`, `C:\..\..\x`, true, false},
		{"windows", `C:\a`, `C:foo`, false, false},
		{"windows", `C:\a`, `\a\b`, false, false},
		{"windows", `C:\a`, `a\b`, false, false},
		{"windows", `C:\a`, `\\.\C:\a`, false, false},
		{"windows", `\\.\C:\a`, `\\.\C:\a`, false, true},
		{"windows", `\\?\Volume{1}\a`, `\\?\Volume{1}\a\b`, false, false},
		{"windows", ``, ``, false, false},
		{"windows", `C:\Src\App\`, `C:\src\app`, true, true},
		{"linux", `/src`, `/src/app`, true, false},
		{"linux", `/src`, `/Src/app`, false, false},
		{"linux", `/src/app`, `/src/app/`, true, true},
		{"linux", `/src/app`, `/src/app2`, false, false},
		{"linux", `/`, `/x`, true, false},
		{"linux", `/a`, `/a/../b`, false, false},
		{"linux", `/a`, `\a\b`, false, false},
		{"darwin", `/Users/Me`, `/users/me/x`, false, false},
		{"darwin", `/Users/Me`, `/Users/Me/x`, true, false},
		{"linux", `rel`, `rel/x`, true, false}, // as a byte comparison, as before
		{"linux", ``, `/x`, false, false},
	} {
		if got := within(tc.goos, tc.root, tc.p); got != tc.within {
			t.Errorf("within(%s, %q, %q) = %v", tc.goos, tc.root, tc.p, got)
		}
		if got := same(tc.goos, tc.root, tc.p); got != tc.same {
			t.Errorf("same(%s, %q, %q) = %v", tc.goos, tc.root, tc.p, got)
		}
	}
}

func TestEscapes(t *testing.T) {
	for _, tc := range []struct {
		goos, rel string
		want      bool
	}{
		{"windows", `..\x`, true},
		{"windows", `../x`, true},
		{"windows", `..`, true},
		{"windows", `x\..\..`, false}, // Rel never returns this unclean; as given it does not start with ..
		{"windows", `..x`, false},
		{"windows", `a\b`, false},
		{"windows", `C:\a`, true},
		{"windows", `\a`, true},
		{"windows", `.`, false},
		{"linux", `../x`, true},
		{"linux", `..\x`, false},
		{"linux", `..`, true},
		{"linux", `/etc`, true},
		{"linux", `a/b`, false},
		{"darwin", `..x`, false},
	} {
		if got := escapes(tc.goos, tc.rel); got != tc.want {
			t.Errorf("escapes(%s, %q) = %v", tc.goos, tc.rel, got)
		}
	}
}

func TestDeviceName(t *testing.T) {
	for name, want := range map[string]bool{
		"nul": true, "CON": true, "com1.txt": true, "LPT9": true, "a.": true, "a ": true,
		"console": false, "com10": false, "a.txt": false, ".env": false,
	} {
		if got := DeviceName(name); got != want {
			t.Errorf("DeviceName(%q) = %v, want %v", name, got, want)
		}
	}
}
