package settings

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"unicode"
)

// MaxFileSize is the largest settings.json Flint reads; a larger file is a
// Problem, never applied.
const MaxFileSize = 1 << 20

// maxProblemMessage caps Problem.Message: it may quote a value from the file.
const maxProblemMessage = 300

// A Problem says why settings.json cannot be applied: which key and why.
type Problem struct {
	Key     string `json:"key"`     // dotted key ("editor.fontSize"); "" for a syntax error
	Line    int    `json:"line"`    // 1-based, for syntax errors only (0 otherwise)
	Column  int    `json:"column"`  // 1-based, with Line
	Message string `json:"message"` // without the key

	err error // the check's own error, for errors.Is
}

// Error is the sentence the UI and the log show: "editor.fontSize: font size
// 40 out of range 8–32" or "line 12, column 5: invalid character …".
func (p *Problem) Error() string {
	switch {
	case p.Line > 0:
		return fmt.Sprintf("line %d, column %d: %s", p.Line, p.Column, p.Message)
	case p.Key != "":
		return p.Key + ": " + p.Message
	}
	return p.Message
}

// Unwrap returns the error the problem was made from, if any.
func (p *Problem) Unwrap() error { return p.err }

// newProblem names key in err's message, unless the message already starts
// with it ("editor: …" for key "editor").
func newProblem(key string, err error) *Problem {
	var p *Problem
	if errors.As(err, &p) {
		return p
	}
	msg := err.Error()
	if key != "" {
		if rest, ok := strings.CutPrefix(msg, key+": "); ok {
			msg = rest
		} else if rest, ok := strings.CutPrefix(msg, key+"."); ok {
			// "sessions.replayKiB 9 out of range" from a nested check: keep
			// the longer key.
			if i := strings.IndexAny(rest, ": "); i > 0 {
				key, msg = key+"."+rest[:i], strings.TrimLeft(rest[i:], ": ")
			}
		}
	}
	return &Problem{Key: key, Message: clipMessage(msg), err: err}
}

func clipMessage(s string) string {
	if len(s) <= maxProblemMessage {
		return s
	}
	cut := maxProblemMessage
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// Parse decodes data strictly: syntax errors, values of the wrong type and
// values Validate refuses are a *Problem; nothing is replaced by a default.
// Missing keys keep their defaults and unknown keys are ignored, as in Load.
// A valid file gives exactly what Load gives.
func Parse(data []byte) (Settings, error) {
	s := Default()
	if err := json.Unmarshal(data, &s); err != nil {
		return Settings{}, decodeProblem(data, err)
	}
	if err := Validate(s); err != nil {
		return Settings{}, err
	}
	return Normalize(s), nil
}

// decodeProblem turns an encoding/json error into a Problem naming the line
// and column (syntax) or the key (type).
func decodeProblem(data []byte, err error) *Problem {
	var syn *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syn):
		line, col := position(data, syn.Offset)
		return &Problem{Line: line, Column: col, Message: clipMessage(syn.Error()), err: err}
	case errors.As(err, &typ):
		return &Problem{
			Key:     jsonKey(typ.Field),
			Message: fmt.Sprintf("expected %s, found %s", jsonKind(typ.Type), foundKind(typ.Value)),
			err:     err,
		}
	}
	return &Problem{Message: clipMessage(err.Error()), err: err}
}

// position is the 1-based line and column of byte offset in data (where
// encoding/json stopped reading).
func position(data []byte, offset int64) (line, col int) {
	offset = min(max(offset, 0), int64(len(data)))
	before := data[:offset]
	line = 1 + bytes.Count(before, []byte("\n"))
	col = int(offset) - (bytes.LastIndexByte(before, '\n') + 1)
	return line, max(col, 1)
}

// jsonKey drops the Go names encoding/json puts in a field path for embedded
// structs ("editor.Font.fontSize" → "editor.fontSize"); settings.json keys
// all start in lower case.
func jsonKey(field string) string {
	parts := strings.Split(field, ".")
	out := parts[:0]
	for _, p := range parts {
		if p != "" && !unicode.IsUpper(rune(p[0])) {
			out = append(out, p)
		}
	}
	return strings.Join(out, ".")
}

// jsonKind names a Go type as the JSON value it is read from.
func jsonKind(t reflect.Type) string {
	if t == nil {
		return "another value"
	}
	switch t.Kind() {
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Float32, reflect.Float64:
		return "a number"
	case reflect.String:
		return "a string"
	case reflect.Slice, reflect.Array:
		return "a list"
	case reflect.Map, reflect.Struct:
		return "an object"
	case reflect.Pointer:
		return jsonKind(t.Elem())
	}
	return "another value"
}

// foundKind names the JSON value encoding/json found ("string", "number 1.5").
func foundKind(v string) string {
	kind, rest, _ := strings.Cut(v, " ")
	switch kind {
	case "string":
		return "a string"
	case "number":
		if rest != "" {
			return "the number " + clipMessage(rest)
		}
		return "a number"
	case "bool":
		return "true or false"
	case "array":
		return "a list"
	case "object":
		return "an object"
	}
	return clipMessage(v)
}

// Revision is the SHA-256 (hex) of a settings file's bytes; "" for a missing
// file. Content, not mtime: equal bytes are the same revision whatever the
// timestamps say.
func Revision(data []byte, exists bool) string {
	if !exists {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ReadFile reads path once and returns its bytes and revision (missing: nil,
// "", nil). A file larger than MaxFileSize is a *Problem.
func ReadFile(path string) (data []byte, rev string, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err = io.ReadAll(io.LimitReader(f, MaxFileSize+1))
	if err != nil {
		return nil, "", fmt.Errorf("read %s: %w", path, err)
	}
	if len(data) > MaxFileSize {
		return nil, "", &Problem{Message: "settings.json is larger than 1 MiB"}
	}
	if data == nil {
		data = []byte{}
	}
	return data, Revision(data, true), nil
}

// LoadFile reads path as Flint does at startup: the result is forgiving (a
// broken file never keeps Flint from starting; see Load), rev is the revision
// of the bytes read, and problem is why the file can't be applied as it is
// (Parse's *Problem, or the read error), nil when it can.
func LoadFile(path string) (s Settings, rev string, problem error) {
	data, rev, err := ReadFile(path)
	if err != nil {
		return Default(), rev, err
	}
	if data == nil {
		return Default(), "", nil
	}
	parsed, err := Parse(data)
	if err == nil {
		return parsed, rev, nil
	}
	forgiving, decErr := decode(data)
	if decErr != nil {
		forgiving = Default()
	}
	return forgiving, rev, err
}

// A RestartKey is a value Flint reads once: a change is saved and shown, but
// takes effect When ("after restart", "when a folder is opened again").
type RestartKey struct {
	Key  string               // dotted key
	When string               // when a change takes effect
	Get  func(s Settings) any // the value, compared with reflect.DeepEqual
}

// RestartKeys are the built-in values Flint reads once; a feature section
// lists its own in Section.Restart.
var RestartKeys = []RestartKey{
	{Key: "sessions.background", When: "after restart", Get: func(s Settings) any { return s.Sessions.Background }},
	{Key: "watchExclude", When: "when a folder is opened again", Get: func(s Settings) any { return s.WatchExclude }},
}

// Pending lists the restart keys whose value in now differs from started (the
// settings Flint started with), built-in keys first, then sections in file order.
func Pending(started, now Settings) []RestartKey {
	keys := slices.Clone(RestartKeys)
	for _, sec := range registered() {
		keys = append(keys, sec.restartKeys()...)
	}
	var out []RestartKey
	for _, k := range keys {
		if !reflect.DeepEqual(k.Get(started), k.Get(now)) {
			out = append(out, k)
		}
	}
	return out
}
