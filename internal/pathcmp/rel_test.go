package pathcmp

import "testing"

func TestRelFor(t *testing.T) {
	for _, tc := range []struct {
		name, goos, root, p string
		want                string
		ok                  bool
	}{
		{"unix inside", "linux", "/r", "/r/a/b", "a/b", true},
		{"unix itself", "linux", "/r", "/r", ".", true},
		{"unix sibling", "linux", "/r", "/rr/a", "", false},
		{"unix parent", "linux", "/r/a", "/r", "", false},
		{"unix dotdot", "darwin", "/r", "/r/../x", "", false},
		{"windows inside", "windows", `C:\Src\App`, `C:\Src\App\pkg\main.go`, "pkg/main.go", true},
		{"windows case", "windows", `C:\Src\App`, `c:\src\app\Pkg\main.go`, "Pkg/main.go", true},
		{"windows slashes", "windows", `C:\Src\App`, `C:/Src/App/pkg`, "pkg", true},
		{"windows itself", "windows", `C:\Src\App`, `c:/src/app/`, ".", true},
		{"windows dotdot escapes", "windows", `C:\Src\App`, `C:\Src\App\..\Other\x`, "", false},
		{"windows dotdot returns", "windows", `C:\Src\App`, `C:\Src\App\a\..\b`, "b", true},
		{"windows sibling prefix", "windows", `C:\Src\App`, `C:\Src\Application\x`, "", false},
		{"windows other drive", "windows", `C:\Src\App`, `D:\Src\App\x`, "", false},
		{"windows relative", "windows", `C:\Src\App`, `pkg\x`, "", false},
		{"windows unc", "windows", `\\srv\share\p`, `\\SRV\Share\p\q`, "q", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := RelFor(tc.goos, tc.root, tc.p)
			if got != tc.want || ok != tc.ok {
				t.Errorf("RelFor(%s, %q, %q) = %q, %v; want %q, %v", tc.goos, tc.root, tc.p, got, ok, tc.want, tc.ok)
			}
		})
	}
}
