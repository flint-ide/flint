package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"

	"flint/internal/completions"
	"flint/internal/workspace"
)

// Keychain entries of completion API keys: one per endpoint origin
// (scheme://host:port), so a key is only ever sent to the server it was
// stored for.
const (
	completionsKeyService = "flint-completions"
	maxAPIKeyLen          = 4096
	maxEditorKeyLen       = 128
)

// secretStore is the Keychain (keyringSecrets), replaced in tests.
type secretStore interface {
	Get(account string) (string, error)
	Set(account, value string) error
}

// keyringSecrets is one service of the OS keyring (Keychain, Secret
// Service); Set with "" deletes the entry.
type keyringSecrets struct{ service string }

func (k keyringSecrets) Get(account string) (string, error) {
	v, err := keyring.Get(k.service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return v, err
}

func (k keyringSecrets) Set(account, value string) error {
	if value == "" {
		err := keyring.Delete(k.service, account)
		if errors.Is(err, keyring.ErrNotFound) {
			return nil
		}
		return err
	}
	return keyring.Set(k.service, account, value)
}

// CompletionsAPI asks the configured code models for inline suggestions
// (settings: completions) and next-edit predictions (settings: predictions).
// One request of each per editor: a new one cancels the editor's previous
// request, as does cancelling the call.
type CompletionsAPI struct {
	app         *App
	client      *completions.Client
	secrets     secretStore
	latest      completions.Latest
	latestEdits completions.Latest

	keysMu sync.Mutex
	keys   map[string]string // origin → API key ("" = none), read from the Keychain once
}

func newCompletionsAPI(app *App) *CompletionsAPI {
	return &CompletionsAPI{app: app, client: completions.New(), secrets: keyringSecrets{service: completionsKeyService}}
}

// Complete returns the suggestion for the cursor of editor (an id the
// frontend picks per editor) or "" when there is none. It fails when
// completions are off.
func (c *CompletionsAPI) Complete(ctx context.Context, editor string, req completions.Request) (string, error) {
	s := c.app.currentSettings()
	if !s.Completions.Enabled {
		return "", errors.New("completions are off (Settings ▸ AI in the Editor)")
	}
	ctx, key, done, err := c.start(ctx, &c.latest, editor, s.Completions.Endpoint)
	if err != nil {
		return "", err
	}
	defer done()
	return unlessCancelled(ctx)(c.client.Complete(ctx, s.CompletionConfig(), key, req))
}

// Predict returns the lines around the cursor of editor as the model expects
// them after the user's next edit, or "" when there is no prediction. It
// fails when predictions are off.
func (c *CompletionsAPI) Predict(ctx context.Context, editor string, req completions.PredictRequest) (string, error) {
	s := c.app.currentSettings()
	if !s.Predictions.Enabled {
		return "", errors.New("edit predictions are off (Settings ▸ AI in the Editor)")
	}
	ctx, key, done, err := c.start(ctx, &c.latestEdits, editor, s.Predictions.Endpoint)
	if err != nil {
		return "", err
	}
	defer done()
	req.Root, _ = workspace.RootOf(c.app.projectRoots(), req.Path)
	return unlessCancelled(ctx)(c.client.Predict(ctx, s.PredictionConfig(), key, req))
}

// unlessCancelled drops the error of a request the user typed past: nobody
// reads it, and each one would be a line in the logs.
func unlessCancelled(ctx context.Context) func(string, error) (string, error) {
	return func(text string, err error) (string, error) {
		if ctx.Err() != nil {
			return "", nil
		}
		return text, err
	}
}

// start begins editor's request: the previous one in latest is cancelled, and
// key is the API key of the endpoint. done ends the request.
func (c *CompletionsAPI) start(parent context.Context, latest *completions.Latest, editor, endpoint string) (ctx context.Context, key string, done func(), err error) {
	if editor == "" || len(editor) > maxEditorKeyLen {
		return nil, "", nil, errors.New("invalid editor id")
	}
	ctx, end := latest.Start(parent, editor)
	stop := func() bool { return false }
	if c.app.ctx != nil {
		stop = context.AfterFunc(c.app.ctx, end) // Flint quits
	}
	done = func() { stop(); end() }
	if key, err = c.apiKey(endpoint); err != nil {
		done()
		return nil, "", nil, err
	}
	return ctx, key, done, nil
}

// apiKey is the key stored for endpoint's origin, cached after the first
// Keychain read (each read starts /usr/bin/security).
func (c *CompletionsAPI) apiKey(endpoint string) (string, error) {
	origin, err := completions.Origin(endpoint)
	if err != nil {
		return "", err
	}
	c.keysMu.Lock()
	defer c.keysMu.Unlock()
	if key, ok := c.keys[origin]; ok {
		return key, nil
	}
	key, err := c.secrets.Get(origin)
	if err != nil && completions.IsLocal(endpoint) {
		return "", nil // no keyring (a Linux session without one): a local server rarely needs a key
	}
	if err != nil {
		return "", fmt.Errorf("read the completion API key from the Keychain: %w", err)
	}
	if c.keys == nil {
		c.keys = map[string]string{}
	}
	c.keys[origin] = key
	return key, nil
}

// endpoint is the configured endpoint of what: "completions" or "predictions".
func (c *CompletionsAPI) endpoint(what string) (string, error) {
	s := c.app.currentSettings()
	switch what {
	case "completions":
		return s.Completions.Endpoint, nil
	case "predictions":
		return s.Predictions.Endpoint, nil
	}
	return "", fmt.Errorf("no endpoint for %q", what)
}

// HasAPIKey reports whether an API key is stored for the configured endpoint
// of what ("completions" or "predictions"). Both use the same key when they
// use the same server.
func (c *CompletionsAPI) HasAPIKey(what string) (bool, error) {
	endpoint, err := c.endpoint(what)
	if err != nil {
		return false, err
	}
	key, err := c.apiKey(endpoint)
	return key != "", err
}

// SetAPIKey stores the API key of the configured endpoint of what in the
// Keychain ("" removes it). It is sent only to that endpoint's origin.
func (c *CompletionsAPI) SetAPIKey(what, key string) error {
	key = strings.TrimSpace(key)
	if len(key) > maxAPIKeyLen || strings.ContainsFunc(key, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return errors.New("invalid API key")
	}
	endpoint, err := c.endpoint(what)
	if err != nil {
		return err
	}
	origin, err := completions.Origin(endpoint)
	if err != nil {
		return err
	}
	c.keysMu.Lock()
	defer c.keysMu.Unlock()
	if err := c.secrets.Set(origin, key); err != nil {
		return err
	}
	if c.keys == nil {
		c.keys = map[string]string{}
	}
	c.keys[origin] = key
	return nil
}
