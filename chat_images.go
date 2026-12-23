package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/chatimage"
	"flint/internal/osfile"
)

// Pictures in agent chats (docs/design/chat-images.md): the window hands the
// bytes over once (AddImage) and names the picture by its reference from then
// on; promptChat reads it back for the engine.

const (
	// maxChatImages bounds the pictures of one message, and of one tool call.
	maxChatImages = 10
	// imageCheckTimeout bounds asking an engine whether it takes pictures.
	imageCheckTimeout = 10 * time.Second
)

// imageTaker is what a session manager offers to ask an engine about
// pictures (agentsession.Manager.RefusesImages).
type imageTaker interface {
	RefusesImages(ctx context.Context, sessionID string) string
}

// refusesImages says why the chat's engine takes no pictures, "" when it does.
func (a *App) refusesImages(sessionID string) string {
	t, ok := a.agents.(imageTaker)
	if !ok {
		return "this chat takes no images"
	}
	ctx, cancel := context.WithTimeout(a.ctx, imageCheckTimeout)
	defer cancel()
	return t.RefusesImages(ctx, sessionID)
}

// RefusesImages says why the chat's agent takes no pictures, for the message
// box to say before anything is sent; "" when it takes them. A chat that is
// not connected yet (restored after a restart) is asked when it is.
func (c *AgentChatAPI) RefusesImages(sessionID string) string {
	if _, open := c.app.agentMgr.Live()[sessionID]; !open {
		return ""
	}
	return c.app.refusesImages(sessionID)
}

// AddImage keeps a picture the user attaches in chat (the id the window
// knows it by) and returns its reference. The content decides what it is; its
// metadata is taken out.
func (c *AgentChatAPI) AddImage(chat string, data []byte) (as.Image, error) {
	return c.app.chatImages.Add(chat, data)
}

// CopyImages keeps pictures of other chats for chat too, which was opened as a
// copy of one, and returns the new reference by the old. One that is no
// longer kept is left out.
func (c *AgentChatAPI) CopyImages(chat string, ids []string) (map[string]string, error) {
	copies := map[string]string{}
	for _, id := range ids {
		own, err := c.app.chatImages.Copy(id, chat)
		if errors.Is(err, chatimage.ErrGone) {
			continue
		}
		if err != nil {
			return copies, err
		}
		copies[id] = own
	}
	return copies, nil
}

// RemoveImage deletes a picture that was taken out of a message before it was sent.
func (c *AgentChatAPI) RemoveImage(id string) error { return c.app.chatImages.Remove(id) }

// ForgetImages deletes the pictures of chats whose tab was closed.
func (c *AgentChatAPI) ForgetImages(chats []string) error {
	var errs []error
	for _, chat := range chats {
		errs = append(errs, c.app.chatImages.Forget(chat))
	}
	return errors.Join(errs...)
}

// withImages returns attachments with the data of their pictures, for the
// engine of chat id. A picture that cannot be sent is an error: a message
// never goes out without one it was written about.
func (a *App) withImages(id string, attachments []as.Attachment) ([]as.Attachment, error) {
	n := 0
	for _, at := range attachments {
		if at.Image != nil {
			n++
		}
	}
	if n == 0 {
		return attachments, nil
	}
	if n > maxChatImages {
		return nil, fmt.Errorf("a message takes at most %d images", maxChatImages)
	}
	if why := a.refusesImages(id); why != "" {
		return nil, fmt.Errorf("%s: the message was not sent", why)
	}
	out := slices.Clone(attachments)
	for i, at := range out {
		if at.Image == nil || len(at.Image.Data) > 0 {
			continue
		}
		img := *at.Image
		var err error
		if img.Data, img.Mime, err = a.chatImages.Read(img.ID); err != nil {
			return nil, fmt.Errorf("%s: %w; the message was not sent", at.Path, err)
		}
		out[i].Image = &img
	}
	return out, nil
}

// keepToolImages stores the pictures a tool returned and leaves their
// references in the event: what goes on to the window, the transcripts and
// the features never holds the bytes. A headless Flint has nothing to show
// them in and keeps none.
func (a *App) keepToolImages(e as.Event) as.Event {
	if e.ToolCall == nil || len(e.ToolCall.Images) == 0 {
		return e
	}
	call := *e.ToolCall
	call.Images = nil
	if !headlessBuild {
		for _, img := range e.ToolCall.Images[:min(len(e.ToolCall.Images), maxChatImages)] {
			kept, err := a.chatImages.Add(e.SessionID, img.Data)
			if err != nil {
				a.logf("an image of a tool is not shown: %v", err) // its output still says [image]
				continue
			}
			call.Images = append(call.Images, kept)
		}
	}
	e.ToolCall = &call
	return e
}

// imageFile reads the picture a person named on the command line.
func imageFile(path string) (*as.Image, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	f, err := osfile.OpenRegular(real)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, chatimage.MaxBytes+1))
	if err != nil {
		return nil, err
	}
	clean, info, err := chatimage.Clean(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &as.Image{Width: info.Width, Height: info.Height, Mime: info.Mime(), Data: clean}, nil
}
