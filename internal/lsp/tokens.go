package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
)

// SemanticTokens are the names of a range the server knows more about than
// the grammar does. Data holds four numbers per token: line, character,
// length (UTF-16) and the index of its style in Styles.
type SemanticTokens struct {
	Styles []string `json:"styles"`
	Data   []int    `json:"data"`
}

// tokenStyles are the editor's syntax colors a token can take; each is a
// --syn-* variable of the theme.
var tokenStyles = []string{"keyword", "string", "number", "comment", "function", "type", "property"}

// tokenTypeStyle gives the protocol's token types, and common ones servers
// add, the color the grammar uses for the same thing. The types left out
// (variables, parameters, operators, labels) keep the grammar's color, and so
// does a type Flint doesn't know.
var tokenTypeStyle = map[string]string{
	"namespace": "type", "type": "type", "class": "type", "enum": "type", "interface": "type",
	"struct": "type", "typeParameter": "type", "builtinType": "type", "typeAlias": "type", "union": "type",
	"function": "function", "method": "function", "member": "function", "macro": "function", "decorator": "function",
	"property": "property", "enumMember": "property", "event": "property",
	"keyword": "keyword", "modifier": "keyword", "selfKeyword": "keyword",
	"string": "string", "regexp": "string", "character": "string",
	"number": "number", "boolean": "number",
	"comment": "comment",
}

// announcedTokenTypes are the types Flint says it knows; some servers send
// only these.
var announcedTokenTypes = []string{
	"namespace", "type", "class", "enum", "interface", "struct", "typeParameter", "parameter", "variable", "property",
	"enumMember", "event", "function", "method", "macro", "keyword", "modifier", "comment", "string", "number",
	"regexp", "operator", "decorator",
}

// Bounds on semantic tokens; a token is five numbers on the wire.
const (
	maxTokens       = 20000     // in one answer to the editor
	maxTokenNumbers = 5 * 400e3 // kept for a document whose server answers for whole files only
)

var errTokens = errors.New("the language server's semantic tokens don't make sense")

// fullTokens are a whole document's tokens as the server sent them, kept
// because some servers can't be asked for a range: scrolling reads them here,
// and an edit asks for the difference.
type fullTokens struct {
	srv      *server
	version  int // of the document; 0 after a refresh
	resultID string
	data     []uint32
}

// SemanticTokens returns the tokens of a range (the visible lines). ok is
// false when the server has none to offer.
func (m *Manager) SemanticTokens(ctx context.Context, path string, rng Range) (tokens SemanticTokens, ok bool, err error) {
	tokens = SemanticTokens{Styles: tokenStyles, Data: []int{}}
	const capability = "semanticTokensProvider"
	ok, err = m.draw(ctx, path, KindSemanticTokens, capability, func(ctx context.Context, srv *server) error {
		var options struct {
			Legend struct {
				TokenTypes []string `json:"tokenTypes"`
			} `json:"legend"`
		}
		_ = json.Unmarshal(srv.capability(capability), &options)
		var data []uint32
		var err error
		if srv.canSub(capability, "range") {
			var answer struct {
				Data []uint32 `json:"data"`
			}
			err = m.request(ctx, path, "textDocument/semanticTokens/range", rangeParams(path, rng), &answer)
			data = answer.Data
		} else if srv.canSub(capability, "full") {
			data, err = m.documentTokens(ctx, path, srv)
		}
		if err != nil {
			return err
		}
		tokens.Data = decodeTokens(data, options.Legend.TokenTypes, rng)
		return nil
	})
	return tokens, ok, err
}

// documentTokens returns the whole document's tokens, from what is kept when
// neither the text nor the server's mind changed.
func (m *Manager) documentTokens(ctx context.Context, path string, srv *server) ([]uint32, error) {
	m.mu.Lock()
	doc := m.docs[path]
	if doc == nil {
		m.mu.Unlock()
		return nil, nil
	}
	have, version := doc.tokens, doc.version
	m.mu.Unlock()
	if have != nil && have.srv != srv {
		have = nil
	}
	if have != nil && have.version == version {
		return have.data, nil
	}

	method, params := "textDocument/semanticTokens/full", map[string]any{"textDocument": map[string]any{"uri": PathToURI(path)}}
	delta := have != nil && have.resultID != "" && srv.fullDelta()
	if delta {
		method += "/delta"
		params["previousResultId"] = have.resultID
	}
	var answer struct {
		ResultID string      `json:"resultId"`
		Data     []uint32    `json:"data"`
		Edits    []tokenEdit `json:"edits"`
	}
	err := m.request(ctx, path, method, params, &answer)
	if err == nil && delta && answer.Edits != nil {
		answer.Data, err = editTokens(have.data, answer.Edits)
	}
	if err == nil && len(answer.Data) > maxTokenNumbers {
		err = errTokens
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			doc.tokens = nil // the next one starts from the whole
		}
		return nil, err
	}
	doc.tokens = &fullTokens{srv: srv, version: version, resultID: answer.ResultID, data: answer.Data}
	return answer.Data, nil
}

// fullDelta reports whether the server answers with what changed since its
// last answer for the whole document.
func (s *server) fullDelta() bool {
	var options struct {
		Full struct {
			Delta bool `json:"delta"`
		} `json:"full"`
	}
	return json.Unmarshal(s.capability("semanticTokensProvider"), &options) == nil && options.Full.Delta
}

// tokenEdit replaces DeleteCount numbers from Start on; every Start is an
// index into the numbers before any of the edits.
type tokenEdit struct {
	Start       int      `json:"start"`
	DeleteCount int      `json:"deleteCount"`
	Data        []uint32 `json:"data"`
}

func editTokens(data []uint32, edits []tokenEdit) ([]uint32, error) {
	edits = slices.SortedStableFunc(slices.Values(edits), func(a, b tokenEdit) int { return a.Start - b.Start })
	out := make([]uint32, 0, len(data))
	pos := 0
	for _, e := range edits {
		if e.Start < pos || e.DeleteCount < 0 || e.Start > len(data)-e.DeleteCount {
			return nil, errTokens
		}
		out = append(append(out, data[pos:e.Start]...), e.Data...)
		pos = e.Start + e.DeleteCount
	}
	return append(out, data[pos:]...), nil
}

// decodeTokens turns the wire's relative tokens into those of rng that have
// a style (see SemanticTokens).
func decodeTokens(data []uint32, legend []string, rng Range) []int {
	styles := make([]int, len(legend))
	for i, name := range legend {
		styles[i] = slices.Index(tokenStyles, tokenTypeStyle[name])
	}
	out := []int{}
	line, char := 0, 0
	for i := 0; i+5 <= len(data) && len(out) < 4*maxTokens; i += 5 {
		if data[i] > 0 {
			line += int(data[i])
			char = 0
		}
		char += int(data[i+1])
		if line > rng.End.Line {
			break
		}
		if line < rng.Start.Line || int(data[i+3]) >= len(styles) || styles[data[i+3]] < 0 {
			continue
		}
		out = append(out, line, char, int(data[i+2]), styles[data[i+3]])
	}
	return out
}
