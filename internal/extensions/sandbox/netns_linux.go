package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A script step's own loopback (Policy.Loopback, LinuxRules.PrivateNetwork):
// the program runs in a user and a network namespace of its own, where the
// only interface is its loopback. A Go process has threads and
// unshare(CLONE_NEWUSER) refuses those, so the launcher starts itself again
// in the new namespaces and waits for it.

// loopbackProbed caches ProbeLoopback: whether the kernel allows it does not
// change while Flint runs.
var loopbackProbed = sync.OnceValues(probeLoopback)

// ProbeLoopback says whether a policy with Loopback can be enforced here,
// and why not: it starts the launcher once, in new namespaces, to bring a
// loopback up. Unprivileged user namespaces can be switched off
// (user.max_user_namespaces, Ubuntu's AppArmor restriction, a container's
// seccomp profile). It needs a launcher (Launcher) whose main calls Main.
func ProbeLoopback() (ok bool, reason string) { return loopbackProbed() }

// probeTimeout bounds ProbeLoopback.
const probeTimeout = 5 * time.Second

func probeLoopback() (bool, string) {
	launcher, err := Launcher()
	if err != nil {
		return false, err.Error()
	}
	data, err := json.Marshal(launchSpec{Argv: []string{"/bin/true"}, Linux: &LinuxRules{PrivateNetwork: true}, ProbeOnly: true})
	if err != nil {
		return false, err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, launcher, LaunchArg)
	cmd.Env = []string{launchEnv + "=" + string(data)}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true, ""
	}
	return false, loopbackReason(string(out), err)
}

// loopbackReason turns the probe's failure into a reason for the user.
func loopbackReason(out string, err error) string {
	msg := strings.TrimSpace(out)
	msg = strings.TrimPrefix(msg, "flint: sandbox launcher: ")
	for _, refused := range []string{"operation not permitted", "permission denied", "no space left on device", "invalid argument"} {
		if strings.Contains(msg, refused) {
			return "unprivileged user namespaces are not allowed on this system (user.max_user_namespaces, or AppArmor's restriction on Ubuntu)"
		}
	}
	if msg == "" {
		msg = err.Error()
	}
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return msg
}

// namespaceStage is stage 1: it starts the launcher again (stage 2) in a new
// user namespace, its uid and gid mapped to themselves, and a new network
// namespace, then waits for it and ends as it ended. The child stays in this
// process group and session, so the runner's stop and the terminal's Ctrl-C
// reach it directly; SIGTERM and SIGHUP sent to this process alone are
// passed on. It runs nothing else and reads nothing from the child.
func namespaceStage(spec launchSpec, env []string) error {
	self, err := launcherPath()
	if err != nil {
		return err
	}
	spec.Stage = 2
	data, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	cmd := exec.Command(self, LaunchArg)
	cmd.Env = append(append([]string{}, env...), launchEnv+"="+string(data))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	uid, gid := os.Getuid(), os.Getgid()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}},
		GidMappingsEnableSetgroups: false,
		Pdeathsig:                  syscall.SIGKILL,
	}
	// Notify, not Ignore: an ignored signal stays ignored in the child.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("a network namespace of its own: %w", err)
	}
	go func() {
		for sig := range signals {
			if sig == syscall.SIGTERM || sig == syscall.SIGHUP {
				_ = cmd.Process.Signal(sig)
			}
		}
	}()
	_ = cmd.Wait()
	status, _ := cmd.ProcessState.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		sig := status.Signal()
		signal.Reset(sig)
		_ = syscall.Kill(os.Getpid(), sig)
		time.Sleep(time.Second) // a signal Go does not let end it (SIGPIPE from kill)
		os.Exit(128 + int(sig))
	}
	os.Exit(status.ExitStatus())
	return nil
}

// privateLoopback is stage 2's first act: it checks that this process is in
// a network namespace whose only interface is the loopback (a launcher
// started as stage 2 anywhere else fails, rather than run with the host's
// network), and brings that loopback up.
func privateLoopback() error {
	ifaces, err := net.Interfaces()
	if err != nil {
		return err
	}
	for _, i := range ifaces {
		if i.Name != "lo" {
			return errors.New("not in a network namespace of its own")
		}
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	ifr, err := unix.NewIfreq("lo")
	if err != nil {
		return err
	}
	if err := unix.IoctlIfreq(fd, unix.SIOCGIFFLAGS, ifr); err != nil {
		return fmt.Errorf("SIOCGIFFLAGS: %w", err)
	}
	ifr.SetUint16(ifr.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(fd, unix.SIOCSIFFLAGS, ifr); err != nil {
		return fmt.Errorf("SIOCSIFFLAGS: %w", err)
	}
	return nil
}
