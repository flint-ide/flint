package codex

import (
	"fmt"
	"strings"

	"flint/internal/agentsession"
)

// buildInput turns the prompt and its attachments into UserInput items: text,
// and pictures as they are.
func buildInput(text string, atts []agentsession.Attachment) ([]any, error) {
	var items []any
	if text != "" || len(atts) == 0 {
		items = append(items, textItem(text))
	}
	for _, a := range atts {
		if a.Image != nil {
			data, err := a.Image.Base64()
			if err != nil {
				return nil, fmt.Errorf("codex: %w", err)
			}
			items = append(items, imageInput{Type: "image", URL: "data:" + a.Image.Mime + ";base64," + data})
			continue
		}
		if a.Path == "" && a.Text == "" {
			continue
		}
		items = append(items, textItem(attachmentText(a)))
	}
	return items, nil
}

func textItem(text string) textInput {
	return textInput{Type: "text", Text: text, TextElements: []any{}}
}

// attachmentText renders an attachment as "path:start-end" plus a fenced
// block, or a pointer the agent can follow itself.
func attachmentText(a agentsession.Attachment) string {
	if a.Text == "" {
		return "Relevant file: " + a.Path
	}
	header := a.Path
	if a.StartLine > 0 {
		header += fmt.Sprintf(":%d-%d", a.StartLine, max(a.EndLine, a.StartLine))
	}
	fence := fenceFor(a.Text)
	body := a.Text
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return header + "\n" + fence + "\n" + body + fence
}

// fenceFor returns a backtick fence longer than any backtick run in text.
func fenceFor(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}
