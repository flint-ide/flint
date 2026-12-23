package lsp

import (
	"encoding/json"
	"strings"
)

// registration is a capability a server added after initialize.
type registration struct {
	capability string // the name initialize would have used ("inlayHintProvider")
	options    json.RawMessage
}

// maxRegistrations bounds what a server may register.
const maxRegistrations = 500

// methodCapability names the capability behind a method a server can register
// later. Methods that are not here change nothing for Flint. A registration's
// document selector is not looked at: a server gets documents of its own
// language only, and answers with nothing for one it doesn't handle.
var methodCapability = map[string]string{
	"textDocument/codeAction":           "codeActionProvider",
	"textDocument/codeLens":             "codeLensProvider",
	"textDocument/prepareCallHierarchy": "callHierarchyProvider",
	"textDocument/definition":           "definitionProvider",
	"textDocument/documentSymbol":       "documentSymbolProvider",
	"textDocument/formatting":           "documentFormattingProvider",
	"textDocument/implementation":       "implementationProvider",
	"textDocument/inlayHint":            "inlayHintProvider",
	"textDocument/references":           "referencesProvider",
	"textDocument/rename":               "renameProvider",
	"textDocument/semanticTokens":       "semanticTokensProvider",
	"textDocument/signatureHelp":        "signatureHelpProvider",
	"textDocument/typeDefinition":       "typeDefinitionProvider",
	"workspace/executeCommand":          "executeCommandProvider",
	"workspace/symbol":                  "workspaceSymbolProvider",
}

// refreshKind is what the editor asks for again when a capability appears or
// goes away.
var refreshKind = map[string]string{
	"codeLensProvider":       KindCodeLens,
	"inlayHintProvider":      KindInlayHints,
	"semanticTokensProvider": KindSemanticTokens,
}

// register handles client/registerCapability.
func (s *server) register(params json.RawMessage) {
	var p struct {
		Registrations []struct {
			ID              string          `json:"id"`
			Method          string          `json:"method"`
			RegisterOptions json.RawMessage `json:"registerOptions"`
		} `json:"registrations"`
	}
	_ = json.Unmarshal(params, &p)
	for _, r := range p.Registrations {
		name := methodCapability[r.Method]
		if name == "" {
			continue
		}
		options := r.RegisterOptions
		if isNull(options) {
			options = json.RawMessage("true")
		}
		s.stateMu.Lock()
		if len(s.registered) < maxRegistrations {
			s.registered[r.ID] = registration{capability: name, options: options}
		}
		s.stateMu.Unlock()
		s.refresh(refreshKind[name])
	}
}

// unregister handles client/unregisterCapability.
func (s *server) unregister(params json.RawMessage) {
	var p struct {
		// The protocol's own spelling.
		Unregisterations []struct {
			ID string `json:"id"`
		} `json:"unregisterations"`
	}
	_ = json.Unmarshal(params, &p)
	for _, u := range p.Unregisterations {
		s.stateMu.Lock()
		r := s.registered[u.ID]
		delete(s.registered, u.ID)
		s.stateMu.Unlock()
		s.refresh(refreshKind[r.capability])
	}
}

func (s *server) refresh(kind string) {
	if kind != "" && s.hooks.refresh != nil {
		s.hooks.refresh(kind)
	}
}

// capability returns the server's capability by name (nil when absent): what
// it said in initialize, else what it registered since.
func (s *server) capability(name string) json.RawMessage {
	if raw := s.caps[name]; len(raw) > 0 && string(raw) != "null" && string(raw) != "false" {
		return raw
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	for _, r := range s.registered {
		if r.capability == name {
			return r.options
		}
	}
	return nil
}

// can reports whether the server announced a capability (true or options).
func (s *server) can(name string) bool { return s.capability(name) != nil }

// canSub reports whether a capability's options turn on a field (true, or
// options of its own).
func (s *server) canSub(name, field string) bool {
	var opts map[string]json.RawMessage
	if json.Unmarshal(s.capability(name), &opts) != nil {
		return false
	}
	return string(opts[field]) == "true" || strings.HasPrefix(string(opts[field]), "{")
}

// commands are the ones the server runs itself (workspace/executeCommand).
func (s *server) commands() []string {
	s.stateMu.Lock()
	options := []json.RawMessage{s.caps["executeCommandProvider"]}
	for _, r := range s.registered {
		if r.capability == "executeCommandProvider" {
			options = append(options, r.options)
		}
	}
	s.stateMu.Unlock()
	var out []string
	for _, raw := range options {
		var o struct {
			Commands []string `json:"commands"`
		}
		_ = json.Unmarshal(raw, &o)
		out = append(out, o.Commands...)
	}
	return out
}

// settingsSection finds a dotted section in settings; "" is all of them and
// an unknown one is nil, which means "use your defaults".
func settingsSection(settings map[string]any, section string) any {
	if settings == nil {
		return nil
	}
	var at any = settings
	if section == "" {
		return at
	}
	for _, name := range strings.Split(section, ".") {
		m, ok := at.(map[string]any)
		if !ok {
			return nil
		}
		if at, ok = m[name]; !ok {
			return nil
		}
	}
	return at
}
