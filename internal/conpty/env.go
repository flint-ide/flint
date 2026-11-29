package conpty

import (
	"errors"
	"sort"
	"strings"
	"unicode/utf16"
)

// Proc is a process in a console's job.
type Proc struct {
	PID, PPID int
	// Exe is the executable's file name ("node.exe").
	Exe string
	// Start is the process's creation time (100 ns ticks since 1601), 0 when
	// it could not be read.
	Start uint64
}

// environmentBlock builds a CreateProcess environment from "NAME=value"
// entries: names compare case-insensitively (Path and PATH are one variable;
// the last entry wins, as os/exec does), sorted case-insensitively as Windows
// expects, UTF-16, double-NUL-terminated. An entry with a NUL is refused.
func environmentBlock(env []string) ([]uint16, error) {
	type entry struct{ name, full string }
	byName := map[string]entry{}
	for _, kv := range env {
		if strings.ContainsRune(kv, 0) {
			return nil, errors.New("environment entry contains a NUL byte")
		}
		// A name may start with '=' ("=C:=C:\x"), the drive-directory entries.
		eq := strings.IndexByte(kv[min(1, len(kv)):], '=')
		if eq < 0 {
			continue // not a NAME=value entry
		}
		name := kv[:eq+min(1, len(kv))]
		byName[strings.ToUpper(name)] = entry{name, kv}
	}
	keys := make([]string, 0, len(byName))
	for k := range byName {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var block []uint16
	for _, k := range keys {
		block = append(block, utf16.Encode([]rune(byName[k].full))...)
		block = append(block, 0)
	}
	if len(block) == 0 {
		block = append(block, 0) // an empty block is two NULs
	}
	return append(block, 0), nil
}
