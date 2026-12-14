package shell

import (
	"reflect"
	"slices"
	"sync"
)

// Bus carries the backend's events to the areas as typed Go values
// (docs/design/native-ui.md, "Events"). The host decodes each event once, by
// name, into a value of a type an area declares (or a type of Flint's
// internal packages) and publishes it; areas subscribe by type. It is safe
// for concurrent use: Publish is called from the backend's goroutines.
//
// Subscribe runs its handler on the UI goroutine, in the order the values
// were published (from one goroutine; values published from different
// goroutines have no order between them, as with the backend's events).
// SubscribeDirect runs its handler on the publishing goroutine, at once: for
// the few hot paths that write into something safe for concurrent use (a
// terminal's screen model) and must not wait for a frame.
type Bus struct {
	post func(func()) // runs a function on the UI goroutine; nil runs it at once (tests)

	mu   sync.Mutex
	subs map[reflect.Type][]*subscription
}

type subscription struct {
	direct bool
	fn     func(any)
}

// NewBus makes a bus whose handlers run through post (Shell.Post: the UI
// goroutine). With a nil post, handlers run on the publishing goroutine.
func NewBus(post func(func())) *Bus {
	return &Bus{post: post, subs: map[reflect.Type][]*subscription{}}
}

// Subscribe calls fn with every value of type T published, on the UI
// goroutine. It returns the function that ends the subscription.
func Subscribe[T any](b *Bus, fn func(T)) (cancel func()) {
	return b.add(reflect.TypeFor[T](), &subscription{fn: func(v any) { fn(v.(T)) }})
}

// SubscribeDirect calls fn with every value of type T published, on the
// publishing goroutine. fn must not block and must be safe for concurrent
// use.
func SubscribeDirect[T any](b *Bus, fn func(T)) (cancel func()) {
	return b.add(reflect.TypeFor[T](), &subscription{direct: true, fn: func(v any) { fn(v.(T)) }})
}

func (b *Bus) add(t reflect.Type, s *subscription) func() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subs[t] = append(b.subs[t], s)
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.subs[t] = slices.DeleteFunc(b.subs[t], func(x *subscription) bool { return x == s })
	}
}

// Publish hands v to the subscribers of its dynamic type and reports
// whether there was any. A nil v is dropped.
func (b *Bus) Publish(v any) bool {
	if v == nil {
		return false
	}
	b.mu.Lock()
	subs := slices.Clone(b.subs[reflect.TypeOf(v)])
	b.mu.Unlock()
	var queued []*subscription
	for _, s := range subs {
		if s.direct || b.post == nil {
			s.fn(v)
		} else {
			queued = append(queued, s)
		}
	}
	if len(queued) > 0 {
		// One post for all handlers keeps their order with other posts.
		b.post(func() {
			for _, s := range queued {
				s.fn(v)
			}
		})
	}
	return len(subs) > 0
}

// Subscribed reports whether a value of v's type has a subscriber.
func (b *Bus) Subscribed(v any) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs[reflect.TypeOf(v)]) > 0
}
