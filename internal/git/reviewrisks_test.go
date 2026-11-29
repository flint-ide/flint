package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestReviewRisks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		config  [][2]string // key, value in the repository's config
		include [][2]string // the same, in a file the config includes
		want    ReviewRisk
	}{
		{name: "none", config: [][2]string{{"diff.algorithm", "histogram"}, {"core.fsmonitor", "false"}}},
		{name: "textconv", config: [][2]string{{"diff.img.textconv", "exiftool"}}, want: ReviewRisk{Program: "diff.img.textconv"}},
		{name: "external diff", config: [][2]string{{"diff.external", "difft"}}, want: ReviewRisk{Program: "diff.external"}},
		{name: "diff driver command", config: [][2]string{{"diff.x.command", "x"}}, want: ReviewRisk{Program: "diff.x.command"}},
		{name: "textconv through an include", include: [][2]string{{"diff.pdf.textconv", "pdftotext"}}, want: ReviewRisk{Program: "diff.pdf.textconv"}},
		{name: "show signature", config: [][2]string{{"log.showSignature", "true"}}, want: ReviewRisk{ShowSignature: true}},
		{name: "show signature off", config: [][2]string{{"log.showSignature", "false"}}},
		{name: "fsmonitor hook", config: [][2]string{{"core.fsmonitor", ".git/hooks/query-watchman"}}, want: ReviewRisk{FSMonitor: true}},
		{name: "fsmonitor daemon", config: [][2]string{{"core.fsmonitor", "true"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GIT_EXTERNAL_DIFF", "")
			dir := filepath.Join(t.TempDir(), "repo")
			initRepo(t, dir)
			for _, kv := range tc.config {
				mustGit(t, dir, "config", kv[0], kv[1])
			}
			if len(tc.include) > 0 {
				inc := filepath.Join(t.TempDir(), "extra.gitconfig")
				if err := os.WriteFile(inc, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				for _, kv := range tc.include {
					mustGit(t, dir, "config", "--file", inc, kv[0], kv[1])
				}
				mustGit(t, dir, "config", "include.path", inc)
			}
			got, err := ReviewRisks(context.Background(), dir)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("ReviewRisks = %+v, want %+v", got, tc.want)
			}
		})
	}
	t.Run("GIT_EXTERNAL_DIFF", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "repo")
		initRepo(t, dir)
		t.Setenv("GIT_EXTERNAL_DIFF", "difft")
		got, err := ReviewRisks(context.Background(), dir)
		if err != nil || got.Program != "GIT_EXTERNAL_DIFF" {
			t.Errorf("ReviewRisks = %+v, %v", got, err)
		}
	})
}
