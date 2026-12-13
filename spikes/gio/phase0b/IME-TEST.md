# IME test script (phase 0b, question 1)

The question: does input-method composition work with the spike's editor on real macOS, Windows and Wayland machines, and if not, what breaks? You type a short script; the program records everything, and you send back the log file and a screenshot.

The steps below are also shown in the program, one at a time, next to the editor. This file is the same text (`editor imetest -script` prints it).

## Run it

Build once (from `spikes/gio/editor`; README has the packages each OS needs):

```
go build -o editor .          # macOS, Linux
go build -o editor.exe .      # Windows (PowerShell)
```

Start it:

```
./editor imetest                    # all steps
./editor imetest -ime ja            # the steps for Japanese (ja), Chinese (zh) or Korean (ko) + the general ones
./editor imetest -log my-log.txt    # log file name (default: ime-log-<os>-<time>.txt in the current folder)
```

SPIKE_FONT overrides the font list if Japanese or Chinese characters show as empty boxes in the editor (the log always has the code points, so a missing glyph cannot hide what the input method sent). Default lists: macOS `Go Mono, Apple Color Emoji, PingFang SC, Hiragino Sans`, Windows `Go Mono, Segoe UI Emoji, Microsoft YaHei, Yu Gothic`, Linux `Go Mono, Noto Color Emoji, WenQuanYi Micro Hei`. These names are untested on macOS and Windows: if a name is wrong, say so in the report.

## The screen

- Left: the editor (a short document). Magenta frame: the caret rectangle the editor reports to the platform. Cyan frame: the composition rectangle it reports while composing. The candidate window of your input method should sit next to them.
- Right, top: the current step (DO, and what PASS looks like), buttons Prev / Next / PASS / FAIL / NOTE (keys F2 / F1 / F3 / F4 / F5; on a Mac laptop fn+F1). Clicking a button gives the focus back to the editor.
- Right, middle: live state: the composing range and text, the platform's view of the selection, the caret, and the two rectangles as numbers.
- Right, bottom: the event log (`<-` from Gio: key.Event, EditEvent, SelectionEvent, CompositionEvent, SnippetEvent; `->` commands the editor sent: SelectionCmd with caret and composition rectangle, SnippetCmd). The same lines, plus STATE and FRAME lines, go to the log file with wall-clock and millisecond timestamps.

Every step starts with a fresh document and the caret where the step says. Press PASS or FAIL after each step (it is written to the log as `MARK`), F5 to mark "see the note" and write what you saw in your report.

## Set up the input methods

**macOS** (Kotoeri and Pinyin): System Settings, Keyboard, Text Input, Input Sources, Edit, +: *Japanese* (Romaji or Kana) and *Chinese, Simplified* (Pinyin). Switch with Ctrl+Space or the globe key. In the Japanese menu make sure *Hiragana* (not Eisu) is selected. Note whether *Live Conversion* is on (it changes how Space behaves).

**Windows** (Microsoft Japanese IME, Microsoft Pinyin): Settings, Time & language, Language & region: add *Japanese* and *Chinese (Simplified)*. Switch with Win+Space. Japanese: the IME on/off key (or Alt+\`) toggles hiragana and direct input. **Run the whole Japanese and Chinese script twice**: once with *Use previous version of Microsoft IME* (Microsoft IME, Settings, General, Compatibility) off and once on. Gio uses IMM32 only, and the new IME on Windows 11 is TSF; whether IMM32 callers still get a normal composition is exactly what we want to know. Say which was which.

**Wayland** (GNOME + IBus, KDE Plasma 6 + Fcitx5, text-input-v3): install an engine (IBus: `ibus-mozc` or `ibus-anthy` for Japanese, `ibus-libpinyin` or `ibus-pinyin` for Chinese, `ibus-hangul`; Fcitx5: `fcitx5-mozc`, `fcitx5-chinese-addons`, `fcitx5-hangul`, `fcitx5-configtool`) and enable it in GNOME Settings, Keyboard, Input Sources (Super+Space to switch), or in KDE System Settings and `fcitx5-configtool`. On KDE Wayland pick *Fcitx 5* as the Virtual Keyboard (System Settings, Keyboard). Start the editor from a terminal inside the Wayland session. The log header lists `XDG_SESSION_TYPE`, `WAYLAND_DISPLAY`, `GTK_IM_MODULE`, `QT_IM_MODULE` and so on; send which desktop, which input-method framework and which engine you used. Gio does not read GTK_IM_MODULE: it talks text-input-v3 to the compositor. Optional second run on the same machine: build with `go build -tags nowayland` to go through XWayland and IBus's X11 path (known bugs from the spike: the first preedit of every composition is lost, and the key code goes wrong with ibus-hangul).

## What a pass looks like (all steps)

1. **Preedit at the caret**: while you type the romaji, the converted-but-not-committed text appears inside the document at the caret, underlined in yellow (the cyan frame wraps it).
2. **Candidate window next to the caret**: it opens right beside or below the preedit, follows the caret when you type in the middle of a line, and does not sit in a corner of the screen or at an old position.
3. **Commit inserts exactly the chosen text**: no leftover kana or romaji, no duplicates, nothing missing.
4. **No lost first character**: the first key of every composition shows up in the preedit.
5. **Cancel works** (Escape): the preedit goes away and the document is unchanged.
6. **Nothing breaks the editor**: no crash, no frozen input, no stuck underline.

If a step fails, send what you saw in words (for example "the candidate window stayed at the top-left of the screen"), and which of the six points failed. A failure that Gio could fix with a small patch (a wrong rectangle, a dropped first preedit) is very different from one it cannot (no composition events at all), so the log matters more than the verdict.

## Steps

### 1. G1: Plain typing still works

IME: any. Caret: end of line 2 (set by the program).

- Do: Input method OFF (Latin / direct). Type: abc, press Backspace, type d.
- Pass: Line 2 ends with abd. Log: EditEvent per letter, no CompositionEvent.

### 2. J1: Japanese: convert and commit

IME: ja. Caret: end of line 2 (set by the program).

- Do: Select the Japanese input method (hiragana mode).
- Do: Type nihongo. Press Space (convert), Space again (next candidate), then Enter to commit the highlighted candidate.
- Pass: While typing, the kana are underlined in yellow AT THE CARET, inside the document.
- Pass: The candidate window opens next to the caret (not at the window's corner or an old position).
- Pass: After Enter the line holds exactly the chosen text: no leftover kana, no Latin nihongo, caret after it.
- Pass: The first letter n was not lost.

### 3. J2: Japanese: commit as kana

IME: ja. Caret: end of line 2 (set by the program).

- Do: Type watashi, press Enter without converting.
- Pass: Line 2 ends with わたし, exactly.

### 4. J3: Japanese: cancel with Escape

IME: ja. Caret: end of line 2 (set by the program).

- Do: Type nihongo, then press Escape (once; if the preedit stays, once more: note how many).
- Pass: The preedit disappears and nothing from it stays in the line. The editor still takes keys.

### 5. J4: Japanese: inside a line

IME: ja. Caret: line 4, byte column 6 (set by the program).

- Do: The caret is between 'alpha ' and 'beta'. Type kanji, Space, Enter.
- Pass: The text is inserted at the caret, 'beta gamma' is untouched and after it, the caret is behind the new text.
- Pass: The candidate window is next to the caret in the middle of the line (not at the line's end).

### 6. J5: Japanese: several cursors

IME: ja. Caret: placed by you (see the steps).

- Do: Click the end of line 4, Alt+click (Option+click on macOS) the ends of lines 5 and 6: three carets.
- Do: With the input method in DIRECT mode type xyz: it must appear at all three carets.
- Do: Switch to hiragana, type nihongo, Space, Enter.
- Pass: xyz appears three times. The composition happens at ONE caret (the primary) and the committed text appears once, with no garbage anywhere; the other carets may disappear (known, by design). Note what you saw.

### 7. J6: Japanese: first letter of every composition

IME: ja. Caret: end of line 2 (set by the program).

- Do: Hiragana mode. Type ka Enter, ki Enter, ku Enter, ke Enter, ko Enter (without Space).
- Pass: Line 2 ends with かきくけこ, exactly. For each, the preedit showed up at the first letter (known X11 bug: the first preedit is dropped).

### 8. C1: Chinese: pinyin, choose a candidate

IME: zh. Caret: end of line 2 (set by the program).

- Do: Select the Pinyin input method (Chinese mode).
- Do: Type nihao, press Space (first candidate). Then type zhongwen and choose the SECOND candidate with the key 2.
- Pass: The pinyin is shown as a preedit at the caret in the document (underlined), the candidate window sits next to the caret.
- Pass: Each commit inserts exactly the chosen hanzi, nothing else; the first letter was not lost.

### 9. C2: Chinese: commit the raw letters

IME: zh. Caret: end of line 2 (set by the program).

- Do: Type zhongwen and press Enter.
- Pass: The letters zhongwen are inserted as typed (Latin), once.

### 10. C3: Chinese: cancel with Escape

IME: zh. Caret: end of line 2 (set by the program).

- Do: Type zhongwen, press Escape.
- Pass: The preedit disappears; nothing from it stays in the line.

### 11. C4: Chinese: inside a line

IME: zh. Caret: line 5, byte column 6 (set by the program).

- Do: The caret is between 'alpha ' and 'beta'. Type zhongwen, Space.
- Pass: Inserted at the caret, the rest of the line untouched and after the new text; candidate window next to the caret.

### 12. C5: Chinese: candidate pages and punctuation

IME: zh. Caret: end of line 2 (set by the program).

- Do: Type shi, press the next-page key (= or . or PageDown) and the previous-page key (- or , or PageUp), then Escape.
- Do: Then, in Chinese mode, type a comma and a full stop.
- Pass: Paging changes the candidates only: the preedit stays, no stray character reaches the line.
- Pass: The punctuation arrives as ，。 (full width) at the caret, with no stuck preedit.

### 13. K1: Korean (optional): Hangul

IME: ko. Caret: end of line 2 (set by the program).

- Do: Select a Hangul input method. Type gksrmf (2-set keyboard), then Space.
- Pass: The preedit goes ㅎ, 하, 한 at the caret; the line ends with 한글 (and a space).

### 14. X1: Backspace inside a composition

IME: any. Caret: end of line 2 (set by the program).

- Do: With an IME that composes (Japanese or Chinese): type nihongo, press Backspace three times, then Escape.
- Pass: The preedit shrinks one step per Backspace; the text before and after the caret is untouched; after Escape nothing stays.

### 15. X2: Click elsewhere while composing

IME: any. Caret: end of line 2 (set by the program).

- Do: Type nihongo (do not commit), then click in the middle of line 5.
- Pass: The composition is committed or cancelled cleanly (note which): no stuck underline, no lost or duplicated text, and typing continues at the click.

### 16. X3: Selection replaced by composed text

IME: any. Caret: line 4, byte column 6 (set by the program).

- Do: Select the word beta with the mouse (drag over it). Type kanji, Space, Enter.
- Pass: The selected word is replaced by exactly the chosen text, nothing duplicated.

### 17. X4: Switching away while composing

IME: any. Caret: end of line 2 (set by the program).

- Do: Type nihongo (do not commit), switch to another window and back.
- Pass: No crash, no stuck preedit; note whether the composition was committed, cancelled or kept.

## What to send back

For each machine and input method (for example "Windows 11, Microsoft Japanese IME, previous version off"):

1. The log file (`ime-log-*.txt`), one per run. Start the program again for another input method or setting: each run has its own file.
2. A screenshot **during** J1 (after typing `nihongo` and pressing Space, with the candidate window open), and one during C1. If the system screenshot tool hides the candidate window, take a photo of the screen: the position of the candidate window is the evidence. Also one after a failed step, if any.
3. A few lines: OS version, input method and version, engine (IBus/Fcitx5 and version), desktop, whether you pressed PASS or FAIL where, and anything the log does not show (flicker, a window in the wrong place, a beep).
