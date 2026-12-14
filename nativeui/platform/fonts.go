package platform

import (
	"os"
	"strings"
	"sync"

	giofont "gioui.org/font"
	"gioui.org/font/opentype"
	gtfont "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/fontscan"
)

// Font lookup by family name, for a theme's CSS font lists (Theme.UIFont,
// Theme.MonoFont: "JetBrains Mono", "SF Mono", Menlo, Consolas, monospace).
//
// How Gio finds fonts: text.NewShaper without text.NoSystemFonts calls
// fontscan.FontMap.UseSystemFonts(os.UserCacheDir()) (gioui.org v0.10.3
// text/gotext.go newShaperImpl), which scans the system's font folders
// once per process (go-text/typesetting v0.3.5 fontscan: fontconfig's
// folders on Linux, /System/Library/Fonts and the others on macOS,
// %windir%\Fonts and the user's on Windows) into an index cached in that
// folder, and resolves a Font.Typeface such as "JetBrains Mono, Menlo,
// monospace" (parsed like CSS, family_parser.go) per rune with fontconfig's
// substitutions. So a shaper with system fonts already finds families by
// name, lazily. Faces loads them up front instead, for what needs a face
// in hand: the editor's glyph cache needs its one monospace face
// (editor.Config.Face), and a shaper built with text.NoSystemFonts and
// text.WithCollection(Faces(…)) skips the scan's cost where fallback isn't
// wanted.
//
// Faces uses the same index (fontscan.SystemFonts with the same cache
// folder), so the scan is shared with Gio's shapers in the process.

// genericFamilies are CSS generic and system aliases: they name no font
// file, so Faces skips them (a shaper with system fonts maps the generic
// ones through fontconfig's substitutions). Which file "-apple-system" or
// "system-ui" stands for is not looked up here.
var genericFamilies = map[string]bool{
	"serif": true, "sans-serif": true, "monospace": true, "cursive": true, "fantasy": true,
	"system-ui": true, "ui-serif": true, "ui-sans-serif": true, "ui-monospace": true, "ui-rounded": true,
	"emoji": true, "math": true, "fangsong": true,
	"-apple-system": true, "blinkmacsystemfont": true,
}

var fontCache struct {
	sync.Mutex
	byFamily map[string][]giofont.FontFace // normalized family → faces
	files    map[string][]giofont.FontFace // file → its parsed collection
	fps      []fontscan.Footprint          // the system index, once read
	fpsRead  bool
}

// systemFootprints is the system font index; tests replace it.
var systemFootprints = func() ([]fontscan.Footprint, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = "" // fontscan's own default
	}
	return fontscan.SystemFonts(quietLogger{}, dir)
}

type quietLogger struct{}

func (quietLogger) Printf(string, ...any) {}

// Faces returns the faces (every style found) of each family of families
// that is installed, in the order given: what to load into a shaper with
// text.WithCollection. Generic names and families not installed are
// skipped; names may be quoted as in CSS. Faces are parsed once per process
// and shared (opentype.Face is safe for concurrent use).
func Faces(families []string) []giofont.FontFace {
	var out []giofont.FontFace
	for _, fam := range families {
		norm := normalizeFamily(fam)
		if norm == "" || genericFamilies[norm] {
			continue
		}
		fontCache.Lock()
		faces, ok := fontCache.byFamily[norm]
		fontCache.Unlock()
		if !ok {
			faces = loadFamily(footprints(), norm)
			fontCache.Lock()
			if fontCache.byFamily == nil {
				fontCache.byFamily = map[string][]giofont.FontFace{}
			}
			fontCache.byFamily[norm] = faces
			fontCache.Unlock()
		}
		out = append(out, faces...)
	}
	return out
}

// footprints is the system index, read once per process.
func footprints() []fontscan.Footprint {
	fontCache.Lock()
	defer fontCache.Unlock()
	if !fontCache.fpsRead {
		fontCache.fps, _ = systemFootprints()
		fontCache.fpsRead = true
	}
	return fontCache.fps
}

// Regular is the first upright, normal-weight face of faces (the one to
// use as the editor's or terminal's face), else the first face.
func Regular(faces []giofont.FontFace) (giofont.FontFace, bool) {
	for _, f := range faces {
		if f.Font.Style == giofont.Regular && f.Font.Weight == giofont.Normal {
			return f, true
		}
	}
	if len(faces) > 0 {
		return faces[0], true
	}
	return giofont.FontFace{}, false
}

// normalizeFamily unquotes a CSS family name and normalizes it as fontscan
// does (lower case, no spaces).
func normalizeFamily(fam string) string {
	fam = strings.TrimSpace(fam)
	if len(fam) >= 2 && (fam[0] == '"' || fam[0] == '\'') && fam[len(fam)-1] == fam[0] {
		fam = fam[1 : len(fam)-1]
	}
	fam = strings.TrimSpace(fam)
	if fam == "" {
		return ""
	}
	if genericFamilies[strings.ToLower(fam)] {
		return strings.ToLower(fam)
	}
	return gtfont.NormalizeFamily(fam)
}

// loadFamily parses the files of the footprints of family norm.
func loadFamily(fps []fontscan.Footprint, norm string) []giofont.FontFace {
	type key struct {
		file  string
		index uint16
	}
	seen := map[key]bool{}
	var out []giofont.FontFace
	for _, fp := range fps {
		if fp.Family != norm {
			continue
		}
		k := key{fp.Location.File, fp.Location.Index}
		if seen[k] {
			continue // a variable font's named instances share one face
		}
		seen[k] = true
		coll := parseFontFile(fp.Location.File)
		if int(fp.Location.Index) < len(coll) {
			out = append(out, coll[fp.Location.Index])
		}
	}
	return out
}

func parseFontFile(file string) []giofont.FontFace {
	fontCache.Lock()
	coll, ok := fontCache.files[file]
	fontCache.Unlock()
	if ok {
		return coll
	}
	src, err := os.ReadFile(file)
	if err == nil {
		coll, err = opentype.ParseCollection(src)
	}
	if err != nil {
		coll = nil
	}
	fontCache.Lock()
	if fontCache.files == nil {
		fontCache.files = map[string][]giofont.FontFace{}
	}
	fontCache.files[file] = coll
	fontCache.Unlock()
	return coll
}
