package egress

import "testing"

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
