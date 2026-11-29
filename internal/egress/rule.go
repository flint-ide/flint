// Package egress is the allowlist proxy of a confined agent
// (docs/design/agent-network.md): an HTTP CONNECT proxy, standard library
// only, that tunnels to the hosts on a list and refuses everything else
// before any name is looked up.
package egress

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// Limits of the list a user writes. Security constants, not settings.
const (
	MaxRules     = 50
	MaxRuleBytes = 260
)

// Rule is one entry of the list: an exact host, or with Wildcard every
// host below Host (never Host itself), on Port.
type Rule struct {
	Host     string
	Wildcard bool
	Port     int
}

// String is the rule as it is saved: host, *.suffix, with :port unless 443.
func (r Rule) String() string {
	s := r.Host
	if r.Wildcard {
		s = "*." + s
	}
	if r.Port != 443 {
		s += ":" + strconv.Itoa(r.Port)
	}
	return s
}

// Rules is a list of entries.
type Rules []Rule

// Allows says whether a tunnel to host:port may be opened. host must come
// from NormalizeTarget.
func (rs Rules) Allows(host string, port int) bool {
	for _, r := range rs {
		if r.Port != port {
			continue
		}
		if r.Wildcard {
			if strings.HasSuffix(host, "."+r.Host) {
				return true
			}
		} else if host == r.Host {
			return true
		}
	}
	return false
}

// ParseRules parses entries, skipping none: the first bad one is an error.
func ParseRules(entries []string) (Rules, error) {
	var out Rules
	for _, e := range entries {
		r, err := ParseRule(e)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// ParseRule checks an entry of agentTasks.sandboxAllowedHosts: host,
// *.suffix, or either with :port (443 without). The error is a reason for
// the user.
func ParseRule(entry string) (Rule, error) {
	e := strings.ToLower(strings.TrimSpace(entry))
	switch {
	case e == "":
		return Rule{}, errors.New("is empty")
	case len(e) > MaxRuleBytes:
		return Rule{}, fmt.Errorf("is longer than %d bytes", MaxRuleBytes)
	case e == "*":
		return Rule{}, errors.New("would allow every host")
	case !isASCII(e):
		return Rule{}, errors.New("is not ASCII: write an internationalized name in its xn-- (punycode) form")
	}
	host, port := e, 443
	if strings.HasPrefix(e, "[") || strings.Count(e, ":") > 1 {
		return Rule{}, errors.New("is an IP address: only host names are allowed")
	}
	if h, p, ok := strings.Cut(e, ":"); ok {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 || p != strconv.Itoa(n) {
			return Rule{}, errors.New("has a port outside 1-65535")
		}
		host, port = h, n
	}
	wild := false
	if strings.HasPrefix(host, "*.") {
		wild, host = true, host[2:]
	}
	host = strings.TrimSuffix(host, ".")
	if err := checkHost(host); err != nil {
		return Rule{}, err
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return Rule{}, errors.New("is localhost, which a confined agent has itself")
	}
	if wild && !strings.Contains(host, ".") {
		return Rule{}, errors.New("is a wildcard over a single label (*.com)")
	}
	return Rule{Host: host, Wildcard: wild, Port: port}, nil
}

// NormalizeTarget splits the authority of a CONNECT (host:port), lowercases
// the host and removes a trailing dot. It refuses what a rule could never
// name: an IP literal, a non-ASCII or malformed name, a missing port.
func NormalizeTarget(authority string) (host string, port int, err error) {
	h, p, err := net.SplitHostPort(authority)
	if err != nil {
		return "", 0, errors.New("no host:port")
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 {
		return "", 0, errors.New("bad port")
	}
	h = strings.TrimSuffix(strings.ToLower(h), ".")
	if !isASCII(h) {
		return "", 0, errors.New("not an ASCII host name")
	}
	if err := checkHost(h); err != nil {
		return "", 0, errors.New("host " + err.Error())
	}
	return h, n, nil
}

// checkHost validates a lowercase ASCII host name without a trailing dot.
func checkHost(h string) error {
	if h == "" || len(h) > 253 {
		return errors.New("is empty or too long")
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return errors.New("is an IP address: only host names are allowed")
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return errors.New("is not a valid host name")
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return errors.New("is not a valid host name")
			}
		}
	}
	// inet_aton, which a system resolver may use, reads 127.1, 2130706433,
	// 017700000001 and 0x7f000001 as addresses: a last label of digits, or
	// of 0x and hex digits, makes the whole name one.
	last := labels[len(labels)-1]
	hex, isHex := strings.CutPrefix(last, "0x")
	if strings.Trim(last, "0123456789") == "" || isHex && strings.Trim(hex, "0123456789abcdef") == "" {
		return errors.New("is an IP address in disguise: only host names are allowed")
	}
	return nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
