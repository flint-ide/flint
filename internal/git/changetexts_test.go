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
