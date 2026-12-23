package agentblame

import "flint/internal/settings"

// Settings is the "agentBlame" key of settings.json.
type Settings struct {
	// Enabled records which chat made a commit; off, what was recorded
	// stays and is still shown.
	Enabled bool `json:"enabled"`
}

// Section is the "agentBlame" key.
var Section = &settings.Section[Settings]{
	Key:     "agentBlame",
	Default: func() Settings { return Settings{Enabled: true} },
}
