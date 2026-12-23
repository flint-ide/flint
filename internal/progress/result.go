package progress

import (
	"crypto/sha256"
	"regexp"
	"strings"

	as "flint/internal/agentsession"
	"flint/internal/redact"
	"flint/internal/testrun"
	"flint/internal/textsafe"
)

const (
	// maxCompared bounds the output compared between two runs: its end.
	maxCompared = 16 << 10
	// maxLabel bounds a command in a sentence, in characters.
	maxLabel = 60
)

var (
	// tailRe is what agents add to a command to see less of the same.
	tailRe = regexp.MustCompile(`\s*(?:2>&1|\|\s*(?:tail|head)(?:\s+-\S+|\s+\d+)*)$`)
	cdRe   = regexp.MustCompile(`^cd \S+ && `)
	// waitRe finds commands that are repeated because they wait for or look
	// at something that runs elsewhere: the same answer is normal.
	waitRe = regexp.MustCompile(`(?:^|[;&|(]\s*|\bdo )(?:sleep|wait|watch|until|while|tail|ps|pgrep|jobs|lsof|top|curl|wget|nc|ping|kubectl|systemctl|ssh)\b` +
		`|--watch\b|\bgh (?:run|pr|workflow|api)\b|\bdocker (?:ps|logs|inspect|compose (?:ps|logs))\b`)
	// waitToolRe is the same for a tool's name.
	waitToolRe = regexp.MustCompile(`(?i)wait|poll|status|watch|monitor|output|progress|kill|sleep|snapshot|screenshot`)

	colorRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]")
	// What differs between two runs with the same result. A duration only
	// where runners write how long they took: "took 35ms, want 20ms" is the
	// result.
	noiseRe = regexp.MustCompile(`\d{4}-\d\d-\d\d[T ]\d\d:\d\d(?::\d\d(?:\.\d+)?)?(?:Z|[+-]\d\d:?\d\d)?` +
		`|\b\d\d:\d\d:\d\d(?:\.\d+)?\b` +
		`|(?:\(|\t|\bin |[Tt]ime: +|[Dd]uration:? +)\d+(?:\.\d+)?\s?(?:ms|s|sec|seconds)\b|\bduration_ms:? \d+(?:\.\d+)?` +
		`|\(cached\)` +
		`|\b0x[0-9a-f]+\b` +
		`|\bpid[ =:]\d+` +
		`|(?:/private)?/(?:tmp|var/folders)/[^\s"'):]+`)
	// lineRe is a place in a file: an edit above it moves it.
	lineRe = regexp.MustCompile(`(\.\w+):\d+(?::\d+)?`)
)

// same is what makes two calls "the same" and how it reads in a sentence. ok
// is false for a call that says nothing by being repeated.
func same(c Call) (key, label string, ok bool) {
	if c.Kind == as.ToolExecute {
		cmd := strings.Join(strings.Fields(c.Input), " ")
		for {
			cut := tailRe.ReplaceAllString(cmd, "")
			if cut == cmd {
				break
			}
			cmd = cut
		}
		if cmd == "" || waitRe.MatchString(cmd) || waitToolRe.MatchString(toolName(c.Title)) {
			return "", "", false
		}
		return c.Kind + "\x00" + cmd, "`" + short(cdRe.ReplaceAllString(cmd, "")) + "`", true
	}
	if c.Kind != as.ToolRead && c.Kind != as.ToolSearch && c.Kind != as.ToolFetch && waitToolRe.MatchString(c.Title) {
		return "", "", false
	}
	return c.Kind + "\x00" + c.Title + "\x00" + c.Input, "“" + short(c.Title) + "”", true
}

// toolName is a title that is only a tool's name, "" for a command's title.
func toolName(title string) string {
	if strings.ContainsAny(title, " \t") {
		return ""
	}
	return title
}

// short is s for a sentence: one line, without credentials, cut.
func short(s string) string {
	s = strings.Join(strings.Fields(textsafe.Plain(redact.String(s))), " ")
	if r := []rune(s); len(r) > maxLabel {
		s = string(r[:maxLabel]) + "…"
	}
	return s
}

// outcome is a call's result without what differs between two equal runs.
type outcome struct {
	sum [sha256.Size]byte
	// failed are the tests (packages, builds) a test runner's output names.
	failed []string
	// lasting: a failure with a text, which an edit is meant to change. The
	// same one after an edit is the same result again; any other result says
	// nothing once the code changed.
	lasting bool
}

func result(c Call) outcome {
	text := c.Output
	if len(text) > maxCompared {
		text = text[len(text)-maxCompared:]
	}
	text = colorRe.ReplaceAllString(text, "")
	var o outcome
	if c.Kind == as.ToolExecute {
		// Of a test run only what failed counts: the order and the times of
		// the rest change from run to run.
		if failures := testrun.Failures(text); len(failures) > 0 {
			var b strings.Builder
			for _, f := range failures {
				o.failed = append(o.failed, f.Name)
				b.WriteString(f.Kind + "\x00" + f.Package + "\x00" + f.Name + "\x00")
				b.WriteString(lineRe.ReplaceAllString(strings.Join(f.Detail, "\n"), "$1") + "\x00")
			}
			text = b.String()
		}
	}
	text = strings.TrimSpace(noiseRe.ReplaceAllString(text, "~"))
	o.lasting = len(o.failed) > 0 || c.Failed && text != ""
	if c.Failed {
		text = "failed\x00" + text
	}
	o.sum = sha256.Sum256([]byte(text))
	return o
}
