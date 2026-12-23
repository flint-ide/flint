package mcptools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"flint/internal/codenav"
	"flint/internal/mcpserver"
)

// The tools that ask the language servers about the code of the agent's
// folder (docs/design/code-paths.md). Two, not one for each question: every
// tool costs context in every chat.
const (
	ToolQueryCode = "query_code"
	ToolCallPath  = "find_call_path"
)

// CodeNames lists them.
var CodeNames = []string{ToolQueryCode, ToolCallPath}

// Time for an answer: the first question may start a server, which loads the
// folder.
const (
	CodeQueryTimeout = 90 * time.Second
	CallPathTimeout  = 150 * time.Second
)

// Coder answers questions about the code of root for the agent that calls
// (package main implements it and decides whether it may; tests use a fake).
type Coder interface {
	Ask(ctx context.Context, root, query, symbol, file string, limit int) (codenav.Answer, error)
	FindPath(ctx context.Context, root, from, to string) (codenav.Path, error)
}

const symbolHelp = `Name, Type.Name, file.go:Name, or file.go:120 for the function around that line`

func (s *Sources) codeTools() []mcpserver.Tool {
	return []mcpserver.Tool{
		{
			Name:  ToolQueryCode,
			Title: "Ask about code",
			Description: "Asks this folder's language server about a symbol: more exact than a text search, because it knows types, scopes and imports. " +
				"Each answer line is path:line, the enclosing function and the code. Use grep for text, comments and languages without a server.",
			InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
				`"query":{"type":"string","enum":["%s"],"description":"callers and calls are for functions; symbols lists a file's declarations, or those of the folder whose name contains symbol."},`+
				`"symbol":{"type":"string","description":"%s. For symbols: a file or part of a name."},`+
				`"file":{"type":"string","description":"Only the symbol of this name in this file."},`+
				`"limit":{"type":"integer","minimum":1,"maximum":%d,"description":"Most lines (default %d)."}`+
				`},"required":["query","symbol"],"additionalProperties":false}`,
				strings.Join(codenav.Queries, `","`), symbolHelp, codenav.MaxPlaces, codenav.DefaultPlaces)),
			Timeout: CodeQueryTimeout,
			Call:    s.queryCode,
		},
		{
			Name:  ToolCallPath,
			Title: "Find call path",
			Description: "How does one function reach another? Finds the shortest chains of calls between them, also through interfaces (\"may call\"), " +
				"with the place of every call; \"or\" starts another way from the line above with less indent. When it finds none it says where the trail ends; that is no proof that there is none.",
			InputSchema: json.RawMessage(fmt.Sprintf(`{"type":"object","properties":{`+
				`"from":{"type":"string","description":"The function that starts: %s."},`+
				`"to":{"type":"string","description":"The function to reach, written the same way."}`+
				`},"required":["from","to"],"additionalProperties":false}`, symbolHelp)),
			Timeout: CallPathTimeout,
			Call:    s.callPath,
		},
	}
}

func (s *Sources) queryCode(ctx context.Context, root string, args json.RawMessage) (string, error) {
	var in struct {
		Query  string `json:"query"`
		Symbol string `json:"symbol"`
		File   string `json:"file"`
		Limit  int    `json:"limit"`
	}
	if err := decode(args, &in); err != nil {
		return "", err
	}
	a, err := s.Code.Ask(ctx, root, in.Query, in.Symbol, in.File, in.Limit)
	if err != nil {
		return "", errors.New(codenav.Explain(err))
	}
	return a.String(), nil
}

func (s *Sources) callPath(ctx context.Context, root string, args json.RawMessage) (string, error) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decode(args, &in); err != nil {
		return "", err
	}
	p, err := s.Code.FindPath(ctx, root, in.From, in.To)
	if err != nil {
		return "", errors.New(codenav.Explain(err))
	}
	return p.String(), nil
}
