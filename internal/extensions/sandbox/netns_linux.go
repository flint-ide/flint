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
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A script step's own loopback (Policy.Loopback, LinuxRules.PrivateNetwork)
// and its own pseudo-terminals (Policy.Terminals where Support says so,
// LinuxRules.PrivateTerminals): the program runs in a user namespace of its
// own and a network namespace, where the only interface is its loopback,
// or a mount namespace, where /dev/pts is a new devpts instance that holds
// none of the user's terminals, or both. A Go process has threads and
// unshare(CLONE_NEWUSER) refuses those, so the launcher starts itself again
// in the new namespaces and waits for it.

// loopbackProbed and terminalsProbed cache the probes: whether the kernel
// allows them does not change while Flint runs.
var (
	loopbackProbed  = sync.OnceValues(func() (bool, string) { return probeNamespaces(LinuxRules{PrivateNetwork: true}) })
	terminalsProbed = sync.OnceValues(func() (bool, string) { return probeNamespaces(LinuxRules{PrivateTerminals: true}) })
	readOnlyProbed  = sync.OnceValues(probeReadOnly)
)

// ProbeReadOnly says whether a policy with ReadOnly can be enforced here,
// and why not: it starts the launcher once, in new user and mount
// namespaces, to bind-mount a temporary folder read-only over itself.
func ProbeReadOnly() (ok bool, reason string) { return readOnlyProbed() }

func probeReadOnly() (bool, string) {
	dir, err := os.MkdirTemp("", "flint-ro-probe-")
	if err != nil {
		return false, err.Error()
	}
	defer os.RemoveAll(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return probeNamespaces(LinuxRules{ReadOnly: []string{dir}})
}

// ProbeLoopback says whether a policy with Loopback can be enforced here,
// and why not: it starts the launcher once, in new namespaces, to bring a
// loopback up. Unprivileged user namespaces can be switched off
// (user.max_user_namespaces, Ubuntu's AppArmor restriction, a container's
// seccomp profile). It needs a launcher (Launcher) whose main calls Main.
func ProbeLoopback() (ok bool, reason string) { return loopbackProbed() }

// ProbeTerminals says whether a policy with Terminals gets pseudo-terminals
// of its own here (Support.PrivateTerminals), and why not: it starts the
// launcher once, in new namespaces, to mount a devpts instance of its own.
// Without, Terminals opens the computer's /dev/pts, the user's other
// terminals included.
func ProbeTerminals() (ok bool, reason string) { return terminalsProbed() }

// probeTimeout bounds a probe.
const probeTimeout = 5 * time.Second

// probeNamespaces starts the launcher with rules, as stage 2 would set its
// namespaces up, and stops it there.
func probeNamespaces(rules LinuxRules) (bool, string) {
	launcher, err := Launcher()
	if err != nil {
		return false, err.Error()
	}
	data, err := json.Marshal(launchSpec{Argv: []string{"/bin/true"}, Linux: &rules, ProbeOnly: true})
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
	return false, namespaceReason(string(out), err)
}

// namespaceReason turns a probe's failure into a reason for the user. Only
// a refused namespace means the system does not allow user namespaces; a
// loopback or terminals that would not come up inside one are reported as
// they are.
func namespaceReason(out string, err error) string {
	msg := strings.TrimSpace(out)
	msg = strings.TrimPrefix(msg, "flint: sandbox launcher: ")
	if strings.HasPrefix(msg, namespaceFailure) {
		for _, refused := range []string{"operation not permitted", "permission denied", "no space left on device", "invalid argument"} {
			if strings.Contains(msg, refused) {
				return "unprivileged user namespaces are not allowed on this system (user.max_user_namespaces, or AppArmor's restriction on Ubuntu)"
			}
		}
	}
	switch {
	case strings.HasPrefix(msg, loopbackFailure):
		msg = "the loopback of its own network namespace could not be brought up (" + strings.TrimPrefix(msg, loopbackFailure+": ") + ")"
	case strings.HasPrefix(msg, readOnlyFailure):
		msg = "a read-only mount could not be made (" + strings.TrimPrefix(msg, readOnlyFailure+": ") + ")"
	case strings.HasPrefix(msg, terminalsFailure):
		msg = "a devpts instance of its own could not be mounted (" + strings.TrimPrefix(msg, terminalsFailure+": ") + ")"
	}
	if msg == "" {
		msg = err.Error()
	}
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return msg
}

// The launcher's failures in the two stages start with these.
const (
	namespaceFailure = "namespaces of its own"
	loopbackFailure  = "its own loopback"
	terminalsFailure = "its own pseudo-terminals"
	readOnlyFailure  = "its read-only mounts"
)

// namespaceStage is stage 1: it starts the launcher again (stage 2) in a new
// user namespace, its uid and gid mapped to themselves, and a new network
// namespace (PrivateNetwork) or mount namespace (PrivateTerminals), then
// waits for it and ends as it ended. A user who is not root would lose
// every capability when stage 2 starts (execve as a non-root uid), so the
// ones stage 2 needs are passed as ambient capabilities: CAP_NET_ADMIN to
// bring its loopback up, CAP_SYS_ADMIN to mount its devpts. It drops them
// with all the others (dropCapabilities) before it confines itself. The
// child stays in this process group and session, so the runner's stop and
// the terminal's Ctrl-C reach it directly; SIGTERM and SIGHUP sent to this
// process alone are passed on. It runs nothing else and reads nothing from
// the child.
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
	flags, caps := uintptr(syscall.CLONE_NEWUSER), []uintptr(nil)
	if spec.Linux.PrivateNetwork {
		flags |= syscall.CLONE_NEWNET
		caps = append(caps, unix.CAP_NET_ADMIN)
	}
	if spec.Linux.PrivateTerminals || len(spec.Linux.ReadOnly) > 0 {
		flags |= syscall.CLONE_NEWNS
		caps = append(caps, unix.CAP_SYS_ADMIN)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 flags,
		UidMappings:                []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}},
		GidMappings:                []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}},
		GidMappingsEnableSetgroups: false,
		AmbientCaps:                caps,
		Pdeathsig:                  syscall.SIGKILL,
	}
	var relayPair *os.File
	if len(spec.Linux.Forward) > 0 {
		parent, child, err := newRelayPair()
		if err != nil {
			return fmt.Errorf("%s: %w", relayFailure, err)
		}
		defer parent.Close()
		cmd.ExtraFiles = []*os.File{child}
		relayPair = parent
		defer child.Close()
	}
	// Notify, not Ignore: an ignored signal stays ignored in the child.
	signals := make(chan os.Signal, 8)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGHUP)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s: %w", namespaceFailure, err)
	}
	if relayPair != nil {
		cmd.ExtraFiles[0].Close() // stage 2 has it now; a stage 2 that dies shows as EOF
		go func() {
			lns, err := receiveListeners(relayPair, len(spec.Linux.Forward))
			if err != nil {
				fmt.Fprintf(os.Stderr, "flint: sandbox launcher: %s: %v\n", relayFailure, err)
				_ = cmd.Process.Kill()
				return
			}
			relay(lns, spec.Linux.Forward)
		}()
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

// privateTerminals is stage 2's other set-up: in its own mount namespace
// (mounts made there are not seen outside it), a new devpts instance on
// /dev/pts and its multiplexer over /dev/ptmx. The pseudo-terminals the
// program opens are then of that instance, and the user's own, of the
// computer's instance, are not under /dev/pts any more (nor reachable
// otherwise: Landlock's rule is on the new instance). It refuses to run in
// the computer's own user namespace, where it would change the computer's
// mounts.
func privateTerminals() error {
	uidMap, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return err
	}
	if strings.Join(strings.Fields(string(uidMap)), " ") == "0 0 4294967295" {
		return errors.New("not in a user namespace of its own")
	}
	if err := privateRoot(); err != nil {
		return err
	}
	// No gid=: the tty group is not mapped in this namespace; the
	// terminals get the user's group.
	if err := unix.Mount("devpts", "/dev/pts", "devpts", unix.MS_NOSUID|unix.MS_NOEXEC, "newinstance,ptmxmode=0666,mode=0620"); err != nil {
		return fmt.Errorf("devpts: %w", err)
	}
	if err := unix.Mount("/dev/pts/ptmx", "/dev/ptmx", "", unix.MS_BIND, ""); err != nil {
		return fmt.Errorf("/dev/ptmx: %w", err)
	}
	return nil
}

// privateRoot checks that this process is in a user namespace of its own and
// makes its mounts private to it: nothing it mounts is seen outside.
func privateRoot() error {
	uidMap, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return err
	}
	if strings.Join(strings.Fields(string(uidMap)), " ") == "0 0 4294967295" {
		return errors.New("not in a user namespace of its own")
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		return fmt.Errorf("private mounts: %w", err)
	}
	return nil
}

// readOnlyMounts makes each path a read-only bind mount over itself
// (Policy.ReadOnly). A mount point cannot be renamed or removed, and once
// Landlock is applied (it refuses mount and umount) and the capabilities are
// dropped the process cannot change the mount. A path that is missing or a
// link is an error: the mount would not be where the policy says.
func readOnlyMounts(paths []string) error {
	if err := privateRoot(); err != nil {
		return err
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("%s is not an absolute path", p)
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link", p)
		}
		if err := unix.Mount(p, p, "", unix.MS_BIND|unix.MS_REC, ""); err != nil {
			return fmt.Errorf("bind %s: %w", p, err)
		}
		// The namespace's user may not change the flags it inherits from
		// the mount (nosuid, nodev, noexec, the atime ones): keep them.
		var st unix.Statfs_t
		if err := unix.Statfs(p, &st); err != nil {
			return err
		}
		const inherited = unix.MS_NOSUID | unix.MS_NODEV | unix.MS_NOEXEC | unix.MS_NOATIME | unix.MS_NODIRATIME | unix.MS_RELATIME
		flags := uintptr(unix.MS_BIND|unix.MS_REMOUNT|unix.MS_RDONLY|unix.MS_NOSUID|unix.MS_NODEV) | uintptr(st.Flags)&inherited
		if err := unix.Mount("", p, "", flags, ""); err != nil {
			return fmt.Errorf("remount %s read-only: %w", p, err)
		}
	}
	return nil
}

// dropCapabilities ends stage 2's privileges once its loopback is up: no
// ambient or inheritable capabilities, none permitted or effective, and,
// when it can (a launcher started as root, which would regain them all at
// execve), an empty bounding set. The program it runs then has no
// capability, in its namespace or any other.
func dropCapabilities() error {
	if err := unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0); err != nil {
		return fmt.Errorf("ambient capabilities: %w", err)
	}
	for c := 0; c <= unix.CAP_LAST_CAP; c++ {
		err := unix.Prctl(unix.PR_CAPBSET_DROP, uintptr(c), 0, 0, 0)
		if errors.Is(err, unix.EINVAL) {
			break // beyond this kernel's capabilities
		}
		if err != nil {
			if os.Geteuid() == 0 {
				return fmt.Errorf("bounding set: %w", err)
			}
			break // without CAP_SETPCAP: a non-root execve gains nothing from it
		}
	}
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capset(&hdr, &data[0]); err != nil {
		return fmt.Errorf("capset: %w", err)
	}
	return nil
}
