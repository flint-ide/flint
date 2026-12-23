package coverage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLoadLCOV(t *testing.T) {
	outside := t.TempDir()
	real, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(outside, "link")
	if err := os.Symlink(real, root); err != nil {
		t.Skip("no symbolic links")
	}
	files := map[string]string{
		"a.js":      "// a comment\nfunction a(x) {\n  if (x) return 1\n  return 2\n}\n\nmodule.exports = a\n",
		"b.py":      "# note\nx = 1\n",
		"b_test.py": "x = 1\n",
		"twice.js":  "one()\ntwo()\nthree()\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(real, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lcov := strings.ReplaceAll(`TN:
SF:a.js
FN:2,a
DA:1,1
DA:2,1
DA:3,1
DA:4,0
DA:5,1
DA:6,1
DA:7,3
DA:90,1
BRDA:3,0,0,0
BRDA:3,0,1,2
BRDA:4,1,0,-
end_of_record
SF:ROOT/b.py
DA:1,1
DA:2,1,abcdef
BRDA:2,0,jump to line 3, or so,1
end_of_record
SF:b_test.py
DA:1,1
end_of_record
SF:twice.js
DA:1,1
DA:2,0
DA:3,1
BRDA:1,0,0,0
BRDA:3,0,0,0
end_of_record
SF:twice.js
DA:1,1
DA:2,1
DA:3,0
end_of_record
SF:../elsewhere.js
DA:1,1
end_of_record
SF:empty.js
end_of_record
`, "ROOT", filepath.ToSlash(real))
	out := filepath.Join(outside, "lcov.info")
	if err := os.WriteFile(out, []byte(lcov), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := LCOV{Dir: root, Root: root, Skip: func(p string) bool { return strings.HasSuffix(p, "_test.py") }}
	r, err := LoadLCOV(out, time.Now().Add(time.Second), opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []File{
		{Path: filepath.Join(root, "a.js"), Statements: 8, Covered: 7},
		{Path: filepath.Join(root, "b.py"), Statements: 2, Covered: 2},
		{Path: filepath.Join(root, "twice.js"), Statements: 3, Covered: 3},
	}
	if got := r.Files(); !slices.Equal(got, want) {
		t.Errorf("files = %+v, want %+v", got, want)
	}
	for name, want := range map[string][]Mark{
		"a.js":     {{2, Covered}, {3, Partial}, {4, Uncovered}, {7, Covered}},
		"b.py":     {{2, Covered}},
		"twice.js": {{1, Covered}, {2, Covered}, {3, Partial}},
	} {
		if got := r.Marks(filepath.Join(root, name), files[name]); !slices.Equal(got, want) {
			t.Errorf("%s: marks = %v, want %v", name, got, want)
		}
	}

	opts.Only = []string{filepath.Join(root, "twice.js")}
	if r, err = LoadLCOV(out, time.Now().Add(time.Second), opts); err != nil || len(r.Files()) != 1 || r.Files()[0].Path != opts.Only[0] {
		t.Errorf("only twice.js: %+v, %v", r.Files(), err)
	}

	for name, text := range map[string]string{"DA before SF": "DA:1,1\n", "a bad line": "SF:a.js\nDA:x,1\n", "no record": "end_of_record\n"} {
		if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadLCOV(out, time.Now(), opts); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if _, err := LoadLCOV(filepath.Join(root, "missing"), time.Now(), opts); err == nil {
		t.Error("a missing file: no error")
	}
}
