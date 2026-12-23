package rewind

import (
	"errors"
	"fmt"
	"time"

	"flint/internal/settings"
)

// Settings is the "rewind" key of settings.json.
type Settings struct {
	// Enabled notes the files before every turn; off, what was kept stays
	// until it is too old or cleared.
	Enabled bool `json:"enabled"`
	// Days is how long a turn's files are kept.
	Days int `json:"days"`
	// MaxTotalMB bounds the copies on disk.
	MaxTotalMB int `json:"maxTotalMB"`
	// MaxFileKB leaves larger files out.
	MaxFileKB int `json:"maxFileKB"`
}

// Section is the "rewind" key.
var Section = &settings.Section[Settings]{
	Key:       "rewind",
	Default:   defaults,
	Normalize: normalize,
	Check:     check,
}

func defaults() Settings {
	return Settings{Enabled: true, Days: 14, MaxTotalMB: 500, MaxFileKB: 5120}
}

// bound is a number of the section with its range.
type bound struct {
	name   string
	lo, hi int
	of     func(*Settings) *int
}

var bounds = []bound{
	{"days", 1, 365, func(s *Settings) *int { return &s.Days }},
	{"maxTotalMB", 10, 10240, func(s *Settings) *int { return &s.MaxTotalMB }},
	{"maxFileKB", 1, 10240, func(s *Settings) *int { return &s.MaxFileKB }}, // below what filehistory.Blobs reads back
}

func normalize(s Settings) Settings {
	def := defaults()
	for _, b := range bounds {
		if n := b.of(&s); *n < b.lo || *n > b.hi {
			*n = *b.of(&def)
		}
	}
	return s
}

func check(s Settings) error {
	var errs []error
	for _, b := range bounds {
		if n := *b.of(&s); n < b.lo || n > b.hi {
			errs = append(errs, fmt.Errorf("rewind.%s must be from %d to %d", b.name, b.lo, b.hi))
		}
	}
	return errors.Join(errs...)
}

func (s Settings) limits() limits {
	return limits{age: time.Duration(s.Days) * 24 * time.Hour, bytes: int64(s.MaxTotalMB) << 20}
}
