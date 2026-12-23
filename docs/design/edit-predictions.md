# Edit predictions

Status: implemented; tested against a fake server only (see [Not verified](#not-verified)).

Inline completions answer "what comes at the cursor?". Most edits are not that: after renaming a parameter you change its uses, after adding a field you change the function below. An edit prediction answers "what will you change next?" from what you changed last, and shows it as a small diff you take with Tab, as Zed and Cursor do.

## What the user sees

- After an edit and a pause, the change the model expects is drawn in the text: removed text struck through on the diff's red, new text on its green; lines that become more or fewer lines show the new ones below the old.
- Several places are shown one at a time, the nearest first (below before above). Tab takes the shown one and shows the next; each is one undo step.
- When the edit is more than a line away, the cursor's line says `⇥ to line 42`, and Tab first goes there. The same when the edit was scrolled out of view: nothing changes where you don't look.
- Esc, moving the cursor, or typing something else dismisses it. Typing exactly what it would insert keeps the rest.
- Off by default. Settings ▸ AI in the Editor ▸ Edit predictions, or "Toggle Edit Predictions".

## The model and its prompt

Next-edit models only work with the prompt they were trained on, so Flint supports one documented format and says so, instead of guessing by model name:

| Model | Format | Decision |
|---|---|---|
| Zeta 2 (Zed, open weights, 8B on Seed-Coder) | `V0211SeedCoder` in Zed's `zeta_prompt` crate, named `zeta2` in [its docs](https://zed.dev/docs/ai/edit-prediction): fill-in-the-middle tokens, recent edits as unified diffs, the lines to rewrite between merge-conflict markers | **supported** |
| Zeta 1 and 2.1 (Zed) | an instruction prompt; numbered markers inside the lines, the answer names a span | left out: one more format each for the same family |
| Sweep Next Edit 1.5B | file blocks with original, current and updated lines | left out for now; the smallest one, and the next to add if someone asks for a faster model |
| Any fill-in-the-middle or chat model | none for edits | **no fallback**: they return a completion or an essay, and Flint can't tell a bad edit from a good one beyond the checks below |

The format is described in Zed's source (GPL); Flint's code is its own, written from the description of the format, with nothing copied.

Go builds the prompt (`internal/completions/predict.go`): about 350 tokens of lines the model may rewrite, 150 around them (the sizes the format was trained with), at most 6 recent edits in 6 KB. Together with the answer (at most 1024 tokens) that fits the 4096 tokens a local server gives a model by default; Ollama cuts longer prompts silently from the front.

## Where things are

- `lib/editHistory.ts`: the recent edits, shared by all editors of the window. Edits within 8 lines of each other in one file are one entry, so typing a word is one edit and taking it back is none. It keeps finished entries as text (6, at most 2,000 characters) and the open one as two references to CodeMirror's immutable text, so nothing is copied while typing. Changes from disk (an agent's) are not the person's edits and are not recorded. It is in memory only, and is cleared when another folder is opened or predictions are turned off.
- `lib/nextEdit.ts` and `lib/lineDiff.ts`: the lines to send, and the answer as minimal edits.
- `lib/nextEditWidget.ts`: debounce, cancel, drawing, Tab. A new edit or cursor move cancels the request, which aborts the HTTP call.

An answer is dropped when it changes nothing (or only blank lines and spaces at line ends), is empty, was cut at the token limit, contains the format's markers or control characters, removes more than half of the lines it was given, or would only undo the latest edit. Lines at its end that repeat what follows are cut.

## Living with the rest of the editor

| With | What happens |
|---|---|
| Completion list, snippet fields | They keep Tab and Esc. A prediction that arrives meanwhile waits and shows when they are done. |
| Inline completions | Both can be on. The first answer is shown and the other one is dropped, so Tab always has one meaning. |
| Vim mode | Only in insert mode; Esc dismisses and leaves insert mode with one press. |
| Several cursors, a selection | Nothing is asked for. |
| Undo and redo | Don't ask for a prediction: it would often be to do it again. |

## Privacy

The rules are those of the inline completions, applied to one more thing that is sent, the recent edits:

- Nothing is sent until you turn it on. `http` only to this machine, no redirects, the API key only to the server it was stored for (one entry per server, shared with the completions when they use the same one).
- Files that hold credentials (`redact.SecretFile`) never ask for a prediction, and their edits are left out of the recent edits. So are edits of files outside the file's workspace folder.
- For a server that isn't on this machine, secrets in the surrounding lines and in the edits are redacted. The lines the model rewrites can't be: it would write the redaction into the file. If they hold a secret, or part of one, nothing is sent.
- The model sees paths relative to the workspace folder. Neither the code nor the answer is logged.
- Restricted Mode changes nothing: the server and model are your own settings, which a folder can't change, and nothing in the folder runs. What an untrusted file makes the model say is only text you see before you take it.

## Not verified

No model could be downloaded where this was written. The prompt is compared, character by character, with the documented format in a test, and the editor was driven against a fake Ollama and a fake OpenAI-compatible server. How good the predictions are, how fast an 8B model answers on a laptop, and whether 300 ms is the right pause need a try with the real model.
