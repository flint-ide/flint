package main

import (
	"strings"
	"testing"
)

func TestRedactContext(t *testing.T) {
	c := &AgentChatAPI{app: &App{}}
	for _, tc := range []struct {
		name string
		in   ChatContext
		want ChatContext
	}{
		{
			name: "prompt and snippet texts redacted, paths kept",
			in: ChatContext{
				Prompt:      "Fix it: DB_PASSWORD=hunter2",
				Attachments: []ChatContextSnippet{{Path: "/p/main.go", Text: `key := "ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"`}},
			},
			want: ChatContext{
				Prompt:      "Fix it: DB_PASSWORD=[redacted]",
				Attachments: []ChatContextSnippet{{Path: "/p/main.go", Text: `key := "[github token]"`}},
			},
		},
		{
			name: "secret file snippet emptied",
			in:   ChatContext{Prompt: "see", Attachments: []ChatContextSnippet{{Path: "/p/.env", Text: "API_KEY=abc"}, {Path: "/p/a.go"}}},
			want: ChatContext{Prompt: "see", Attachments: []ChatContextSnippet{{Path: "/p/.env"}, {Path: "/p/a.go"}}},
		},
		{
			name: "no attachments",
			in:   ChatContext{Prompt: "plain"},
			want: ChatContext{Prompt: "plain", Attachments: []ChatContextSnippet{}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := c.RedactContext(tc.in)
			if got.Prompt != tc.want.Prompt || len(got.Attachments) != len(tc.want.Attachments) {
				t.Fatalf("RedactContext = %+v, want %+v", got, tc.want)
			}
			for i := range got.Attachments {
				if got.Attachments[i] != tc.want.Attachments[i] {
					t.Errorf("attachment %d = %+v, want %+v", i, got.Attachments[i], tc.want.Attachments[i])
				}
			}
			if strings.Contains(got.Prompt, "hunter2") {
				t.Errorf("leak: %q", got.Prompt)
			}
		})
	}
}
