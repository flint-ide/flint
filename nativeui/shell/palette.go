package shell

// The command palette (⇧⌘P, components/CommandPalette.tsx): IntelliJ-style
// "Find Action" over the available commands, judged when it opens; the
// recently used first, then the rest; typing ranks by fuzzy match (Rank).
// The recently used are kept for the session.
// TODO: the web UI keeps them in localStorage ("flint.recentCommands");
// persisting them is the settings area's (or a UI state file's) to decide.

type paletteState struct {
	recent []string
}

// maxRecentCommands is how many recently used commands are remembered.
const maxRecentCommands = 8

// OpenCommandPalette opens the palette.
func (s *Shell) OpenCommandPalette() {
	var cmds []Command
	for _, c := range s.Commands.List() {
		if Available(c) && c.Run != nil {
			cmds = append(cmds, c)
		}
	}
	items := make([]Rankable, len(cmds))
	for i, c := range cmds {
		items[i] = Rankable{ID: c.ID, Title: c.Title, Category: c.Category, Keywords: c.Keywords}
	}
	recent := append([]string(nil), s.palette.recent...)
	s.OpenPicker(Picker{
		Placeholder: "Find action…",
		Empty:       "No matching actions",
		Query: func(q string, reply func([]PickItem)) {
			ranked := Rank(items, q, recent)
			out := make([]PickItem, len(ranked))
			firstRest := -1
			if q == "" {
				for i, r := range ranked {
					if !contains(recent, cmds[r.Index].ID) {
						firstRest = i
						break
					}
				}
			}
			for i, r := range ranked {
				c := cmds[r.Index]
				out[i] = PickItem{
					Label: c.Title, Positions: r.Positions, Detail: c.Category, Keys: s.Commands.ShownKeys(c),
					Separated: i == firstRest && i > 0,
					Run: func() {
						s.palette.recent = PushRecent(s.palette.recent, c.ID, maxRecentCommands)
						if cur, ok := s.Commands.Get(c.ID); ok && cur.Run != nil {
							cur.Run()
						}
					},
				}
			}
			reply(out)
		},
	})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
