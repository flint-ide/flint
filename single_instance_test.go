//go:build !server && !gio

package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// dbusElement is one element of a D-Bus bus name: it may not start with a
// digit (the D-Bus specification, "Valid Bus Names").
var dbusElement = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// Every config directory gets a valid bus name, so Flint starts whatever its
// hash begins with; different directories get different names.
func TestSingleInstanceIDIsAValidBusName(t *testing.T) {
	seen := map[string]string{}
	for i := range 64 {
		dir := fmt.Sprintf("/home/u%d/.config/flint", i)
		id := singleInstanceID(dir)
		if len(id) > 255 {
			t.Fatalf("%s: %q is longer than 255", dir, id)
		}
		for _, el := range strings.Split(id, ".") {
			if !dbusElement.MatchString(el) {
				t.Fatalf("%s: element %q of %q is not a valid bus name element", dir, el, id)
			}
		}
		if other, ok := seen[id]; ok {
			t.Fatalf("%s and %s share %q", dir, other, id)
		}
		seen[id] = dir
	}
}
