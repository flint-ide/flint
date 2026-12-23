package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/chatimage"
	"flint/internal/cli"
)

// seeingDriver is a chatDriver whose engine takes pictures unless refuses is set.
type seeingDriver struct {
	*chatDriver
	refuses string

	seen sync.Mutex
	got  [][]as.Attachment
}

func (d *seeingDriver) RefusesImages(context.Context, string) string { return d.refuses }

func (d *seeingDriver) Prompt(ctx context.Context, id, text string, atts []as.Attachment) (string, error) {
	d.seen.Lock()
	d.got = append(d.got, atts)
	d.seen.Unlock()
	return d.chatDriver.Prompt(ctx, id, text, atts)
}

func (d *seeingDriver) attachments() []as.Attachment {
	d.seen.Lock()
	defer d.seen.Unlock()
	if len(d.got) == 0 {
		return nil
	}
	return d.got[len(d.got)-1]
}

func newSeeingApp(t *testing.T) (*chatApp, *seeingDriver, string) {
	t.Helper()
	c := newChatApp(t)
	c.chatImages = chatimage.New(filepath.Join(c.configDir, "chat-images"))
	d := &seeingDriver{chatDriver: c.driver}
	c.agentMgr.Register("seeing", d)
	info, err := c.openChat(context.Background(), ChatRequest{Agent: "seeing", Cwd: "/x"})
	if err != nil {
		t.Fatal(err)
	}
	return c, d, info.ID
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 6, 3))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestAMessageTakesItsImagesFromTheStore(t *testing.T) {
	c, d, id := newSeeingApp(t)
	api := &AgentChatAPI{app: c.App}
	data := testPNG(t)
	img, err := api.AddImage("tab-1", data)
	if err != nil {
		t.Fatal(err)
	}
	if err := api.Prompt(id, "look", []as.Attachment{{Path: "a.png", Image: &img}, {Path: "/x/b.go"}}); err != nil {
		t.Fatal(err)
	}
	d.waitPrompts(t, id, 1)
	got := d.attachments()
	if len(got) != 2 || got[0].Image == nil || !bytes.Equal(got[0].Image.Data, data) || got[0].Image.Mime != "image/png" || got[1].Image != nil {
		t.Fatalf("the engine got %+v", got)
	}
}

func TestAMessageIsNotSentWithoutItsImage(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(t *testing.T, c *chatApp, d *seeingDriver, img *as.Image) []as.Attachment
		want  string
	}{
		"the engine takes none": {func(_ *testing.T, _ *chatApp, d *seeingDriver, img *as.Image) []as.Attachment {
			d.refuses = "Fake takes no images"
			return []as.Attachment{{Path: "a.png", Image: img}}
		}, "Fake takes no images: the message was not sent"},
		"it is not kept any more": {func(t *testing.T, c *chatApp, _ *seeingDriver, img *as.Image) []as.Attachment {
			if err := (&AgentChatAPI{app: c.App}).ForgetImages([]string{"tab-1"}); err != nil {
				t.Fatal(err)
			}
			return []as.Attachment{{Path: "a.png", Image: img}}
		}, "a.png: the image is no longer kept"},
		"too many": {func(_ *testing.T, _ *chatApp, _ *seeingDriver, img *as.Image) []as.Attachment {
			out := make([]as.Attachment, maxChatImages+1)
			for i := range out {
				out[i] = as.Attachment{Path: "a.png", Image: img}
			}
			return out
		}, "at most 10 images"},
		"a path for a reference": {func(*testing.T, *chatApp, *seeingDriver, *as.Image) []as.Attachment {
			return []as.Attachment{{Path: "a.png", Image: &as.Image{ID: "../settings.json"}}}
		}, "no longer kept"},
	} {
		t.Run(name, func(t *testing.T) {
			c, d, id := newSeeingApp(t)
			api := &AgentChatAPI{app: c.App}
			img, err := api.AddImage("tab-1", testPNG(t))
			if err != nil {
				t.Fatal(err)
			}
			err = api.Prompt(id, "look", tc.setup(t, c, d, &img))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Prompt = %v, want %q", err, tc.want)
			}
			if n := len(c.driver.got(id)); n != 0 {
				t.Errorf("the engine was prompted %d time(s)", n)
			}
		})
	}
}

// A chat opened as a copy of another has pictures of its own: closing the
// first takes nothing from it.
func TestACopiedChatKeepsItsImages(t *testing.T) {
	c, _, id := newSeeingApp(t)
	api := &AgentChatAPI{app: c.App}
	img, err := api.AddImage("tab-1", testPNG(t))
	if err != nil {
		t.Fatal(err)
	}
	copies, err := api.CopyImages(id, []string{img.ID, "../settings.json"})
	if err != nil || len(copies) != 1 || copies[img.ID] == "" {
		t.Fatalf("CopyImages = %v, %v", copies, err)
	}
	if err := api.ForgetImages([]string{"tab-1"}); err != nil {
		t.Fatal(err)
	}
	img.ID = copies[img.ID]
	if err := api.Prompt(id, "look", []as.Attachment{{Path: "a.png", Image: &img}}); err != nil {
		t.Errorf("the copy's picture went with the first chat: %v", err)
	}
}

func TestRefusesImagesBeforeSending(t *testing.T) {
	c, d, id := newSeeingApp(t)
	api := &AgentChatAPI{app: c.App}
	if why := api.RefusesImages(id); why != "" {
		t.Errorf("refused: %s", why)
	}
	d.refuses = "Fake takes no images"
	if why := api.RefusesImages(id); why != d.refuses {
		t.Errorf("RefusesImages = %q", why)
	}
	// A driver that never heard of pictures takes none.
	info, err := c.openChat(context.Background(), ChatRequest{Agent: "fake", Cwd: "/x"})
	if err != nil {
		t.Fatal(err)
	}
	if why := api.RefusesImages(info.ID); why != "fake takes no images" {
		t.Errorf("RefusesImages = %q", why)
	}
	if why := api.RefusesImages("not connected"); why != "" {
		t.Errorf("a chat that is not connected yet: %q", why)
	}
}

func TestToolImagesLeaveOnlyTheirReference(t *testing.T) {
	c, _, id := newSeeingApp(t)
	good, bad := as.Image{Data: testPNG(t)}, as.Image{Data: []byte("<svg/>")}
	in := as.Event{SessionID: id, Kind: as.KindToolCallUpdate, ToolCall: &as.ToolCall{ID: "t", Images: []as.Image{bad, good}}}
	out := c.keepToolImages(in)
	if len(in.ToolCall.Images) != 2 {
		t.Error("the caller's event was changed")
	}
	if headlessBuild {
		if len(out.ToolCall.Images) != 0 {
			t.Errorf("a headless Flint kept %+v", out.ToolCall.Images)
		}
		return
	}
	if len(out.ToolCall.Images) != 1 || out.ToolCall.Images[0].Data != nil || out.ToolCall.Images[0].Width != 6 {
		t.Fatalf("images = %+v", out.ToolCall.Images)
	}
	if _, _, err := c.chatImages.Read(out.ToolCall.Images[0].ID); err != nil {
		t.Error(err)
	}
}

func TestCLIChatSendImage(t *testing.T) {
	c, d, id := newSeeingApp(t)
	c.transcript.Store(newTranscripts(nil))
	reg, err := cli.NewRegistry((&AgentChatAPI{app: c.App}).viewCommands())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shot.png"), testPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fake.png"), []byte("<svg/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	send := func(name string) cli.Response {
		// A message is refused while the turn before is still ending.
		for deadline := time.Now().Add(3 * time.Second); c.agentMgr.Busy(id) && time.Now().Before(deadline); {
			time.Sleep(time.Millisecond)
		}
		return cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "send", id, "--text", "look", "--image", name}, Cwd: dir},
			cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1, Program: "zsh"} }})
	}
	if resp := send("shot.png"); resp.Exit != 0 {
		t.Fatalf("send = %+v", resp)
	}
	d.waitPrompts(t, id, 1)
	if got := d.attachments(); len(got) != 1 || got[0].Path != "shot.png" || len(got[0].Image.Data) == 0 {
		t.Fatalf("the engine got %+v", got)
	}
	if msgs := c.userMessages(); len(msgs) != 1 || len(msgs[0].Attachments) != 1 || msgs[0].Attachments[0].Image != nil {
		t.Errorf("announced %+v", msgs)
	}
	d.refuses = "Seeing takes no images"
	for name, want := range map[string]string{"fake.png": chatimage.ErrFormat.Error(), "none.png": "none.png", ".": "", "shot.png": d.refuses} {
		if resp := send(name); resp.Exit == 0 || !strings.Contains(resp.Stderr, want) {
			t.Errorf("%s: %+v, want %q", name, resp, want)
		}
	}
	if n := len(c.driver.got(id)); n != 1 || len(c.userMessages()) != 1 {
		t.Errorf("a refused message reached the agent or the transcript (%d prompts)", n)
	}
	if _, err := imageFile(filepath.Join(dir, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
}
