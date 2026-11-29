//go:build unix

package terminal

import (
	"syscall"
	"time"
)

// hangUp sends SIGHUP to the shell's process group (pty.Start makes it a session leader),
// which is what closing a terminal window does. A shell that ignores SIGHUP
// would live on (and, in the background host, hold its id), so after grace
// the group is killed unless the shell has been waited for by then.
func hangUp(s *session, grace time.Duration) {
	if s.cmd.Process != nil {
		pid := s.cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		go func() {
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-s.gone:
			case <-timer.C:
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}()
	}
	_ = s.pty.Close()
}
