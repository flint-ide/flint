//go:build gio && !headless

package main

import (
	"fmt"
	"io"
	"sort"
	"sync"
)

// The backend's events in the Gio window (docs/design/native-ui.md,
// "Events"). App.emit hands every event to gioHost.Emit with the same names
// and payloads the web frontend gets. Each event the native window
// understands has one decoder, registered by name from the init of the
// adapter file of the area that takes it (gio_<area>.go): it turns the
// payload into a typed value, which Emit publishes on the shell's bus
// (shell.Bus), where the areas subscribe by type. Names without a decoder,
// or with a payload of an unexpected type, are not handled (and never a
// panic).

// gioDecoder turns an event's payload into the value published; false when
// the payload isn't what the event carries.
type gioDecoder func(data []any) (any, bool)

var (
	gioDecodersMu sync.Mutex
	gioDecoders   = map[string]gioDecoder{}
)

// registerGioDecoder adds the decoder of an event name. Two decoders for one
// name are a programming error: it panics.
func registerGioDecoder(name string, d gioDecoder) {
	gioDecodersMu.Lock()
	defer gioDecodersMu.Unlock()
	if _, dup := gioDecoders[name]; dup {
		panic("gio: two decoders for the event " + name)
	}
	gioDecoders[name] = d
}

// gioEvent registers the decoder of an event whose first value is a T (a
// value or a pointer to one): conv makes the value published from it.
func gioEvent[T any](name string, conv func(T) any) {
	registerGioDecoder(name, func(data []any) (any, bool) {
		v, ok := payload[T](data)
		if !ok {
			return nil, false
		}
		out := conv(v)
		return out, out != nil
	})
}

// gioEventNoData registers the decoder of an event whose payload is not
// read: v is published.
func gioEventNoData(name string, v any) {
	registerGioDecoder(name, func([]any) (any, bool) { return v, true })
}

// decodeGioEvent decodes an event by name.
func decodeGioEvent(name string, data []any) (any, bool) {
	gioDecodersMu.Lock()
	d := gioDecoders[name]
	gioDecodersMu.Unlock()
	if d == nil {
		return nil, false
	}
	return d(data)
}

// gioDecodedEvents are the names with a decoder, sorted.
func gioDecodedEvents() []string {
	gioDecodersMu.Lock()
	defer gioDecodersMu.Unlock()
	names := make([]string, 0, len(gioDecoders))
	for n := range gioDecoders {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// payload is an event's first value as a T (a value or a pointer to one).
func payload[T any](data []any) (T, bool) {
	var zero T
	if len(data) == 0 {
		return zero, false
	}
	switch v := data[0].(type) {
	case T:
		return v, true
	case *T:
		if v != nil {
			return *v, true
		}
	}
	return zero, false
}

// unknownEvents remembers the events the window didn't handle, so each name
// is logged once, and only when debug is on.
type unknownEvents struct {
	debug bool
	out   io.Writer

	mu   sync.Mutex
	seen map[string]bool
}

// note records name and logs it the first time; it reports whether it was
// the first time.
func (u *unknownEvents) note(name string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.seen[name] {
		return false
	}
	if u.seen == nil {
		u.seen = map[string]bool{}
	}
	u.seen[name] = true
	if u.debug && u.out != nil {
		fmt.Fprintf(u.out, "flint (gio): event %q is not handled by the native window\n", name)
	}
	return true
}
