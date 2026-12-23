//go:build darwin || linux

package workflows

import (
	"bytes"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"
)

// An image is served for an <img>, from the copy as the step left it.
func TestArtifactImage(t *testing.T) {
	f := newCLIFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "shots.md"), "## Shoot\nartifacts: a.png, b.svg, c.png\n\nx\n\n## Look\ntype: gate\n")
	v := f.start("shots")
	wt := f.worktree(v.ID)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(wt, "a.png"), picture.String())
	writeFile(t, filepath.Join(wt, "b.svg"), "<svg onload='x()'/>")
	writeFile(t, filepath.Join(wt, "c.png"), "no picture")
	f.finishFirst(v.ID, "RESULT: DONE")
	f.waitFor(v.ID, "the gate", atGate)
	for path, mime := range map[string]string{"a.png": "image/png", "b.svg": "image/svg+xml"} {
		if img, err := f.api.ArtifactImage(v.ID, "shoot", path); err != nil || !strings.HasPrefix(img.DataURL, "data:"+mime+";base64,") {
			t.Errorf("%s: %+v, %v", path, img, err)
		}
	}
	for _, path := range []string{"c.png", "d.png", "../a.png"} {
		if img, err := f.api.ArtifactImage(v.ID, "shoot", path); err == nil {
			t.Errorf("%s: %+v", path, img)
		}
	}
	copied := keptPath(f.e.artifactsRoot(), v.ID, "shoot", 0)
	if _, errs, code := f.flint("", "run", "artifact", v.ID, "--step", "shoot", "--path", "a.png"); code == 0 || !strings.Contains(errs, "Flint's copy: "+copied) {
		t.Errorf("run artifact: %d, %q", code, errs)
	}
	writeFile(t, copied, "another picture")
	if _, err := f.api.ArtifactImage(v.ID, "shoot", "a.png"); err == nil || !strings.Contains(err.Error(), "it is not what the step left") {
		t.Errorf("a changed copy: %v", err)
	}
}
