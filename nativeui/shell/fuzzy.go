package shell

import (
	"slices"
	"strings"
	"unicode"
)

// Palette filtering, ported from frontend/src/lib/commandSearch.ts:
// subsequence fuzzy matching where word starts and runs of consecutive
// letters beat scattered hits. Positions are rune indexes.

// FuzzyMatch is a match's score and the matched runes of the text.
type FuzzyMatch struct {
	Score     float64
	Positions []int
}

const (
	scoreWordStart   = 8
	scoreConsecutive = 6
	scoreFirstChar   = 3
)

func isWordStart(text []rune, i int) bool {
	if i == 0 {
		return true
	}
	prev := text[i-1]
	if unicode.IsSpace(prev) || strings.ContainsRune("-_./:()…", prev) {
		return true
	}
	// camelCase / PascalCase boundary
	return prev == unicode.ToLower(prev) && text[i] != unicode.ToLower(text[i])
}

func indexFrom(s []rune, r rune, from int) int {
	if from < 0 {
		from = 0
	}
	for i := from; i < len(s); i++ {
		if s[i] == r {
			return i
		}
	}
	return -1
}

func matchFrom(q, text, lower []rune, from int, jump bool) *FuzzyMatch {
	var positions []int
	score := 0.0
	at := from
	for _, ch := range q {
		i := indexFrom(lower, ch, at)
		if i < 0 {
			return nil
		}
		if jump && len(positions) > 0 && i != positions[len(positions)-1]+1 {
			j := i
			for j >= 0 && !isWordStart(text, j) {
				j = indexFrom(lower, ch, j+1)
			}
			if j >= 0 {
				i = j
			}
		}
		score++
		if isWordStart(text, i) {
			score += scoreWordStart
		}
		if len(positions) > 0 {
			prev := positions[len(positions)-1]
			if i == prev+1 {
				score += scoreConsecutive
			}
			score -= float64(min(i-prev-1, 6)) * 0.5
		}
		positions = append(positions, i)
		at = i + 1
	}
	if len(positions) > 0 && positions[0] == 0 {
		score += scoreFirstChar
	}
	return &FuzzyMatch{Score: score, Positions: positions}
}

// Fuzzy matches query against text, ignoring case and the query's spaces;
// nil when it doesn't match.
func Fuzzy(query, text string) *FuzzyMatch {
	q := []rune(strings.ToLower(strings.Join(strings.Fields(query), "")))
	if len(q) == 0 {
		return &FuzzyMatch{}
	}
	rt := []rune(text)
	lower := []rune(strings.ToLower(text))
	if len(lower) != len(rt) { // a rune whose lower case has another length
		lower = make([]rune, len(rt))
		for i, r := range rt {
			lower[i] = unicode.ToLower(r)
		}
	}
	var best *FuzzyMatch
	for start := indexFrom(lower, q[0], 0); start >= 0; start = indexFrom(lower, q[0], start+1) {
		greedy := matchFrom(q, rt, lower, start, false)
		if greedy == nil {
			break // a later start cannot match if this one did not
		}
		for _, m := range []*FuzzyMatch{greedy, matchFrom(q, rt, lower, start, true)} {
			if m != nil && (best == nil || m.Score > best.Score) {
				best = m
			}
		}
	}
	return best
}

// Rankable is what the palette ranks.
type Rankable struct {
	ID, Title, Category, Keywords string
}

// Ranked is an entry in palette order with the matched runes of its title.
type Ranked struct {
	Index     int // into the items given
	Positions []int
}

// Rank orders palette entries (rankCommands). An empty query lists the
// recently used first, then the rest in their order; otherwise only matches,
// best first: the title counts most, then "category title", then keywords,
// with a small boost for recent use. Ties go to the shorter title.
func Rank(items []Rankable, query string, recent []string) []Ranked {
	recency := func(id string) float64 {
		i := slices.Index(recent, id)
		if i < 0 {
			return 0
		}
		return max(0.5, 3-float64(i)*0.5)
	}
	if strings.TrimSpace(query) == "" {
		var out []Ranked
		byID := map[string]int{}
		for i, it := range items {
			if _, dup := byID[it.ID]; !dup {
				byID[it.ID] = i
			}
		}
		for _, id := range recent {
			if i, ok := byID[id]; ok {
				out = append(out, Ranked{Index: i})
			}
		}
		for i, it := range items {
			if !slices.Contains(recent, it.ID) {
				out = append(out, Ranked{Index: i})
			}
		}
		return out
	}
	type scored struct {
		Ranked
		score float64
	}
	var all []scored
	for i, it := range items {
		if m := bestMatch(it, query); m != nil {
			all = append(all, scored{Ranked{i, m.Positions}, m.Score + recency(it.ID)})
		}
	}
	slices.SortStableFunc(all, func(a, b scored) int {
		switch {
		case a.score != b.score:
			if a.score > b.score {
				return -1
			}
			return 1
		case len([]rune(items[a.Index].Title)) != len([]rune(items[b.Index].Title)):
			return len([]rune(items[a.Index].Title)) - len([]rune(items[b.Index].Title))
		}
		return a.Index - b.Index
	})
	out := make([]Ranked, len(all))
	for i, s := range all {
		out[i] = s.Ranked
	}
	return out
}

func bestMatch(it Rankable, query string) *FuzzyMatch {
	var best *FuzzyMatch
	consider := func(m *FuzzyMatch) {
		if m != nil && (best == nil || m.Score > best.Score) {
			best = m
		}
	}
	consider(Fuzzy(query, it.Title))
	if it.Category != "" {
		prefix := len([]rune(it.Category)) + 1
		if both := Fuzzy(query, it.Category+" "+it.Title); both != nil {
			var pos []int
			for _, p := range both.Positions {
				if p >= prefix {
					pos = append(pos, p-prefix)
				}
			}
			consider(&FuzzyMatch{Score: both.Score - 2, Positions: pos})
		}
	}
	if it.Keywords != "" {
		if kw := Fuzzy(query, it.Keywords); kw != nil {
			consider(&FuzzyMatch{Score: kw.Score - 4})
		}
	}
	return best
}

// PushRecent moves id to the front of a most-recently-used list of at most
// max entries.
func PushRecent(recent []string, id string, max int) []string {
	out := []string{id}
	for _, r := range recent {
		if r != id {
			out = append(out, r)
		}
	}
	return out[:min(len(out), max)]
}
