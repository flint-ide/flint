package redact

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
)

// Leak finds credentials in committed code. Secrets errs on the side of
// redacting, which costs nothing in a prompt. A question at every push about
// a fixture or a documentation example would teach the user to click through
// it, so Leak reports only what is very likely a real credential, and leaves
// out what says or shows that it was made up.

// tokenShapes are credentials recognised by their issuer's prefix, with the
// length the issuer uses. They are reported in tests and documentation too:
// a made-up one rarely has the shape and looks random.
var tokenShapes = []struct {
	mark string // in every match: looking for it first is much faster
	re   *regexp.Regexp
	kind string
}{
	{"AKIA", regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`), "AWS access key id"},
	{"ASIA", regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`), "AWS access key id"},
	{"gh", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`), "GitHub token"},
	{"github_pat_", regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9]{22}_[A-Za-z0-9]{59}\b`), "GitHub token"},
	{"glpat-", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`), "GitLab token"},
	{"npm_", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`), "npm token"},
	{"xox", regexp.MustCompile(`\bxox[abprs]-[0-9]{8,}-[A-Za-z0-9-]{16,}`), "Slack token"},
	{"hooks.slack.com", regexp.MustCompile(`\bhttps://hooks\.slack\.com/services/T[A-Z0-9]{6,}/B[A-Z0-9]{6,}/[A-Za-z0-9]{20,}`), "Slack webhook"},
	{"k_live_", regexp.MustCompile(`\b(?:sk|rk)_live_[A-Za-z0-9]{20,}\b`), "Stripe key"},
	{"sk-", regexp.MustCompile(`\bsk-(?:ant-|proj-|svcacct-|admin-|or-)?[A-Za-z0-9_-]{32,}`), "API key"},
	{"AIza", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), "Google API key"},
}

var (
	keyBegin = regexp.MustCompile(`-----BEGIN (?:[A-Z]+ )*PRIVATE KEY(?: BLOCK)?-----`)
	// keyBody is a line of a key: base64 only, as long as such lines are.
	keyBody = regexp.MustCompile(`^[\s"'+,>*#/-]*([A-Za-z0-9+/=]{48,})`)
	jwt     = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{20,}`)
	// urlLogin: groups are the user, the password and the host.
	urlLogin = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://([^\s/:@"'<>]*):([^\s/@"'<>]{6,})@([a-z0-9.-]+)`)
	// localHost is nobody else's server.
	localHost = regexp.MustCompile(`(?i)^(?:localhost|127\.|0\.0\.0\.0|10\.|192\.168\.|[^.]*$|(?:.*\.)?(?:example|test|invalid|local|localhost)(?:\.(?:com|org|net))?$)`)
	// madeUp are words that say a value is no credential.
	madeUp = regexp.MustCompile(`(?i)example|sample|dummy|fake|placeholder|redacted|change.?me|replace|insert|your|secret|passw|token|mock|test|foo|bar|hunter2|lorem|xxx|\*\*\*|\.\.\.|…`)
	// exampleFile is a file whose values are there to be filled in.
	exampleFile = regexp.MustCompile(`(?i)(?:^|[._-])(?:example|sample|template|tmpl|dist|defaults?)(?:[._-]|$)`)
	// aside is code and text that shows credentials instead of using them:
	// keys made for a test, the parameters of an API's documentation.
	aside = regexp.MustCompile(`(?i)(?:^|/)(?:tests?|__tests__|testdata|spec|specs|fixtures?|__fixtures__|mocks?|__mocks__|examples?|samples?|docs?|e2e|vendor|node_modules)/|(?:_test\.go|[._-](?:test|spec|stories|fixture|mock)s?\.[a-z]+|(?:^|/)test_[^/]*\.py|_test\.py|\.(?:md|mdx|rst|adoc|txt|snap|golden|map|svg|lock|sum))$`)
	// lockFile holds hashes, by the thousand.
	lockFile = regexp.MustCompile(`(?i)(?:^|/)(?:package-lock\.json|npm-shrinkwrap\.json|pnpm-lock\.yaml|yarn\.lock|bun\.lock|go\.sum|composer\.lock|cargo\.lock|poetry\.lock|uv\.lock|packages\.lock\.json|gemfile\.lock)$`)
	// opaque is a value with nothing but the characters of a key.
	opaque = regexp.MustCompile(`^[A-Za-z0-9+/=_~.!@#$%^&*-]{16,}$`)
	digit  = regexp.MustCompile(`[0-9]`)
	letter = regexp.MustCompile(`[A-Za-z]`)
	// notSecretName are names that hold a word of keyValue's and no secret.
	notSecretName = regexp.MustCompile(`(?i)(?:hash|digest|checksum|sha\d*|url|uri|path|file|name|id|type|public|kind|label|prefix|header|integrity)$|public`)
)

// minKeyEntropy is the least bits per character of a value that is told by
// its name only. English words and identifiers stay below it, random base64
// and hexadecimal keys of 16 characters and more are above.
const minKeyEntropy = 3.3

// Leak reports what kind of credential line, added to the file path
// (slash-separated), holds: "" for none. next is the line after it. The
// answer never holds the credential.
func Leak(path, line, next string) string {
	if lockFile.MatchString(path) {
		return ""
	}
	for _, s := range tokenShapes {
		if !strings.Contains(line, s.mark) {
			continue
		}
		for _, m := range s.re.FindAllString(line, -1) {
			if !looksMadeUp(m) {
				return s.kind
			}
		}
	}
	key, login := strings.Contains(line, "PRIVATE KEY"), strings.Contains(line, "://") && strings.Contains(line, "@")
	token, named := strings.Contains(line, "eyJ"), mayName(line)
	if !key && !login && !token && !named || aside.MatchString(path) {
		return ""
	}
	if key {
		if loc := keyBegin.FindStringIndex(line); loc != nil && keyFollows(line[loc[1]:], next) {
			return "private key"
		}
	}
	if login {
		for _, m := range urlLogin.FindAllStringSubmatch(line, -1) {
			user, password, host := m[1], m[2], m[3]
			if user != password && !localHost.MatchString(host) && !strings.ContainsAny(password, "${}%()[]*") && !looksMadeUp(password) {
				return "password in a URL"
			}
		}
	}
	if token && jwt.MatchString(line) {
		return "signed token (JWT)"
	}
	if named {
		return namedSecret(path, line)
	}
	return ""
}

// secretWords are the words of keyValue's names.
var secretWords = []string{"passw", "pwd", "secret", "token", "key", "authorization", "credential"}

// mayName is a quick look whether keyValue can match line with a value as long
// as opaque's.
func mayName(line string) bool {
	if len(line) < 20 || !strings.ContainsAny(line, ":=") {
		return false
	}
	low := strings.ToLower(line)
	return slices.ContainsFunc(secretWords, func(w string) bool { return strings.Contains(low, w) })
}

// keyFollows reports whether a private key's text comes after its BEGIN line,
// on the same line (escaped newlines) or the next. Code that only names the
// header has none.
func keyFollows(rest, next string) bool {
	rest = strings.NewReplacer(`\r`, "", `\n`, "\n").Replace(rest)
	if strings.HasPrefix(next, "Proc-Type:") {
		return true // an encrypted PEM key starts with headers
	}
	for _, l := range append(strings.Split(rest, "\n"), next) {
		if m := keyBody.FindStringSubmatch(l); m != nil && !repeats(m[1]) {
			return true
		}
	}
	return false
}

// namedSecret finds a random value given to a name that says it is a secret:
// a quoted literal, or a line of an environment file.
func namedSecret(file, line string) string {
	base := path.Base(file)
	envFile := SecretFile(file)
	if exampleFile.MatchString(base) {
		return ""
	}
	for _, idx := range keyValue.FindAllStringSubmatchIndex(line, -1) {
		kv := parseKeyValue(line, idx)
		if kv.quote == "" && !envFile || !secretValue(kv.value, kv.quote) || notSecretName.MatchString(kv.name) {
			continue
		}
		v := kv.value
		if !opaque.MatchString(v) || !digit.MatchString(v) || !letter.MatchString(v) || strings.HasPrefix(v, "$") || looksMadeUp(v) || entropy(v) < minKeyEntropy || isPath(v) {
			continue
		}
		return "value of " + kv.name
	}
	return ""
}

// isPath: words joined by separators (a route, an identifier, a package) are
// no key, whatever digits are in them.
func isPath(v string) bool {
	words := strings.FieldsFunc(v, func(r rune) bool { return strings.ContainsRune("/._-", r) })
	if len(words) < 3 {
		return false
	}
	for _, w := range words {
		if len(w) > 12 {
			return false
		}
	}
	return true
}

// documented is GitHub's example of a token, copied into tests everywhere.
const documented = "gho_16C7e42F292c6912E7710c838347Ae178B4a"

func looksMadeUp(v string) bool {
	return madeUp.MatchString(v) || repeats(v) || v == documented ||
		// A1b2C3d4E5…
		inOrder(digit.ReplaceAllString(v, "")) || inOrder(letter.ReplaceAllString(v, ""))
}

// inOrder reports whether five characters of v follow the alphabet.
func inOrder(v string) bool {
	up := 1
	for i := 1; i < len(v); i++ {
		if v[i]|0x20 == (v[i-1]|0x20)+1 {
			up++
		} else {
			up = 1
		}
		if up >= 5 {
			return true
		}
	}
	return false
}

// repeats reports that v was typed, not generated: a character five times
// over, five in the order of the alphabet, or few different ones.
func repeats(v string) bool {
	same := 1
	seen := map[byte]bool{}
	for i := 0; i < len(v); i++ {
		seen[v[i]] = true
		if i == 0 {
			continue
		}
		if v[i] == v[i-1] {
			same++
		} else {
			same = 1
		}
		if same >= 5 {
			return true
		}
	}
	return len(seen) < 8 || inOrder(v)
}

// entropy is the bits per character of v.
func entropy(v string) float64 {
	var n [256]float64
	for i := 0; i < len(v); i++ {
		n[v[i]]++
	}
	sum := 0.0
	for _, c := range n {
		if c > 0 {
			p := c / float64(len(v))
			sum -= p * math.Log2(p)
		}
	}
	return sum
}
