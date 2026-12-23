# Images in agent chats

Status: implemented. The other agent front ends take a pasted screenshot; Flint's chat took only files and code. "The button is cut off, see here" is most of what there is to say about a user interface.

## What the user sees

[site/guides/ai-agents.md, "Images"](../../site/guides/ai-agents.md#images) is the reference. In short: paste, drop or pick a PNG, JPEG, GIF or WebP; it is small above the message box with a remove button, goes with the message, and stays in the transcript, large on a click, also after a restart. Whatever is lost on the way (a scaled picture, an agent that takes none) is said in one muted line under the thumbnails.

## The engines get the bytes

Each protocol can carry a picture by value, and that is the only form Flint uses:

| Engine | What is sent | Whether it takes images |
|---|---|---|
| Claude Code (stream-json) | an `image` block with a `base64` source in the user message | always |
| Codex (app-server) | an `image` input item with a `data:` URL | `model/list`, `inputModalities` of the thread's model; asked with the first picture, once per session |
| ACP | an `image` content block | `promptCapabilities.image` of the handshake |

Codex also has `localImage`, which names a file, and an agent could be told a path to read. Both would need the file to be readable by the agent: a hole in the [agent sandbox](agent-sandbox.md), which denies Flint's folder, and a path that does not exist in a [dev container](dev-containers.md). By value, neither changes.

**A picture is never dropped silently.** Codex leaves pictures out for a model that reads only text, and tells nobody. So `Manager.RefusesImages` asks the driver (`agentsession.ImageTaker`; a driver without it takes none), and `promptChat` refuses the whole message with the reason. The page asks the same question when a picture is attached, so the usual case is told before anything is written. A chat restored after a restart has no agent to ask: sending a picture reconnects it first, and a refusal leaves the message in the box. A Codex model that is not in the list, or is listed without its modalities, gets the picture. A driver that is handed a picture without its bytes returns an error.

## The bytes are kept once, everything else has a reference

`internal/chatimage` owns `<config dir>/chat-images/<hash of the chat id>/<hash of the picture>.<ext>` (folders `0700`, files `0600`). The page hands the bytes over once, when a picture is attached (`AgentChatAPI.AddImage`), and gets `{id, width, height}` back. Messages, `agent:event`, the saved session and the reducer carry that; `promptChat` reads the bytes back for the engine. `Image.Data` is `json:"-"`, so they cannot leak into an event by accident.

- **Checked by content.** `Clean` tells the format from the first bytes and decodes what the standard library can. The name decides nothing. SVG is refused: it is a document with scripts.
- **Metadata out.** The containers are rewritten without EXIF, XMP, comments, color profiles and whatever follows the picture's end; the pixels stay byte for byte. Chunks are kept by an allowlist, so an unknown one goes. A JPEG whose EXIF turns it is turned and encoded again, since nobody could know afterwards. A picture in a wide color profile loses the profile and may look slightly paler.
- **Bounds.** 3.75 MB (5 MB as base64), 8000 px a side, 25 megapixels and 10 per message in Go. The page scales to 2000 px a side first: the models do so themselves above about that, and refuse larger ones in a conversation with many.
- **Cleaned up.** Closing the tab deletes the chat's folder (under its local id and its agent's, which differ after a restart that could not resume). Removing a picture before sending deletes it unless the transcript shows the same one. The whole store holds 500 MiB; past it the oldest files go and the chat shows an empty box of the same size.
- **Served to the window only.** A middleware of the asset server answers `GET /chat-image/<reference>`: the reference must match one pattern, the type is the checked one, with `nosniff`, `no-store` and a policy that loads nothing. The page's content security policy is unchanged (`'self'`).

## Long chats stay fast

The box of a picture is computed from its size before it loads (96 px high, 48 to 220 px wide), so nothing moves when it arrives and the transcript's following is not disturbed. Pictures load when they scroll into view, are decoded off the main thread, and their component is memoised on the reference. The transcript also stays at its end when the message box grows.

## Images from tools

Drivers hand over the pictures of a tool result (a screenshot tool, an image file the agent read) as `ToolCall.Images`; `agentEvent` stores them before anybody sees the event and leaves the references. They show in the call's details. Only pictures given by value: an address in a tool result is never loaded. One that `Clean` refuses is left out and logged, and the output still says `[image]`. A headless Flint keeps none.

## Dropping

Wails gives the paths of a drop to Go, with the element it landed on. The message box is a target of its own (`data-chat-drop`), and `files:dropped` says which chat it was: images are attached, everything else opens as anywhere in the window.

## The command line

`flint chat send <chat> --text … --image <path>` checks and cleans the file as above, without scaling it. It is not stored; a transcript shows its name.

## Left out

- **Remote workspaces.** Their chats go through the machine's `flint` command with an allowlist of flags, and a message is at most 1 MiB. The composer there says so when an image is pasted. It needs a way to hand a file over, which file saves over the connection could become.
- **Images in the message of a workflow or an agent task.** The first message there is text from a dialog or a file.
- **Redaction.** Flint does not look at what a picture shows; the guide says so.
- **PDF and audio.** Some engines take them; nothing here depends on the kind being an image except `Clean`.
