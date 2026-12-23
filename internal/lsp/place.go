package lsp

import (
	"bytes"
	"encoding/json"
	"os/exec"
	"strings"
)

// Place is where the servers of a folder run when that is not this computer:
// the project's dev container (package devcontainer). The same files have
// other paths there, so the messages of a server in it are translated where
// they are sent and read (conn); the rest of this package sees this
// computer's paths only.
type Place struct {
	// Name completes "isn't installed in …" ("the dev container").
	Name string
	// LookPath finds a program there.
	LookPath func(name string) (string, error)
	// Command is argv started there with its standard streams connected.
	// stop ends what killing the command's own process would leave; it may
	// take a moment (it must end by itself) and is called at most once.
	Command func(argv []string) (cmd *exec.Cmd, stop func())
	// There and Here translate absolute paths: this computer's to the
	// place's and back. ok is false for a file the other side does not have.
	There, Here func(path string) (string, bool)
}

// outsideScheme replaces file: in the URI of a file that only the place has
// (its standard library), so it is never taken for this computer's file of
// that name. A server that gets such a URI back gets its own again.
const outsideScheme = "outside-file"

// toPlace and fromPlace translate the file URIs of a message.
func (p *Place) toPlace(body []byte) []byte {
	return mapURIs(body, func(uri string) string {
		if rest, ok := strings.CutPrefix(uri, outsideScheme+":"); ok {
			return "file:" + rest
		}
		if there, ok := p.There(URIToPath(uri)); ok {
			return PathToURI(there)
		}
		return uri
	})
}

func (p *Place) fromPlace(body []byte) []byte {
	return mapURIs(body, func(uri string) string {
		if here, ok := p.Here(URIToPath(uri)); ok {
			return PathToURI(here)
		}
		if rest, ok := strings.CutPrefix(uri, "file:"); ok {
			return outsideScheme + ":" + rest
		}
		return uri
	})
}

// uriMembers are the members of the protocol's messages that hold a URI.
var uriMembers = map[string]bool{
	"uri": true, "targetUri": true, "rootUri": true, "oldUri": true, "newUri": true, "scopeUri": true, "baseUri": true,
}

// mapURIs replaces the file URIs in a JSON document: the values of
// uriMembers, and member names that are URIs (WorkspaceEdit.changes). Every
// other string (a document's text, a hover) stays as it is. It scans the
// bytes once instead of decoding them: a message can hold a whole file, at
// every key typed.
func mapURIs(body []byte, replace func(uri string) string) []byte {
	if !bytes.Contains(body, []byte("file:")) && !bytes.Contains(body, []byte(`file:\/`)) {
		return body
	}
	var out bytes.Buffer
	copied := 0  // body[:copied] is in out
	member := "" // the last member name
	for i := 0; i < len(body); i++ {
		if body[i] != '"' {
			continue
		}
		end := stringEnd(body, i)
		if end < 0 {
			break // not JSON: left as it is
		}
		raw := body[i:end]
		isName := nextIs(body, end, ':')
		if isName && len(raw) <= 16 {
			member = string(raw[1 : len(raw)-1])
		} else if isName {
			member = ""
		}
		if isName || uriMembers[member] {
			if uri, ok := fileURI(raw); ok {
				if to := replace(uri); to != uri {
					quoted, err := json.Marshal(to)
					if err == nil {
						out.Write(body[copied:i])
						out.Write(quoted)
						copied = end
					}
				}
			}
		}
		i = end - 1
	}
	if copied == 0 {
		return body
	}
	out.Write(body[copied:])
	return out.Bytes()
}

// fileURI decodes a JSON string that is a URI mapURIs translates.
func fileURI(raw []byte) (string, bool) {
	if !bytes.HasPrefix(raw, []byte(`"file:`)) && !bytes.HasPrefix(raw, []byte(`"`+outsideScheme+`:`)) {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return "", false
	}
	return s, true
}

// stringEnd is the index after the JSON string that starts at i, -1 when it
// does not end.
func stringEnd(body []byte, i int) int {
	for j := i + 1; ; {
		n := bytes.IndexByte(body[j:], '"')
		if n < 0 {
			return -1
		}
		j += n
		slashes := 0
		for k := j - 1; k > i && body[k] == '\\'; k-- {
			slashes++
		}
		if j++; slashes%2 == 0 {
			return j
		}
	}
}

func nextIs(body []byte, i int, want byte) bool {
	for ; i < len(body); i++ {
		switch body[i] {
		case ' ', '\t', '\r', '\n':
			continue
		}
		return body[i] == want
	}
	return false
}
