//go:build unix

package remotefs

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestPathScoping(t *testing.T) {
	dir, outside := folder(t), folder(t)
	put(t, filepath.Join(dir, "in.txt"), "inside")
	put(t, filepath.Join(dir, "sub", "deep.txt"), "deep")
	put(t, filepath.Join(outside, "secret.txt"), "SECRET")
	put(t, filepath.Join(dir, ".git", "config"), "[core]")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(dir, "abs-link")))
	must(os.Symlink("../"+filepath.Base(outside)+"/secret.txt", filepath.Join(dir, "rel-link")))
	must(os.Symlink(outside, filepath.Join(dir, "dir-link")))
	must(os.Symlink("sub/deep.txt", filepath.Join(dir, "good-link")))
	must(os.Symlink(".git", filepath.Join(dir, "git-link")))
	must(os.Symlink("sub", filepath.Join(dir, "sub-link")))
	must(os.Symlink("sub/../../x", filepath.Join(dir, "up-link")))
	must(os.Symlink("loop2", filepath.Join(dir, "loop1")))
	must(os.Symlink("loop1", filepath.Join(dir, "loop2")))
	f := newFS(true)
	ctx := context.Background()

	bad := []string{
		"../" + filepath.Base(outside) + "/secret.txt", "../x", "a/../../x", "/etc/passwd", filepath.Join(outside, "secret.txt"),
		`C:\Windows\win.ini`, "c:/x", `\\server\share\x`, `a\b`, ".git/config", ".GIT/config",
		"abs-link", "rel-link", "dir-link/secret.txt", "git-link/config", "up-link", "loop1",
	}
	for _, p := range bad {
		// The session refuses the shape first; the file system layer must hold on its own too.
		_, err := f.Read(ctx, dir, p)
		if err == nil {
			t.Errorf("Read(%q) succeeded", p)
		}
		if err := write(f, dir, p); err == nil {
			t.Errorf("Write(%q) succeeded", p)
		}
		if _, err := f.Stat(ctx, dir, p); err == nil {
			t.Errorf("Stat(%q) succeeded", p)
		}
	}
	if b, err := os.ReadFile(filepath.Join(outside, "secret.txt")); err != nil || string(b) != "SECRET" {
		t.Errorf("outside file changed: %q %v", b, err)
	}
	if _, err := f.List(ctx, dir, "dir-link"); err == nil {
		t.Error("a link to a directory outside could be listed")
	}
	if _, err := f.List(ctx, dir, "git-link"); err == nil {
		t.Error("a link to .git could be listed")
	}

	for _, p := range []string{"in.txt", "good-link", "sub-link/deep.txt", "sub/deep.txt"} {
		if _, err := f.Read(ctx, dir, p); err != nil {
			t.Errorf("Read(%q): %v", p, err)
		}
	}

	l, err := f.List(ctx, dir, "")
	must(err)
	kinds := map[string]string{}
	for _, e := range l.Entries {
		kinds[e.Name] = e.Kind
	}
	for name, want := range map[string]string{
		"in.txt": "file", "sub": "dir", "abs-link": "outside", "rel-link": "outside", "dir-link": "outside",
		"good-link": "file", "sub-link": "dir", "git-link": "outside", "loop1": "outside",
	} {
		if kinds[name] != want {
			t.Errorf("kind of %s = %q, want %q", name, kinds[name], want)
		}
	}
	if _, has := kinds[".git"]; has {
		t.Error(".git is listed")
	}

	// A save through an inside link writes its target.
	r, err := f.Read(ctx, dir, "good-link")
	must(err)
	if _, err := f.Write(ctx, dir, wp(dir, "good-link", "changed", r.Version)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "sub", "deep.txt")); string(b) != "changed" {
		t.Errorf("target = %q", b)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "good-link")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the link was replaced")
	}
}

func write(f *FS, dir, p string) error {
	_, err := f.Write(context.Background(), dir, wp(dir, p, "x", "sha256:"+strings.Repeat("0", 64)))
	return err
}

func TestDevicesAndPipes(t *testing.T) {
	dir := folder(t)
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skip("no mkfifo:", err)
	}
	if err := os.Symlink("/dev/null", filepath.Join(dir, "null")); err != nil {
		t.Fatal(err)
	}
	f := newFS(true)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, p := range []string{"pipe", "null"} {
			if _, err := f.Read(context.Background(), dir, p); err == nil {
				t.Errorf("Read(%s) succeeded", p)
			}
			if err := write(f, dir, p); err == nil {
				t.Errorf("Write(%s) succeeded", p)
			}
		}
		if _, err := f.Read(context.Background(), dir, ""); err == nil {
			t.Error("the folder itself was read")
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("reading a FIFO blocked")
	}
	l, _ := f.List(context.Background(), dir, "")
	for _, e := range l.Entries {
		if e.Name == "pipe" && e.Kind != "other" {
			t.Errorf("pipe is %q", e.Kind)
		}
		if e.Name == "null" && e.Kind != "outside" {
			t.Errorf("null is %q", e.Kind)
		}
	}
}

func TestSizeLimitsAndBinary(t *testing.T) {
	dir := folder(t)
	put(t, filepath.Join(dir, "at"), strings.Repeat("a", remoteproto.MaxEdit))
	put(t, filepath.Join(dir, "over"), strings.Repeat("b", remoteproto.MaxEdit+10))
	put(t, filepath.Join(dir, "nul"), "ab\x00cd")
	put(t, filepath.Join(dir, "latin1"), "caf\xe9")
	put(t, filepath.Join(dir, "utf8"), "café ✓")
	f := newFS(true)
	ctx := context.Background()

	r, err := f.Read(ctx, dir, "at")
	if err != nil || r.Truncated || r.Version == "" || r.Size != remoteproto.MaxEdit {
		t.Errorf("at limit: %+v %v", r, err)
	}
	r, err = f.Read(ctx, dir, "over")
	b, _ := r.Decode()
	if err != nil || !r.Truncated || r.Version != "" || len(b) != remoteproto.MaxEdit || r.Size <= remoteproto.MaxEdit {
		t.Errorf("over limit: %+v %v", r.Size, err)
	}
	for _, n := range []string{"nul", "latin1"} {
		r, err = f.Read(ctx, dir, n)
		if err != nil || !r.Binary || r.Data != "" {
			t.Errorf("%s not binary: %+v %v", n, r, err)
		}
	}
	if r, _ = f.Read(ctx, dir, "utf8"); r.Binary {
		t.Error("utf8 file is binary")
	}
	// A cut inside a multi-byte character is cut back, not binary.
	put(t, filepath.Join(dir, "multi"), strings.Repeat("a", remoteproto.MaxEdit-1)+"é"+"tail")
	r, _ = f.Read(ctx, dir, "multi")
	if b, _ := r.Decode(); r.Binary || !r.Truncated || len(b) != remoteproto.MaxEdit-1 {
		t.Errorf("multi: binary=%v len=%d", r.Binary, len(b))
	}

	st, err := f.Stat(ctx, dir, "at")
	if err != nil || st.Kind != "file" || st.Version == "" {
		t.Errorf("stat at: %+v %v", st, err)
	}
	if st, _ = f.Stat(ctx, dir, "over"); st.Version != "" || st.Size != remoteproto.MaxEdit+10 {
		t.Errorf("stat over: %+v", st)
	}

	// Writes.
	if _, err := f.Write(ctx, dir, wp(dir, "utf8", strings.Repeat("c", remoteproto.MaxEdit+1), "sha256:"+strings.Repeat("0", 64))); code(err) != remoteproto.CodeTooLarge {
		t.Errorf("write over limit: %v", err)
	}
	if _, err := f.Write(ctx, dir, wp(dir, "over", "small", "sha256:"+strings.Repeat("0", 64))); code(err) != remoteproto.CodeTooLarge {
		t.Errorf("write over a file that is too big: %v", err)
	}
	// A file that has grown past the limit since it was read.
	put(t, filepath.Join(dir, "grown"), "x")
	g, _ := f.Read(ctx, dir, "grown")
	put(t, filepath.Join(dir, "grown"), strings.Repeat("g", remoteproto.MaxEdit+1))
	if _, err := f.Write(ctx, dir, wp(dir, "grown", "y", g.Version)); code(err) != remoteproto.CodeTooLarge {
		t.Errorf("write over a grown file: %v", err)
	}
	if _, err := f.Write(ctx, dir, wp(dir, "at", strings.Repeat("z", remoteproto.MaxEdit), r0(t, f, dir, "at"))); err != nil {
		t.Errorf("write at limit: %v", err)
	}
}

func r0(t *testing.T, f *FS, dir, p string) string {
	t.Helper()
	_, v := readText(t, f, dir, p)
	return v
}

func TestListLimitsAndOrder(t *testing.T) {
	dir := folder(t)
	for i := range remoteproto.MaxEntries + 5 {
		if err := os.WriteFile(filepath.Join(dir, "f"+strings.Repeat("0", 5-len(itoa(i)))+itoa(i)), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	l, err := newFS(true).List(context.Background(), dir, "")
	if err != nil || !l.Truncated || len(l.Entries) != remoteproto.MaxEntries {
		t.Errorf("entries %d truncated %v err %v", len(l.Entries), l.Truncated, err)
	}
	if !slices.IsSortedFunc(l.Entries, func(a, b remoteproto.Entry) int { return strings.Compare(a.Name, b.Name) }) {
		t.Error("not sorted")
	}
	if _, err := newFS(true).List(context.Background(), dir, "f00001"); err == nil {
		t.Error("listed a file")
	}
}

func itoa(i int) string {
	s := ""
	for {
		s = string(rune('0'+i%10)) + s
		i /= 10
		if i == 0 {
			return s
		}
	}
}

func TestListDropsAwkwardNames(t *testing.T) {
	dir := folder(t)
	put(t, filepath.Join(dir, "ok.txt"), "x")
	put(t, filepath.Join(dir, "back\\slash"), "x")
	put(t, filepath.Join(dir, "new\nline"), "x")
	put(t, filepath.Join(dir, ".GIT", "x"), "x")
	l, err := newFS(true).List(context.Background(), dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 1 || l.Entries[0].Name != "ok.txt" || l.Dropped != 2 {
		t.Errorf("%+v", l)
	}
}

func TestWrites(t *testing.T) {
	dir := folder(t)
	ctx := context.Background()
	f := newFS(true)
	put(t, filepath.Join(dir, "a.txt"), "one")
	_, v1 := readText(t, f, dir, "a.txt")

	// A write with the right version succeeds and returns the new one.
	res, err := f.Write(ctx, dir, wp(dir, "a.txt", "two", v1))
	if err != nil || res.Version == v1 || res.Size != 3 {
		t.Fatalf("write: %+v %v", res, err)
	}
	if got, v := readText(t, f, dir, "a.txt"); got != "two" || v != res.Version {
		t.Errorf("read back %q %s", got, v)
	}

	// A stale version is refused with the current one; the file is unchanged.
	put(t, filepath.Join(dir, "a.txt"), "other writer")
	_, err = f.Write(ctx, dir, wp(dir, "a.txt", "mine", res.Version))
	var e *Error
	if code(err) != remoteproto.CodeConflict {
		t.Fatalf("stale write: %v", err)
	}
	e = err.(*Error)
	if e.Version == nil || e.Version.Version != r0(t, f, dir, "a.txt") {
		t.Errorf("conflict version %+v", e.Version)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); string(b) != "other writer" {
		t.Errorf("file = %q", b)
	}
	// Overwriting against the reported version works.
	if _, err := f.Write(ctx, dir, wp(dir, "a.txt", "mine", e.Version.Version)); err != nil {
		t.Errorf("overwrite: %v", err)
	}

	// Missing files are not created; read-only ones are refused.
	if _, err := f.Write(ctx, dir, wp(dir, "new.txt", "x", v1)); code(err) != remoteproto.CodeRefused {
		t.Errorf("create: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "new.txt")); err == nil {
		t.Error("a file was created")
	}
	put(t, filepath.Join(dir, "ro.txt"), "ro")
	_, rv := readText(t, f, dir, "ro.txt")
	os.Chmod(filepath.Join(dir, "ro.txt"), 0o444)
	if _, err := f.Write(ctx, dir, wp(dir, "ro.txt", "x", rv)); code(err) != remoteproto.CodeRefused {
		t.Errorf("read-only: %v", err)
	}
	if _, err := f.Write(ctx, dir, wp(dir, "sub", "x", rv)); err == nil {
		t.Error("wrote a directory")
	}

	// The mode is kept, and no temporary file is left.
	put(t, filepath.Join(dir, "x.sh"), "#!/bin/sh")
	os.Chmod(filepath.Join(dir, "x.sh"), 0o750)
	_, xv := readText(t, f, dir, "x.sh")
	if _, err := f.Write(ctx, dir, wp(dir, "x.sh", "#!/bin/sh\necho", xv)); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "x.sh")); fi.Mode().Perm() != 0o750 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".flint-save-") {
			t.Errorf("temporary file left: %s", e.Name())
		}
	}
	// A failed write (a read-only directory) leaves none either, when the OS enforces it.
	if os.Getuid() != 0 {
		put(t, filepath.Join(dir, "ro-dir", "f"), "x")
		_, dv := readText(t, f, dir, "ro-dir/f")
		os.Chmod(filepath.Join(dir, "ro-dir"), 0o555)
		defer os.Chmod(filepath.Join(dir, "ro-dir"), 0o755)
		if _, err := f.Write(ctx, dir, wp(dir, "ro-dir/f", "y", dv)); err == nil {
			t.Error("write into a read-only directory succeeded")
		}
		left, _ := os.ReadDir(filepath.Join(dir, "ro-dir"))
		if len(left) != 1 {
			t.Errorf("left %v", left)
		}
	}
}

func TestHardLinkIsReplacedNotWrittenThrough(t *testing.T) {
	dir, outside := folder(t), folder(t)
	secret := filepath.Join(outside, "secret")
	put(t, secret, "SECRET")
	if err := os.Link(secret, filepath.Join(dir, "hard")); err != nil {
		t.Skip("no hard links across these folders:", err)
	}
	f := newFS(true)
	_, v := readText(t, f, dir, "hard")
	if _, err := f.Write(context.Background(), dir, wp(dir, "hard", "CHANGED", v)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(secret); string(b) != "SECRET" {
		t.Errorf("the outside file was written through: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "hard")); string(b) != "CHANGED" {
		t.Errorf("inside = %q", b)
	}
}

func TestFolderMustStayTheSame(t *testing.T) {
	base := folder(t)
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	os.Mkdir(a, 0o755)
	os.Mkdir(b, 0o755)
	link := filepath.Join(base, "link")
	os.Symlink(a, link)
	f := newFS(true)
	if _, err := f.List(context.Background(), link, ""); err != nil {
		t.Fatal(err)
	}
	os.Remove(link)
	os.Symlink(b, link)
	if _, err := f.List(context.Background(), link, ""); code(err) != remoteproto.CodeRefused {
		t.Errorf("a folder that moved: %v", err)
	}
	if _, err := f.List(context.Background(), "relative/dir", ""); err == nil {
		t.Error("relative folder accepted")
	}
}

// A file the daemon's user may not write is refused even when its directory
// is writable: the save renames over it and would change its owner.
func TestWriteRefusesFileOfAnotherOwner(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write every file; the daemon refuses to run as root")
	}
	dir := folder(t)
	f := newFS(true)
	put(t, filepath.Join(dir, "theirs.txt"), "one")
	_, v := readText(t, f, dir, "theirs.txt")
	// No write permission for anyone but the owner bits cleared by the group
	// and other classes: the owner bit alone is not the test, so drop it too.
	for _, mode := range []os.FileMode{0o444, 0o044, 0o004} {
		if err := os.Chmod(filepath.Join(dir, "theirs.txt"), mode); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(context.Background(), dir, wp(dir, "theirs.txt", "x", v)); code(err) != remoteproto.CodeRefused {
			t.Errorf("mode %v: %v", mode, err)
		}
	}
	// The last mode leaves the owner no read bit: give it back to look.
	if err := os.Chmod(filepath.Join(dir, "theirs.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "theirs.txt")); string(b) != "one" {
		t.Errorf("file = %q", b)
	}
}
