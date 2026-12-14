package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// The helper process: when FLINT_PLATFORM_HELPER is set, the test binary
// acts as another launch of the program instead of running tests.
func TestMain(m *testing.M) {
	switch os.Getenv("FLINT_PLATFORM_HELPER") {
	case "":
		os.Exit(m.Run())
	case "launch":
		// A second launch: `flint <args>` in its working directory.
		_, err := ClaimInstance(InstanceOptions{
			ID:   os.Getenv("FLINT_PLATFORM_ID"),
			Dir:  os.Getenv("FLINT_PLATFORM_DIR"),
			Args: append([]string{"flint"}, strings.Fields(os.Getenv("FLINT_PLATFORM_ARGS"))...),
		})
		switch {
		case errors.Is(err, ErrAlreadyRunning):
			fmt.Println("handed-off")
			os.Exit(0)
		case err == nil:
			fmt.Println("first")
			os.Exit(3)
		default:
			fmt.Println("error:", err)
			os.Exit(4)
		}
	case "hold":
		// A first instance that runs until it is killed.
		in, err := ClaimInstance(InstanceOptions{ID: os.Getenv("FLINT_PLATFORM_ID"), Dir: os.Getenv("FLINT_PLATFORM_DIR")})
		if err != nil {
			fmt.Println("error:", err)
			os.Exit(4)
		}
		_ = in
		fmt.Println("holding")
		select {}
	}
}

func helper(t *testing.T, mode, dir, id, args, cwd string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(),
		"FLINT_PLATFORM_HELPER="+mode, "FLINT_PLATFORM_DIR="+dir,
		"FLINT_PLATFORM_ID="+id, "FLINT_PLATFORM_ARGS="+args)
	cmd.Dir = cwd
	return cmd
}

// A second process hands its arguments and working directory to the first
// and exits; the first one gets them through OnLaunch.
func TestInstanceSecondLaunchHandsOff(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	got := make(chan Launch, 2)
	in, err := ClaimInstance(InstanceOptions{ID: "test.flint", Dir: dir, OnLaunch: func(l Launch) { got <- l }})
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()

	out, err := helper(t, "launch", dir, "test.flint", "some/folder a.go", cwd).CombinedOutput()
	if err != nil {
		t.Fatalf("second launch: %v: %s", err, out)
	}
	if strings.TrimSpace(string(out)) != "handed-off" {
		t.Fatalf("second launch said %q", out)
	}
	select {
	case l := <-got:
		want := Launch{Args: []string{"flint", "some/folder", "a.go"}, WorkingDir: cwd}
		if real, err := filepath.EvalSymlinks(cwd); err == nil && l.WorkingDir == real {
			want.WorkingDir = real // macOS: /var is /private/var
		}
		if !reflect.DeepEqual(l, want) {
			t.Fatalf("OnLaunch got %+v, want %+v", l, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OnLaunch was not called")
	}
}

// A different ID is a different instance.
func TestInstanceOtherIDIsFirst(t *testing.T) {
	dir := t.TempDir()
	in, err := ClaimInstance(InstanceOptions{ID: "test.a", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, _ := helper(t, "launch", dir, "test.b", "", dir).CombinedOutput()
	if strings.TrimSpace(string(out)) != "first" {
		t.Fatalf("launch with another ID said %q, want first", out)
	}
}

// When the first instance dies, its lock goes with it and the next launch
// is first, even though its socket file is still there.
func TestInstanceAfterFirstDies(t *testing.T) {
	dir := t.TempDir()
	hold := helper(t, "hold", dir, "test.dies", "", dir)
	stdout, err := hold.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := hold.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, _ := stdout.Read(buf)
	if strings.TrimSpace(string(buf[:n])) != "holding" {
		_ = hold.Process.Kill()
		t.Fatalf("holder said %q", buf[:n])
	}

	// While it runs, this process is a second launch.
	_, err = ClaimInstance(InstanceOptions{ID: "test.dies", Dir: dir, Args: []string{"flint"}})
	if !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("claim while held: %v, want ErrAlreadyRunning", err)
	}

	_ = hold.Process.Kill()
	_ = hold.Wait()
	if _, err := os.Stat(filepath.Join(dir, "test.dies.sock")); err != nil {
		t.Logf("socket file gone already: %v", err)
	}
	in, err := ClaimInstance(InstanceOptions{ID: "test.dies", Dir: dir})
	if err != nil {
		t.Fatalf("claim after the first died: %v", err)
	}
	in.Close()
}

// Close releases the claim for the next launch, in this process too.
func TestInstanceCloseReleases(t *testing.T) {
	dir := t.TempDir()
	in, err := ClaimInstance(InstanceOptions{ID: "test.close", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := in.Close(); err != nil {
		t.Fatal(err)
	}
	_ = in.Close()
	in2, err := ClaimInstance(InstanceOptions{ID: "test.close", Dir: dir})
	if err != nil {
		t.Fatalf("claim after Close: %v", err)
	}
	in2.Close()
}

// A lock held by a first instance that never listens: the second launch
// gives up after HandoffTimeout with an error that is not ErrAlreadyRunning.
func TestInstanceHandoffTimeout(t *testing.T) {
	dir := t.TempDir()
	lock, held, err := acquireInstanceLock(dir, "test.mute")
	if err != nil || !held {
		t.Fatalf("lock: %v %v", held, err)
	}
	defer lock.release()
	start := time.Now()
	_, err = ClaimInstance(InstanceOptions{ID: "test.mute", Dir: dir, Args: []string{"flint"}, HandoffTimeout: 300 * time.Millisecond})
	if err == nil || errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("got %v, want a hand-off error", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestInstanceIDValidation(t *testing.T) {
	for _, id := range []string{"", "..", "a/b", "a b", strings.Repeat("x", 65)} {
		if _, err := ClaimInstance(InstanceOptions{ID: id, Dir: t.TempDir()}); err == nil {
			t.Errorf("ID %q accepted", id)
		}
	}
}

// Several launches at once all arrive.
func TestInstanceConcurrentLaunches(t *testing.T) {
	dir := t.TempDir()
	got := make(chan Launch, 8)
	in, err := ClaimInstance(InstanceOptions{ID: "test.many", Dir: dir, OnLaunch: func(l Launch) { got <- l }})
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	errs := make(chan error, 4)
	for i := range 4 {
		go func() {
			_, err := ClaimInstance(InstanceOptions{ID: "test.many", Dir: dir, Args: []string{"flint", fmt.Sprint(i)}, WorkingDir: "/"})
			errs <- err
		}()
	}
	for range 4 {
		if err := <-errs; !errors.Is(err, ErrAlreadyRunning) {
			t.Fatalf("launch: %v", err)
		}
	}
	seen := map[string]bool{}
	for range 4 {
		l := <-got
		seen[l.Args[1]] = true
	}
	if len(seen) != 4 {
		t.Fatalf("launches seen: %v", seen)
	}
}
