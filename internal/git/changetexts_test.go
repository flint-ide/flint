package git

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestChangeTexts(t *testing.T) {
	ctx := context.Background()
	main, _ := newTaskRepo(t)
	big := strings.Repeat("x\n", maxChangeText/2+1)
	for name, text := range map[string]string{
		"edited.txt": "a\n", "gone.txt": "b\n", "old name.txt": "1\n2\n3\n4\n", "run.sh": "echo\n", "pic.png": "\x00", "link": "to",
		"hidden.txt": "c\n", "big.txt": big, "crlf.txt": "a\r\n",
	} {
		commitFile(t, main.Root, name, text, "add "+name)
	}
	st, err := main.DiffStat(ctx, "main", 100)
	if err != nil {
		t.Fatal(err)
	}
	base := st.MergeBase
	at := func(name string) string { return filepath.Join(main.Root, name) }
	for _, err := range []error{
		os.Remove(at("gone.txt")), os.Rename(at("old name.txt"), at("new\nname.txt")), os.Chmod(at("run.sh"), 0o755), os.Remove(at("link")), os.Symlink("gone.txt", at("link")),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, main.Root, "edited.txt", "a2\n")
	writeFile(t, main.Root, "pic.png", "\x00\x00")
	writeFile(t, main.Root, "big.txt", big+"y\n")
	writeFile(t, main.Root, "crlf.txt", "a\r\nb\r\n")
	writeFile(t, main.Root, "hidden.txt", "c2\n")
	writeFile(t, main.Root, ".gitattributes", "hidden.txt -diff\n") // git calls it binary now
	mustGit(t, main.Root, "add", "-A")                              // so that git sees the rename
	writeFile(t, main.Root, "untracked.txt", "new\n")

	if st, err = main.DiffStat(ctx, "main", 100); err != nil {
		t.Fatal(err)
	}
	got, err := main.ChangeTexts(ctx, base, st.Files)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ChangeText{
		"edited.txt":     {Before: "a\n", After: "a2\n"},
		"gone.txt":       {Deleted: true, Before: "b\n"},
		"new\nname.txt":  {Before: "1\n2\n3\n4\n", After: "1\n2\n3\n4\n"},
		"run.sh":         {ModeChanged: true, Before: "echo\n", After: "echo\n"},
		"pic.png":        {Unread: unreadBinary},
		"link":           {ModeChanged: true, Unread: unreadOther},
		"hidden.txt":     {Before: "c\n", After: "c2\n"},
		"big.txt":        {Unread: unreadLarge},
		"crlf.txt":       {Before: "a\r\n", After: "a\r\nb\r\n"},
		".gitattributes": {New: true, After: "hidden.txt -diff\n"},
		"untracked.txt":  {New: true, After: "new\n"},
	}
	for name, w := range want {
		if !reflect.DeepEqual(got[name], w) {
			t.Errorf("%q = %+v, want %+v", name, got[name], w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d files, want %d", len(got), len(want))
	}
	if _, err := main.ChangeTexts(ctx, "--output=x", nil); err == nil {
		t.Error("a base that reads as a flag was accepted")
	}
}

// A commit's change is what a clean work tree shows, whatever the work tree
// holds afterwards.
func TestCommitTexts(t *testing.T) {
	ctx := context.Background()
	main, wt := newTaskRepo(t)
	commitFile(t, wt.Root, "bin", "\x00", "binary")
	commitFile(t, wt.Root, "big.txt", strings.Repeat("x\n", maxChangeText/2+1), "big")
	commitFile(t, wt.Root, "a.txt", "changed\n", "text")
	mustGit(t, wt.Root, "mv", "a.txt", "b.txt")
	mustGit(t, wt.Root, "commit", "-qm", "rename")
	head, err := wt.Resolve(ctx, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	read := func(r *Repo) (DiffStat, map[string]ChangeText) {
		t.Helper()
		st, err := r.CommitStat(ctx, "main", head, 100)
		if err != nil {
			t.Fatal(err)
		}
		texts, err := r.CommitTexts(ctx, st.MergeBase, head, st.Files)
		if err != nil {
			t.Fatal(err)
		}
		return st, texts
	}
	want, err := wt.DiffStat(ctx, "main", 100)
	if err != nil {
		t.Fatal(err)
	}
	wantTexts, err := wt.ChangeTexts(ctx, want.MergeBase, want.Files)
	if err != nil || len(wantTexts) < 3 {
		t.Fatalf("%d texts, %v", len(wantTexts), err)
	}
	writeFile(t, wt.Root, "b.txt", "edited since\n")
	writeFile(t, wt.Root, "new.txt", "not committed\n")
	for _, r := range []*Repo{wt, main} { // main has another branch checked out
		if st, texts := read(r); !reflect.DeepEqual(st, want) || !reflect.DeepEqual(texts, wantTexts) {
			t.Errorf("in %s: %+v\n%+v\nwant %+v\n%+v", r.Root, st, texts, want, wantTexts)
		}
	}
	if st, err := wt.CommitStat(ctx, "main", head, 1); err != nil || len(st.Files) != 1 || !st.Truncated || st.Count != want.Count {
		t.Errorf("one file listed: %+v, %v", st, err)
	}
	if _, err := wt.CommitStat(ctx, "main", "--output=x", 1); err == nil {
		t.Error("a commit that reads as a flag was accepted")
	}
	if _, err := wt.CommitTexts(ctx, want.MergeBase, "HEAD", nil); err == nil {
		t.Error("a commit that is not a hash was accepted")
	}
}

func TestChangeTextsStopsAtItsBudget(t *testing.T) {
	r, _ := newTaskRepo(t)
	var files []FileStat
	text := strings.Repeat("x\n", maxChangeText/2)
	for i := range maxChangeTexts/maxChangeText + 1 {
		name := string(rune('a'+i)) + ".txt"
		writeFile(t, r.Root, name, text)
		files = append(files, FileStat{Path: name, Untracked: true})
	}
	mb, _ := r.MergeBase(context.Background(), "HEAD", "HEAD")
	got, err := r.ChangeTexts(context.Background(), mb, files)
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range files {
		if last := i == len(files)-1; got[f.Path].Unread != map[bool]string{true: unreadMany}[last] {
			t.Errorf("%s: %q", f.Path, got[f.Path].Unread)
		}
	}
}
