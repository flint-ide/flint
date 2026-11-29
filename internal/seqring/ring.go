// Package seqring keeps the newest numbered items of a stream (terminal
// output, chat events) under a byte and a count bound, so a long-running
// session costs a fixed amount of memory. The background host and the
// headless daemon's chat transcripts share it.
package seqring

import "sort"

// Item is one numbered entry of a ring. Data is never modified after adding,
// so replies may share it.
type Item struct {
	Seq  uint64
	Data []byte
}

// Ring keeps the newest items under two bounds, bytes and count (0: no count
// bound), so a long-running terminal or chat costs a fixed amount of memory.
// The newest Item is always kept, even when it alone exceeds the byte bound.
// Callers lock around it.
type Ring struct {
	items    []Item
	bytes    int
	maxBytes int
	maxItems int
}

// New makes a ring bounded by maxBytes and maxItems.
func New(maxBytes, maxItems int) *Ring { return &Ring{maxBytes: maxBytes, maxItems: maxItems} }

// Last is the newest seq, 0 for an empty ring.
func (r *Ring) Last() uint64 {
	if len(r.items) == 0 {
		return 0
	}
	return r.items[len(r.items)-1].Seq
}

// Oldest is the oldest seq kept, 0 for an empty ring.
func (r *Ring) Oldest() uint64 {
	if len(r.items) == 0 {
		return 0
	}
	return r.items[0].Seq
}

// Add appends an Item and evicts the oldest ones over the bounds. Seqs must
// grow; an Item that does not is ignored (it would break lookups).
func (r *Ring) Add(seq uint64, data []byte) {
	if seq <= r.Last() {
		return
	}
	r.items = append(r.items, Item{Seq: seq, Data: data})
	r.bytes += len(data)
	drop := 0
	for len(r.items)-drop > 1 && (r.bytes > r.maxBytes || (r.maxItems > 0 && len(r.items)-drop > r.maxItems)) {
		r.bytes -= len(r.items[drop].Data)
		r.items[drop] = Item{} // let the data go
		drop++
	}
	if drop > 0 {
		// Copy down instead of reslicing: a resliced head would keep the
		// evicted prefix of the backing array alive for good.
		n := copy(r.items, r.items[drop:])
		clear(r.items[n:])
		r.items = r.items[:n]
	}
}

// After returns the items newer than afterSeq, at most budget bytes of them
// (but at least one). reset is true when items between afterSeq and the oldest
// one were evicted, or afterSeq is ahead of the ring (a host that restarted
// or an id that was reused): the items are then the whole ring. more is true
// when the budget cut the list; ask again from the last Item's seq.
func (r *Ring) After(afterSeq uint64, budget int) (items []Item, reset, more bool) {
	if len(r.items) == 0 {
		return nil, false, false
	}
	start := 0
	switch {
	case afterSeq > r.Last() || afterSeq+1 < r.items[0].Seq:
		reset = true
	default:
		start = sort.Search(len(r.items), func(i int) bool { return r.items[i].Seq > afterSeq })
	}
	size := 0
	end := start
	for end < len(r.items) {
		n := len(r.items[end].Data)
		if end > start && size+n > budget {
			more = true
			break
		}
		size += n
		end++
	}
	return append([]Item(nil), r.items[start:end]...), reset, more
}

// Len is the number of items kept.
func (r *Ring) Len() int { return len(r.items) }

// Bytes is the size of the items kept.
func (r *Ring) Bytes() int { return r.bytes }

// MaxBytes is the byte bound.
func (r *Ring) MaxBytes() int { return r.maxBytes }
