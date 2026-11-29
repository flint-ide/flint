// Package console asks the human at a terminal the questions Flint's
// desktop app shows in native dialogs, for the headless build's daemon
// (docs/design/headless.md, "Questions on the console").
//
// The rules keep an answer a human's: one question at a time; input waiting
// when a question appears is flushed and lines typed while nothing is asked
// are dropped, so nothing answers in advance; yes is the word "yes" and
// anything else is Cancel; the text shown is cleaned of control and bidi
// characters and bounded, so an agent's words cannot move the cursor or fake
// Flint's frame. At the end of input (Ctrl-D, a closed terminal) every later
// question is refused without being shown.
package console

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"flint/internal/cli"
)

// Bounds of what a question shows.
const (
	// MaxMessage bounds a question's message, in bytes; a longer one is cut
	// with "…".
	MaxMessage = 4000
	// maxTitle bounds a title and maxButton a button's label, in bytes.
	maxTitle  = 300
	maxButton = 120
	// maxButtons bounds the buttons of a choice.
	maxButtons = 20
	// maxLine bounds a line read; a longer one is read to its end and
	// counts as no answer.
	maxLine = 4096
)

// Rule is the line Flint draws above a question.
const Rule = "──── Flint asks ─────────────────────────────────────────────"

// Console is a terminal Flint asks on. Its methods are safe for concurrent
// use.
type Console struct {
	out   io.Writer
	flush func() error

	// turn is held by the question on screen (a one-slot semaphore, so a
	// waiting asker can give up).
	turn chan struct{}
	// outMu serializes writes, so a status line never splits a frame.
	outMu sync.Mutex

	mu sync.Mutex
	// answer is the question on screen's, nil while nothing is asked: a
	// line read then is dropped.
	answer chan string
	// closed is closed at the end of input.
	closed chan struct{}
	// dropped counts lines read while nothing was asked (tests).
	dropped atomic.Int64
}

// New starts reading lines from in. out shows the questions; flush throws
// away input not read yet (nil when there is nothing to flush).
func New(in io.Reader, out io.Writer, flush func() error) *Console {
	c := &Console{out: out, flush: flush, turn: make(chan struct{}, 1), closed: make(chan struct{})}
	go c.read(in)
	return c
}

// read hands each line to the question on screen, or drops it.
func (c *Console) read(in io.Reader) {
	defer close(c.closed)
	r := bufio.NewReaderSize(in, maxLine)
	for {
		line, err := readLine(r)
		if err != nil {
			return
		}
		c.mu.Lock()
		if c.answer != nil {
			select {
			case c.answer <- line:
			default: // answered already
			}
		} else {
			c.dropped.Add(1)
		}
		c.mu.Unlock()
	}
}

// readLine reads one line without its ending; a line longer than maxLine
// is consumed and returned as "", which answers nothing.
func readLine(r *bufio.Reader) (string, error) {
	line, isPrefix, err := r.ReadLine()
	if err != nil {
		return "", err
	}
	if !isPrefix {
		return string(line), nil
	}
	for isPrefix {
		if _, isPrefix, err = r.ReadLine(); err != nil {
			return "", err
		}
	}
	return "", nil
}

// Closed reports the end of input: every question is refused from then on.
func (c *Console) Closed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

// Printf writes a status line, never inside a question's frame.
func (c *Console) Printf(format string, args ...any) {
	c.outMu.Lock()
	defer c.outMu.Unlock()
	fmt.Fprintf(c.out, format, args...)
}

// Ask asks a yes/no question and reports whether the human typed yes. Cancel
// is the default: any other line, an empty one included. A question waiting
// behind another one when ctx ends is never shown; one on screen stays until
// it is answered, and Ask returns false at once, ignoring the late answer.
func (c *Console) Ask(ctx context.Context, title, message, ok string) bool {
	prompt := fmt.Sprintf("Type yes to %s, or press Enter to cancel: ", bound(cli.Clean(oneLine(ok)), maxButton))
	line, answered := c.ask(ctx, title, message, nil, prompt)
	return answered && strings.EqualFold(strings.TrimSpace(line), "yes")
}

// Choose asks a question with buttons, numbered from 1, and returns the
// button whose number the human typed, "" for Cancel (anything else).
// It waits like Ask.
func (c *Console) Choose(ctx context.Context, title, message string, buttons []string) string {
	if len(buttons) == 0 {
		return ""
	}
	buttons = buttons[:min(len(buttons), maxButtons)]
	prompt := fmt.Sprintf("Type a number from 1 to %d, or press Enter to cancel: ", len(buttons))
	line, answered := c.ask(ctx, title, message, buttons, prompt)
	if !answered {
		return ""
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 1 || n > len(buttons) {
		return ""
	}
	return buttons[n-1]
}

// ask shows one question when its turn comes and returns the line typed;
// answered is false when nothing was (ctx ended, end of input).
func (c *Console) ask(ctx context.Context, title, message string, buttons []string, prompt string) (string, bool) {
	if c.Closed() || ctx.Err() != nil {
		return "", false
	}
	select {
	case c.turn <- struct{}{}:
	case <-ctx.Done():
		return "", false
	case <-c.closed:
		return "", false
	}
	if c.Closed() || ctx.Err() != nil {
		<-c.turn
		return "", false
	}
	answer := make(chan string, 1)
	c.mu.Lock()
	c.answer = answer
	c.mu.Unlock()
	// After the question listens and before it shows: a line typed (or
	// pasted) earlier answers nothing.
	if c.flush != nil {
		_ = c.flush()
	}
	c.outMu.Lock()
	fmt.Fprint(c.out, frame(title, message, buttons, prompt))
	c.outMu.Unlock()

	done := func(result string) {
		c.mu.Lock()
		c.answer = nil
		c.mu.Unlock()
		c.Printf("──── %s\n\n", result)
		<-c.turn
	}
	select {
	case line := <-answer:
		done("answered")
		return line, true
	case <-c.closed:
		done("no answer: the input ended")
		return "", false
	case <-ctx.Done():
		// Like a dialog, it stays until answered; the asker has gone.
		go func() {
			select {
			case <-answer:
				done("answered too late: ignored")
			case <-c.closed:
				done("no answer: the input ended")
			}
		}()
		return "", false
	}
}

// frame is a question as shown: Flint's rule, the title, the message
// indented (so its lines never start where Flint's do), the buttons, the
// prompt.
func frame(title, message string, buttons []string, prompt string) string {
	var b strings.Builder
	b.WriteString("\n" + Rule + "\n")
	b.WriteString(bound(cli.Clean(oneLine(title)), maxTitle) + "\n")
	if msg := strings.TrimSpace(bound(cli.Clean(message), MaxMessage)); msg != "" {
		for line := range strings.SplitSeq(msg, "\n") {
			b.WriteString("  " + strings.ReplaceAll(line, "\t", "  ") + "\n")
		}
	}
	for i, btn := range buttons {
		fmt.Fprintf(&b, "  %d) %s\n", i+1, bound(cli.Clean(oneLine(btn)), maxButton))
	}
	b.WriteString(prompt)
	return b.String()
}

// oneLine puts a title or a label on one line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// bound cuts s to at most n bytes on a rune boundary, with "…".
func bound(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}
