package egress

import (
	"strings"
	"testing"
)

func TestParseRule(t *testing.T) {
	tests := []struct {
		in   string
		want Rule
		bad  bool
	}{
		{in: "api.example.com", want: Rule{Host: "api.example.com", Port: 443}},
		{in: " API.Example.com. ", want: Rule{Host: "api.example.com", Port: 443}},
		{in: "*.example.com", want: Rule{Host: "example.com", Wildcard: true, Port: 443}},
		{in: "git.example.com:8443", want: Rule{Host: "git.example.com", Port: 8443}},
		{in: "*.example.com:8080", want: Rule{Host: "example.com", Wildcard: true, Port: 8080}},
		{in: "xn--bcher-kva.example", want: Rule{Host: "xn--bcher-kva.example", Port: 443}},
		{in: "", bad: true},
		{in: "*", bad: true},
		{in: "*.com", bad: true},
		{in: "1.2.3.4", bad: true},
		{in: "[::1]", bad: true},
		{in: "::1", bad: true},
		{in: "2130706433", bad: true},
		{in: "localhost", bad: true},
		{in: "*.localhost", bad: true},
		{in: "a.localhost", bad: true},
		{in: "bücher.example", bad: true},
		{in: "-a.example.com", bad: true},
		{in: "a_b.example.com", bad: true},
		{in: "a..example.com", bad: true},
		{in: "example.com:0", bad: true},
		{in: "example.com:65536", bad: true},
		{in: "example.com:x", bad: true},
		{in: "example.com:0443", bad: true},
		{in: "a.b.1", bad: true},
	}
	for _, tc := range tests {
		got, err := ParseRule(tc.in)
		if (err != nil) != tc.bad {
			t.Errorf("ParseRule(%q) error = %v, want bad=%v", tc.in, err, tc.bad)
			continue
		}
		if !tc.bad && got != tc.want {
			t.Errorf("ParseRule(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestRuleString(t *testing.T) {
	for in, want := range map[string]string{
		"A.example.com": "a.example.com", "*.Example.com:443": "*.example.com", "x.example.com:8443": "x.example.com:8443",
	} {
		r, err := ParseRule(in)
		if err != nil || r.String() != want {
			t.Errorf("ParseRule(%q).String() = %q, %v; want %q", in, r.String(), err, want)
		}
	}
}

func TestAllows(t *testing.T) {
	rules, err := ParseRules([]string{"api.example.com", "*.wild.com", "git.example.com:8443", "wild.com:22"})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		authority string
		want      bool // allowed; bad targets are never allowed
	}{
		{"api.example.com:443", true},
		{"API.Example.COM.:443", true},
		{"api.example.com:22", false},
		{"example.com:443", false},
		{"x.api.example.com:443", false},
		{"a.wild.com:443", true},
		{"a.b.wild.com:443", true},
		{"wild.com:443", false}, // *.suffix does not match the bare suffix
		{"wild.com:22", true},   // unless listed
		{"git.example.com:8443", true},
		{"git.example.com:443", false},
		{"1.2.3.4:443", false},
		{"[::1]:443", false},
		{"[2001:db8::1]:443", false},
		{"2130706433:443", false},
		{"api.example.com", false},
		{":443", false},
		{"api.example.com:0", false},
		{"bücher.example:443", false},
		{"xn--bcher-kva.example:443", false}, // not listed here
		{"notwild.com:443", false},
	}
	for _, tc := range tests {
		host, port, err := NormalizeTarget(tc.authority)
		got := err == nil && rules.Allows(host, port)
		if got != tc.want {
			t.Errorf("%q: allowed = %v (err %v), want %v", tc.authority, got, err, tc.want)
		}
	}
	idn, _ := ParseRules([]string{"xn--bcher-kva.example"})
	if h, p, err := NormalizeTarget("xn--bcher-kva.example:443"); err != nil || !idn.Allows(h, p) {
		t.Errorf("punycode rule should match: %v", err)
	}
}

// No IP literal reaches rule matching, in any form a resolver might read as
// one: NormalizeTarget refuses it, so even a rule naming it never allows
// it, and ParseRule refuses it as an entry.
func TestIPLiteralsNeverMatch(t *testing.T) {
	tests := []string{
		"127.0.0.1", "1.2.3.4", "1.2.3.4.", "127.1", "0",
		"2130706433",   // decimal
		"017700000001", // octal
		"0177.0.0.1",   // octal octet
		"0x7f000001",   // hex
		"0X7F000001",   // hex, upper case
		"0x7f.0.0.1",   // hex octet
		"0x7f000001.",  // with the root's dot
		"127.0.0.0x1",  // hex last octet
		"a.0x1",        // a name whose last label is hex
		"[::1]",        // bracketed IPv6
		"[::]",
		"[::ffff:127.0.0.1]",
		"[::ffff:7f00:1]",
		"[fe80::1%25eth0]",
		"[fd00:ec2::254]",
		"[2001:db8::1]",
		"::1",
	}
	for _, h := range tests {
		t.Run(h, func(t *testing.T) {
			authority := h + ":443"
			if strings.Count(h, ":") > 1 && !strings.HasPrefix(h, "[") {
				authority = h // a bare IPv6 address: no port can be split off
			}
			host, port, err := NormalizeTarget(authority)
			if err == nil {
				t.Fatalf("NormalizeTarget(%q) = %q, %d", authority, host, port)
			}
			if r, err := ParseRule(h); err == nil {
				t.Errorf("ParseRule(%q) = %+v", h, r)
			}
		})
	}
	// Names that are only partly numeric stay names.
	for _, h := range []string{"0x.example.com", "1.example.com", "a.0xg", "a.b2"} {
		if _, _, err := NormalizeTarget(h + ":443"); err != nil {
			t.Errorf("NormalizeTarget(%q): %v", h, err)
		}
	}
}
