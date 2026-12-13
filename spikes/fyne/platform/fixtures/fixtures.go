// Package fixtures holds the view models the prototype draws: the protocol's own examples
// and the shapes the stats and docker extensions send.
package fixtures

import "embed"

// FS holds the *.json fixtures.
//
//go:embed *.json
var FS embed.FS
