package extensions

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"flint/internal/extensions/host"
	"flint/internal/extensions/index"
	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sources"
	fext "flint/internal/features/extensions"
	"flint/nativeui/shell"
)

// The pure part of the area: ports of features/extensions/model.ts,
// catalogModel.ts, indexModel.ts, sourcesModel.ts, settings.ts and
// schema.ts, on Go's own types and checks.

// isTabView: the declarative views a tab view may be (model.ts isTabView,
// Go: manifest.TabViewKinds).
func isTabView(view string) bool { return slices.Contains(manifest.TabViewKinds, view) }

// contributes: whether the extension's contributions are shown at all.
func contributes(i host.Info) bool { return i.Enabled && i.State != "invalid" }

// contributionKey changes when what the extension contributes changes (its
// status texts don't count).
func contributionKey(i host.Info) string {
	if !contributes(i) {
		return ""
	}
	type st struct {
		ID    string
		Order int
	}
	type ds struct {
		ID, Title string
		Default   bool
	}
	items := make([]st, len(i.StatusItems))
	for k, s := range i.StatusItems {
		items[k] = st{s.ID, s.Order}
	}
	sets := make([]ds, len(i.DecorationSets))
	for k, s := range i.DecorationSets {
		sets[k] = ds{s.ID, s.Title, s.Default}
	}
	b, _ := json.Marshal([]any{i.Name, i.Version, i.Commands, i.Panels, items, i.Settings, i.TabViews, sets})
	return string(b)
}

// shortcutConflict says why an extension's default shortcut can't be used
// ("" when it can): it doesn't parse, or another command shows it already
// (model.ts shortcutConflict, commands.ts keyConflicts).
func shortcutConflict(cmds *shell.Commands, keys, id string) string {
	want, err := shell.ParseKeys(keys, cmds.Mac())
	if err != nil {
		return "is not a shortcut Flint understands"
	}
	for _, c := range cmds.List() {
		if c.ID == id {
			continue
		}
		k := cmds.ShownKeys(c)
		if k == "" {
			continue
		}
		if have, err := shell.ParseKeys(k, cmds.Mac()); err == nil && have == want {
			return "is already " + c.Title
		}
	}
	return ""
}

// ---- catalog rows (catalogModel.ts) ----

// rowState is how a catalog, index or source entry relates to what is
// installed.
type rowState string

const (
	Available rowState = "available" // not installed
	Installed rowState = "installed" // the same version
	Update    rowState = "update"    // the catalog's is newer
	Newer     rowState = "newer"     // a newer version is installed
	Broken    rowState = "broken"    // can't be installed
)

// sentence makes a message from Go a sentence: capital first letter, final
// period.
func sentence(message string) string {
	s := strings.TrimSpace(message)
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	s = string(unicode.ToUpper(r)) + s[n:]
	if strings.ContainsAny(s[len(s)-1:], ".!?:") || strings.HasSuffix(s, "…") || strings.Contains(s, "\n") {
		return s
	}
	return s + "."
}

var versionCut = regexp.MustCompile(`[-+]`)

// compareVersions compares dotted versions numerically ("1.10.0" > "1.9");
// a pre-release or build suffix is ignored.
func compareVersions(a, b string) int {
	parts := func(v string) []int {
		v = versionCut.Split(strings.TrimPrefix(v, "v"), 2)[0]
		var out []int
		for _, p := range strings.Split(v, ".") {
			n, _ := strconv.Atoi(leadingDigits(p))
			out = append(out, n)
		}
		return out
	}
	x, y := parts(a), parts(b)
	for i := range max(len(x), len(y)) {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			if p > q {
				return 1
			}
			return -1
		}
	}
	return 0
}

// leadingDigits is what parseInt reads of p.
func leadingDigits(p string) string {
	i := 0
	for i < len(p) && p[i] >= '0' && p[i] <= '9' {
		i++
	}
	return p[:i]
}

// rowStatus is an entry's status against the installed versions.
func rowStatus(id, version, errText string, installed map[string]string) (rowState, string) {
	have, ok := installed[id]
	switch {
	case errText != "":
		return Broken, have
	case !ok:
		return Available, ""
	}
	switch compareVersions(version, have) {
	case 1:
		return Update, have
	case -1:
		return Newer, have
	}
	return Installed, have
}

func versions(list []host.Info) map[string]string {
	out := make(map[string]string, len(list))
	for _, i := range list {
		out[i.ID] = i.Version
	}
	return out
}

// statusLabel is what a catalog or index card's badge says.
func statusLabel(s rowState, installedVersion string, index bool) string {
	switch s {
	case Available:
		return "Not installed"
	case Installed:
		return "Installed"
	case Update:
		return "Update available (installed " + installedVersion + ")"
	case Newer:
		return "Newer version installed (installed " + installedVersion + ")"
	}
	if index {
		return "Can’t be installed here"
	}
	return "Can’t be installed"
}

// ---- the signed index (indexModel.ts) ----

// availableUpdates: the installed extensions the index has a newer,
// installable version of, id → that version.
func availableUpdates(entries []fext.IndexEntry, installed []host.Info) map[string]string {
	byID := map[string]fext.IndexEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	out := map[string]string{}
	for _, have := range installed {
		e, ok := byID[have.ID]
		if ok && e.Error == "" && have.Version != "" && compareVersions(e.Version, have.Version) > 0 {
			out[have.ID] = e.Version
		}
	}
	return out
}

// kindLabel is the index entry's kind in words.
func kindLabel(kind string) string {
	switch kind {
	case "program":
		return "Program"
	case "themes":
		return "Color themes"
	case "languages":
		return "Languages"
	}
	return "Data only"
}

// formatSize is a download size: "812 B", "14 KB", "3.2 MB".
func formatSize(n int64) string {
	switch {
	case n <= 0:
		return ""
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%d KB", int64(math.Round(float64(n)/1024)))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
}

// updatesSummary is the toast of "Check for Extension Updates".
func updatesSummary(updates map[string]string, name func(id string) string) string {
	if len(updates) == 0 {
		return "Every installed extension is up to date with the extension index."
	}
	ids := slices.Sorted(maps.Keys(updates))
	list := make([]string, len(ids))
	for i, id := range ids {
		list[i] = name(id) + " " + updates[id]
	}
	lead := "Updates are"
	if len(updates) == 1 {
		lead = "An update is"
	}
	return lead + " available in Settings ▸ Extensions: " + strings.Join(list, ", ") + "."
}

// when is a time for the cards ("" for none).
func when(t time.Time) string {
	if t.IsZero() || t.Year() < 2000 {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04")
}

// ---- sources (sourcesModel.ts) ----

// sourceRowLabel is what a source entry's badge says.
func sourceRowLabel(e fext.SourceEntry, s rowState, have string) string {
	if e.Refused != "" {
		return "Refused"
	}
	switch s {
	case Update:
		return "Update available (installed " + have + ")"
	case Newer:
		return "Newer version installed (" + have + ")"
	case Broken:
		return "Can’t be installed here"
	}
	return statusLabel(s, have, true)
}

func trustLabel(trusted bool) string {
	if trusted {
		return "Trusted"
	}
	return "Not trusted yet"
}

// sourceForm is the form that adds a source.
type sourceForm struct {
	index                    bool
	address, publicKey, name string
}

// sourceFromForm is the source the form describes, or the message to show
// under it. Go's Source.Check is the rule; settings decide again on save.
func sourceFromForm(f sourceForm, current []sources.Source) (sources.Source, string) {
	address, name := strings.TrimSpace(f.address), strings.TrimSpace(f.name)
	var src sources.Source
	if f.index {
		src = sources.Source{Index: address, PublicKey: strings.TrimSpace(f.publicKey), Name: name}
	} else {
		src = sources.Source{Repo: strings.TrimSuffix(address, ".git"), Name: name}
	}
	switch {
	case address == "" && f.index:
		return src, "Enter the address of the index."
	case address == "":
		return src, "Enter a GitHub repository, owner/repo."
	}
	if err := src.Check(); err != nil {
		return src, sentence(err.Error())
	}
	if len(current) >= sources.MaxSources {
		return src, fmt.Sprintf("At most %d sources.", sources.MaxSources)
	}
	for _, c := range current {
		if c.ID() == src.ID() {
			return src, "This source is already in the list."
		}
	}
	return src, ""
}

// ---- the "extensions" settings (settings.ts) ----

func enabledIn(s fext.Settings, id string) bool { on, ok := s.Enabled[id]; return !ok || on }

func toolsOffered(s fext.Settings, id string) bool { on, ok := s.AgentTools[id]; return !ok || on }

func setEnabled(s fext.Settings, set string, byDefault bool) bool {
	if on, ok := s.Decorations[set]; ok {
		return on
	}
	return byDefault
}

// withFlag sets a flag of a map; true (the default) removes the entry.
func withFlag(m map[string]bool, id string, on bool) map[string]bool {
	out := maps.Clone(m)
	if out == nil {
		out = map[string]bool{}
	}
	if on {
		delete(out, id)
	} else {
		out[id] = false
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// withDecorationSet: the manifest's default removes the entry.
func withDecorationSet(m map[string]bool, set string, on, byDefault bool) map[string]bool {
	out := maps.Clone(m)
	if out == nil {
		out = map[string]bool{}
	}
	if on == byDefault {
		delete(out, set)
	} else {
		out[set] = on
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// withValue replaces one of an extension's settings in its stored object.
func withValue(s fext.Settings, id, key string, value any) (fext.Settings, error) {
	obj := map[string]any{}
	if raw := s.Values[id]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &obj)
		if obj == nil {
			obj = map[string]any{}
		}
	}
	obj[key] = value
	raw, err := json.Marshal(obj)
	if err != nil {
		return s, err
	}
	s.Values = maps.Clone(s.Values)
	if s.Values == nil {
		s.Values = map[string]json.RawMessage{}
	}
	s.Values[id] = raw
	return s, nil
}

// validIndexURL: "" (the default) or an address Go accepts.
func validIndexURL(v string) bool { return v == "" || index.CheckURL(v) == nil }

// validIndexKey: "" (Flint's key) or a base64 Ed25519 key.
func validIndexKey(v string) bool {
	if v == "" {
		return true
	}
	_, err := index.ParsePublicKey(v)
	return err == nil
}

// ---- schema (schema.ts; the rules are Go's manifest.Property.Check) ----

// checkValue says why v is not a valid value ("" when it is).
func checkValue(p *manifest.Property, v any) string {
	if p.Type == "array" {
		if list, ok := v.([]string); ok {
			a := make([]any, len(list))
			for i, s := range list {
				a[i] = s
			}
			v = a
		}
	}
	if err := p.Check(v); err != nil {
		return err.Error()
	}
	return ""
}

// linesToList is a list setting edited as lines: blank lines are dropped.
func linesToList(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// shellCommand is a command line for a shell, single-quoting what needs it
// (lib/shellArgs.ts).
var plainArg = regexp.MustCompile(`^[A-Za-z0-9_./:=@+,-]+$`)

func shellCommand(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		if plainArg.MatchString(a) {
			out[i] = a
		} else {
			out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(out, " ")
}

// stateLabel is an extension's state in words (ExtensionsSection.tsx).
func stateLabel(state string) string {
	switch state {
	case "invalid":
		return "Broken"
	case "disabled":
		return "Off"
	case "stopped":
		return "Not running"
	case "starting":
		return "Starting…"
	case "running":
		return "Running"
	case "crashed":
		return "Crashed (starts again when used)"
	case "failed":
		return "Stopped after repeated crashes"
	}
	return state
}
