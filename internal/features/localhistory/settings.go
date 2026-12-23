package localhistory

import (
	"errors"
	"fmt"
	"time"

	"flint/internal/filehistory"
	"flint/internal/settings"
)

// Settings is the "localHistory" key of settings.json.
type Settings struct {
	// Enabled records versions; off, what was recorded stays until it is
	// too old or cleared.
	Enabled bool `json:"enabled"`
	// Days is how long a version is kept after it was replaced.
	Days int `json:"days"`
	// VersionsPerFile bounds the versions of one file.
	VersionsPerFile int `json:"versionsPerFile"`
	// MaxTotalMB bounds the whole history on disk.
	MaxTotalMB int `json:"maxTotalMB"`
	// MaxFileKB leaves larger files out.
	MaxFileKB int `json:"maxFileKB"`
}

// Section is the "localHistory" key.
var Section = &settings.Section[Settings]{
	Key:       "localHistory",
	Default:   defaults,
	Normalize: normalize,
	Check:     check,
}

func defaults() Settings {
	return Settings{Enabled: true, Days: 14, VersionsPerFile: 100, MaxTotalMB: 500, MaxFileKB: 1024}
}

// bound is a number of the section with its range.
type bound struct {
	name   string
	lo, hi int
	of     func(*Settings) *int
}

var bounds = []bound{
	{"days", 1, 365, func(s *Settings) *int { return &s.Days }},
	{"versionsPerFile", 2, 1000, func(s *Settings) *int { return &s.VersionsPerFile }},
	{"maxTotalMB", 10, 10240, func(s *Settings) *int { return &s.MaxTotalMB }},
	{"maxFileKB", 1, 10240, func(s *Settings) *int { return &s.MaxFileKB }}, // the editor opens up to 10 MB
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
			errs = append(errs, fmt.Errorf("localHistory.%s must be from %d to %d", b.name, b.lo, b.hi))
		}
	}
	return errors.Join(errs...)
}

func (s Settings) limits() filehistory.Limits {
	return filehistory.Limits{
		Age:      time.Duration(s.Days) * 24 * time.Hour,
		Versions: s.VersionsPerFile,
		Bytes:    int64(s.MaxTotalMB) << 20,
	}
}
