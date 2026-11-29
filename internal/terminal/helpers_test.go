package terminal

import (
	"bytes"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu     sync.Mutex
	out    bytes.Buffer
	exited chan int
	titles chan Info
	states chan string
}

func newRecorder() *recorder {
	return &recorder{exited: make(chan int, 1), titles: make(chan Info, 32), states: make(chan string, 32)}
}

func (r *recorder) AgentState(_, state string) {
	select {
	case r.states <- state:
	default:
	}
}

func (r *recorder) Output(_ string, data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.out.Write(data)
}

func (r *recorder) Exited(_ string, code int) { r.exited <- code }

func (r *recorder) Title(_ string, info Info) {
	select {
	case r.titles <- info:
	default:
	}
}

func (r *recorder) output() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.out.String()
}

func waitExit(t *testing.T, r *recorder) int {
	t.Helper()
	select {
	case code := <-r.exited:
		return code
	case <-time.After(5 * time.Second):
		t.Fatalf("terminal did not exit; output so far: %q", r.output())
		return 0
	}
}
