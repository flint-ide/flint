package redact

import (
	"strings"
	"testing"
)

// The credentials are made up for these tests and put together here, so no
// scanner (Flint's own included) takes this file for a leak.
var (
	randomKey = "q7Vn2" + "Xc9Rk4" + "Lw8Zt3" + "Pd6Ys1" + "Hb5Gm0" + "Jf"
	ghToken   = "ghp_" + "Zk3vQ8sLw1Xn7Rb5" + "Tc9Yd2Hf6Jg4Mp0Aa8Ue"
	awsID     = "AKIA" + "Q3EGVZ7WNLK2RTBD"
	keyLine   = "MIIEowIBAAKCAQEAt8mV2x7QpLw3Zk9Rb5Tc1Yd6Hf4Jg0Mn8Aa2UeWs7Xq5VbNc3"
	begin     = "-----BEGIN RSA PRIVATE KEY" + "-----"
)

func TestLeakFinds(t *testing.T) {
	for name, tc := range map[string]struct{ path, line, next, want string }{
		"github token":            {"deploy.js", `const t = "` + ghToken + `"`, "", "GitHub token"},
		"github token in a test":  {"deploy_test.go", ghToken, "", "GitHub token"},
		"github token in docs":    {"docs/setup.md", "Use " + ghToken + ".", "", "GitHub token"},
		"aws key id":              {"main.tf", `access_key = "` + awsID + `"`, "", "AWS access key id"},
		"slack token":             {"bot.py", `TOKEN = "xoxb-` + `284910573318-` + randomKey + `"`, "", "Slack token"},
		"slack webhook":           {"ci.yml", "url: https://hooks.slack.com/services/T0" + "4KQ7ZL2/B05" + "R8MW3X/" + randomKey, "", "Slack webhook"},
		"stripe key":              {"pay.rb", "Stripe.api_key = 'sk_" + "live_" + randomKey + "'", "", "Stripe key"},
		"model provider key":      {"a.ts", `new Client("sk-ant-` + `api03-` + randomKey + randomKey + `")`, "", "API key"},
		"private key":             {"server.pem", begin, keyLine, "private key"},
		"private key in one line": {"cfg.json", `{"key": "` + begin + `\n` + keyLine + `\n"}`, "", "private key"},
		"encrypted private key":   {"server.pem", begin, "Proc-Type: 4,ENCRYPTED", "private key"},
		"password in a URL":       {"app.go", `db := "postgres://shop:` + randomKey + `@db.shop.io/main"`, "", "password in a URL"},
		"named literal":           {"config.go", `ClientSecret: "` + randomKey + `",`, "", "value of ClientSecret"},
		"named literal in JSON":   {"appsettings.json", `"apiKey": "` + randomKey + `"`, "", "value of apiKey"},
		"hexadecimal":             {"settings.py", `SECRET_KEY = "9f1c7e42a0b85d3692e4f7c81ab6035d"`, "", "value of SECRET_KEY"},
		"environment file":        {".env", "DB_PASSWORD=" + randomKey, "", "value of DB_PASSWORD"},
	} {
		got := Leak(tc.path, tc.line, tc.next)
		if got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
		if strings.Contains(got, randomKey) || strings.Contains(got, ghToken) {
			t.Errorf("%s: the answer holds the credential", name)
		}
	}
}

func TestLeakLeavesOut(t *testing.T) {
	for name, tc := range map[string]struct{ path, line, next string }{
		"plain code":              {"a.go", `token := lexer.Next()`, ""},
		"a name, no value":        {"a.go", `const tokenKey = "session.token.v2"`, ""},
		"a sentence":              {"a.ts", `password: "Enter the password of account 1"`, ""},
		"environment variable":    {"a.ts", `const apiKey = "${API_KEY_2024_PRODUCTION}"`, ""},
		"typed token":             {"a_test.go", `"ghp_0123456789abcdefghijklmnopqrstuvwxyzAB"`, ""},
		"alternating token":       {"a_test.go", `"ghp_A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8"`, ""},
		"documented github token": {"a.go", documented, ""},
		"documented aws key id":   {"a.go", `"AKIAIOSFODNN7EXAMPLE"`, ""},
		"repeated":                {"a.go", `"ghp_` + strings.Repeat("x", 36) + `"`, ""},
		"key header in code":      {"a.go", `if strings.HasPrefix(s, "` + begin + `") {`, "return true"},
		"key of a test":           {"testdata/server.pem", begin, keyLine},
		"public key":              {"a.pem", "-----BEGIN PUBLIC KEY-----", keyLine},
		"local database":          {"a.go", `"postgres://shop:` + randomKey + `@localhost:5432/main"`, ""},
		"service in compose":      {"compose.yml", "url: postgres://shop:" + randomKey + "@db/main", ""},
		"example host":            {"a.go", `"https://me:` + randomKey + `@api.example.com"`, ""},
		"easy password in a URL":  {"a.go", `"postgres://postgres:password123@db.shop.io/main"`, ""},
		"named literal in a test": {"src/auth.test.ts", `secret: "` + randomKey + `"`, ""},
		"named literal in docs":   {"README.md", `api_key = "` + randomKey + `"`, ""},
		"example env file":        {".env.example", "DB_PASSWORD=" + randomKey, ""},
		"unquoted outside env":    {"a.yml", "password: " + randomKey, ""},
		"checksum":                {"a.json", `"token_sha256": "` + randomKey + `"`, ""},
		"lock file":               {"package-lock.json", `"token": "` + randomKey + `"`, ""},
		"route":                   {"a.ts", `const tokenRoute = "/api/v2/token/refresh"`, ""},
		"empty":                   {"a.go", "", ""},
	} {
		if got := Leak(tc.path, tc.line, tc.next); got != "" {
			t.Errorf("%s: %q reported", name, got)
		}
	}
}
