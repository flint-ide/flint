// Command terminal is a throwaway Fyne app that hosts github.com/fyne-io/terminal
// on a pty it owns, so the spike can drive it (xdotool), time output processing
// and resize the pty. Not linked into Flint.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/theme"
	"github.com/creack/pty"
	"github.com/fyne-io/terminal"
)

// timedReader wraps the pty so the time the terminal has consumed the last byte is known:
// the terminal parses each chunk before calling Read again, so the Read that
// returns EOF/EIO marks "everything processed" (parsing only, not repainted).
type timedReader struct {
	r     io.Reader
	mu    sync.Mutex
	first time.Time
	last  time.Time
	bytes int64
	done  chan struct{}
	once  sync.Once
	// onRead runs at the start of every Read: the terminal has then parsed the previous chunk.
	onRead func()
}

func (t *timedReader) Read(p []byte) (int, error) {
	if t.onRead != nil {
		t.onRead()
	}
	n, err := t.r.Read(p)
	t.mu.Lock()
	if n > 0 {
		if t.first.IsZero() {
			t.first = time.Now()
		}
		t.bytes += int64(n)
	}
	t.mu.Unlock()
	if err != nil {
		t.mu.Lock()
		t.last = time.Now()
		t.mu.Unlock()
		t.once.Do(func() { close(t.done) })
	}
	return n, err
}

func main() {
	bench := flag.String("bench", "", "run this shell command, print ms until the terminal has parsed all output, exit")
	lat := flag.Int("lat", 0, "keystroke latency test: print N lines first (scrollback fill), then type 200 chars into cat")
	command := flag.String("c", "", "run this shell command interactively (default: bash)")
	width := flag.Float64("w", 1200, "window width")
	height := flag.Float64("h", 700, "window height")
	flag.Parse()

	a := app.New()
	a.Settings().SetTheme(theme.DarkTheme())
	w := a.NewWindow("terminal spike")
	term := terminal.New()
	cfg := make(chan terminal.Config, 4)
	term.AddListener(cfg) // before the first Resize, or the initial size is missed
	w.SetContent(term)
	w.Resize(fyne.NewSize(float32(*width), float32(*height)))

	args := []string{"-l"}
	if *lat > 0 {
		args = []string{"-c", fmt.Sprintf("seq 1 %d; echo FILLED; exec cat", *lat)}
	} else if *bench != "" {
		args = []string{"-c", *bench}
	} else if *command != "" {
		args = []string{"-c", *command}
	}
	cmd := exec.Command("bash", args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor")

	go func() {
		// wait for the first size before starting, so the program sees the real size
		c := <-cfg
		for c.Columns < 20 || c.Rows < 5 { // the widget reports a tiny size first
			c = <-cfg
		}
		f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(c.Rows), Cols: uint16(c.Columns)})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		go func() { // propagate resizes
			for c := range cfg {
				_ = pty.Setsize(f, &pty.Winsize{Rows: uint16(c.Rows), Cols: uint16(c.Columns)})
			}
		}()
		tr := &timedReader{r: f, done: make(chan struct{})}
		start := time.Now()
		if *lat > 0 {
			go latencyTest(term, f, tr, *lat)
		}
		go func() {
			if *bench != "" {
				<-tr.done
				// the UI thread may still be catching up on refreshes queued while parsing
				fyne.DoAndWait(func() {})
				idle := time.Since(start)
				tr.mu.Lock()
				fmt.Printf("RESULT ms=%.0f ui_idle_ms=%.0f firstbyte_ms=%.0f bytes=%d cols=%d rows=%d\n",
					float64(tr.last.Sub(start).Microseconds())/1000, float64(idle.Microseconds())/1000,
					float64(tr.first.Sub(start).Microseconds())/1000, tr.bytes, c.Columns, c.Rows)
				tr.mu.Unlock()
				os.Exit(0)
			}
		}()
		_ = term.RunWithConnection(f, tr)
		if *bench == "" {
			os.Exit(0)
		}
	}()
	w.ShowAndRun()
}

// latencyTest types 200 characters into cat (the tty echoes them) one at a time, after the
// scrollback has been filled, and reports for each: keystroke -> echo parsed by the terminal,
// and keystroke -> main thread free again (a frame can be drawn). It does not see the paint itself.
func latencyTest(term *terminal.Terminal, f *os.File, tr *timedReader, n int) {
	filled := make(chan struct{})
	echo := make(chan struct{}, 1)
	armed := false
	var mu sync.Mutex
	tr.onRead = func() { // previous chunk is parsed
		mu.Lock()
		defer mu.Unlock()
		if armed {
			armed = false
			echo <- struct{}{}
		}
	}
	// FILLED is the last thing printed before cat; wait for the output to go quiet instead of parsing it.
	go func() {
		last := int64(-1)
		for {
			time.Sleep(500 * time.Millisecond)
			tr.mu.Lock()
			b := tr.bytes
			tr.mu.Unlock()
			if b == last && b > 0 {
				close(filled)
				return
			}
			last = b
		}
	}()
	<-filled
	td := time.Now()
	fyne.DoAndWait(func() {}) // how long the UI thread is still busy with the flood
	drain := time.Since(td)
	var parse, frame []float64
	for i := 0; i < 200; i++ {
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		armed = true
		mu.Unlock()
		t0 := time.Now()
		fyne.Do(func() { term.TypedRune('x') })
		<-echo
		t1 := time.Now()
		// the Read after the echo started when the previous chunk was parsed; now wait for the UI thread
		fyne.DoAndWait(func() {})
		t2 := time.Now()
		parse = append(parse, float64(t1.Sub(t0).Microseconds())/1000)
		frame = append(frame, float64(t2.Sub(t0).Microseconds())/1000)
	}
	_ = f
	fmt.Printf("LATDRAIN ms=%.0f (UI thread still busy after the output went quiet)\n", float64(drain.Microseconds())/1000)
	fmt.Printf("LAT lines=%d parse_ms p50=%.1f p95=%.1f max=%.1f | mainthread_free_ms p50=%.1f p95=%.1f max=%.1f\n",
		n, pct(parse, 50), pct(parse, 95), pct(parse, 100), pct(frame, 50), pct(frame, 95), pct(frame, 100))
	os.Exit(0)
}

func pct(v []float64, p int) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	i := (len(s)*p + 99) / 100
	if i >= len(s) {
		i = len(s) - 1
	}
	if i < 0 {
		i = 0
	}
	return s[i]
}
