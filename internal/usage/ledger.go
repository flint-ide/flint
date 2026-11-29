package usage

// A turn's usage reaches the store twice: model call by model call as it
// streams (AddCall), and as the engine's totals when the turn ends (Settle).
// The calls go into the rows at once, as unpriced tokens, so a turn that
// never gets totals (stopped, failed, killed) keeps what it spent; the
// ledger remembers what a running turn added so its totals can replace it
// without counting anything twice.

// ledger is what one running turn added to the rows.
type ledger struct {
	parts  map[Key]Totals
	first  Key   // the row that counted the turn
	tokens int64 // input + output added
	cut    bool  // already counted in CutTurns (Close cut it while it ran)
}

func (s *Store) keyOf(e Entry) Key {
	return Key{
		Day: s.today(), Project: clean(e.Project, maxField), Agent: clean(e.Agent, maxField),
		Model: clean(e.Model, maxField), Task: clean(e.Task, maxField), Chat: clean(e.Chat, maxField),
	}
}

// addRow adds t to k's row. Called with s.mu held.
func (s *Store) addRow(k Key, t Totals) {
	if i, ok := s.index[k]; ok {
		s.f.Rows[i].Totals = s.f.Rows[i].Totals.add(t)
		return
	}
	s.index[k] = len(s.f.Rows)
	s.f.Rows = append(s.f.Rows, Row{Key: k, Totals: t})
}

// AddCall adds one model call's increment (e.Usage's tokens; any cost is
// ignored) to e's row as unpriced tokens, and to the ledger of turn. The
// first call of a turn counts the turn (Turns 1).
func (s *Store) AddCall(turn string, e Entry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed { // quitting: the turn is already counted as cut
		return nil
	}
	u := e.Usage
	t := Totals{
		InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens,
		UnpricedInputTokens: u.InputTokens, UnpricedOutputTokens: u.OutputTokens,
		UnpricedCacheReadTokens: u.CacheReadTokens, UnpricedCacheWriteTokens: u.CacheWriteTokens,
		UnpricedCacheWrite1hTokens: min(u.UnpricedCacheWrite1hTokens, u.CacheWriteTokens),
	}
	k := s.keyOf(e)
	l := s.ledgers[turn]
	if l == nil {
		if s.ledgers == nil {
			s.ledgers = map[string]*ledger{}
		}
		l = &ledger{parts: map[Key]Totals{}, first: k}
		s.ledgers[turn] = l
		t.Turns = 1
	}
	l.parts[k] = l.parts[k].add(t)
	l.tokens += t.InputTokens + t.OutputTokens
	s.addRow(k, t)
	s.touchChat(k, label(e.Label))
	return s.changed()
}

// Settle records a turn's totals (entries as Add takes them). Without a
// ledger they are added as Add does. With one, they replace what the ledger
// added when they report a cost, or at least as many tokens as the ledger
// holds (complete totals always do; Claude Code's result of an interrupted
// turn is all zeros and does not); otherwise the ledger stays, the totals are
// dropped and the turn counts as cut. A ledger that Close cut is settled the
// same way (a result arriving late) and the turn stops counting as cut. It
// reports whether the totals were used.
func (s *Store) Settle(turn string, parts []Entry) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.ledgers[turn]
	delete(s.ledgers, turn)
	var tokens int64
	var cost float64
	for _, e := range parts {
		tokens += e.Usage.InputTokens + e.Usage.OutputTokens
		cost += e.Usage.CostUSD
	}
	if l != nil && tokens < l.tokens && cost <= 0 {
		if !l.cut {
			s.cutLocked(l)
		}
		return false, s.changed()
	}
	if l != nil {
		for k, t := range l.parts {
			if i, ok := s.index[k]; ok {
				s.f.Rows[i].Totals = s.f.Rows[i].Totals.sub(t)
			}
		}
		if l.cut { // the totals came after all: not a cut turn
			if i, ok := s.index[l.first]; ok {
				s.f.Rows[i].CutTurns = max(s.f.Rows[i].CutTurns-1, 0)
			}
		}
	}
	for _, e := range parts {
		k := s.keyOf(e)
		s.addRow(k, e.Usage)
		s.touchChat(k, label(e.Label))
	}
	return true, s.changed()
}

// EndTurn closes turn's ledger without totals: its tokens stay as counted
// and the turn counts as cut. A turn without a ledger is a no-op.
func (s *Store) EndTurn(turn string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.ledgers[turn]
	if l == nil {
		return nil
	}
	delete(s.ledgers, turn)
	if !l.cut {
		s.cutLocked(l)
	}
	return s.changed()
}

// cutLocked marks l's turn as cut on the row that counted it.
func (s *Store) cutLocked(l *ledger) {
	if i, ok := s.index[l.first]; ok {
		s.f.Rows[i].CutTurns++
	}
}

// Running reports whether turn has a ledger: calls were counted and neither
// totals nor EndTurn closed it yet.
func (s *Store) Running(turn string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ledgers[turn] != nil
}
