package claude

import "flint/internal/agentsession"

// maxCalls bounds the model calls remembered per turn. A call's sightings
// come within seconds of each other, so forgetting the oldest only bounds
// memory.
const maxCalls = 4096

// callUsage is what one model call was seen to have used: the largest value
// of each field (the output count of a streaming call grows).
type callUsage struct {
	input, write, write1h, read, output int
	model                               string
}

// observeCall raises the stored figures of API message id to u's and emits
// what rose as a KindUsageCall increment, attributed to model. Every sighting
// of a message (message_start, assistant lines, message_delta) calls it; one
// that adds nothing emits nothing. The turn's result stays authoritative:
// the store reconciles to it, or keeps these when the turn has none.
func (s *session) observeCall(id, model string, u *apiUsage) {
	if u == nil || id == "" {
		return
	}
	tr := &s.tr
	c := tr.calls[id]
	if c == nil {
		if len(tr.callOrder) >= maxCalls {
			delete(tr.calls, tr.callOrder[0])
			tr.callOrder = tr.callOrder[1:]
		}
		c = &callUsage{}
		tr.calls[id] = c
		tr.callOrder = append(tr.callOrder, id)
	}
	if model != "" {
		c.model = model
	}
	w1 := max(min(u.CacheCreation.write1h(), u.CacheCreationInputTokens)-c.write1h, 0)
	in, wr, rd, out := max(u.InputTokens-c.input, 0), max(u.CacheCreationInputTokens-c.write, 0),
		max(u.CacheReadInputTokens-c.read, 0), max(u.OutputTokens-c.output, 0)
	if in+wr+rd+out == 0 {
		return
	}
	c.input, c.write, c.write1h, c.read, c.output = c.input+in, c.write+wr, c.write1h+w1, c.read+rd, c.output+out
	s.emit(agentsession.Event{Kind: agentsession.KindUsageCall, Usage: &agentsession.Usage{
		InputTokens: in + wr + rd, OutputTokens: out, CacheReadTokens: rd, CacheWriteTokens: wr, CacheWrite1hTokens: min(w1, wr), Model: c.model,
	}})
}

// resetCalls forgets the turn's calls (a result ended it).
func (tr *translator) resetCalls() {
	tr.calls, tr.callOrder = map[string]*callUsage{}, nil
}
