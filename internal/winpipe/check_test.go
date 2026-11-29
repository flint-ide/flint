package winpipe

import (
	"strings"
	"testing"
)

func TestCheckPeer(t *testing.T) {
	const me, other = "S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"
	const medium, high, low = 0x2000, 0x3000, 0x1000
	tests := []struct {
		name  string
		sid   string
		level uint32
		own   uint32
		bad   bool
	}{
		{"same user, same level", me, medium, medium, false},
		{"same user, higher level", me, high, medium, false},
		{"same user, lower level", me, low, medium, true},
		{"same user, medium against elevated server", me, medium, high, true},
		{"another user", other, medium, medium, true},
		{"another user, higher level", other, high, medium, true},
		{"no user", "", high, medium, true},
		{"SID case does not matter", strings.ToLower(me), medium, medium, false},
	}
	for _, tt := range tests {
		err := checkPeer(tt.sid, tt.level, me, tt.own)
		if (err != nil) != tt.bad {
			t.Errorf("%s: checkPeer = %v, bad=%v", tt.name, err, tt.bad)
		}
	}
}

func TestDescriptorSDDL(t *testing.T) {
	got := sddl("S-1-5-21-1-2-3-1001", 0x2000)
	want := "O:S-1-5-21-1-2-3-1001D:P(A;;GA;;;S-1-5-21-1-2-3-1001)(A;;GA;;;SY)S:(ML;;NW;;;S-1-16-8192)"
	if got != want {
		t.Errorf("sddl = %s, want %s", got, want)
	}
}

func TestValidName(t *testing.T) {
	tests := []struct {
		name string
		bad  bool
	}{
		{`\\.\pipe\flint-0123456789abcdef-host`, false},
		{`\\.\pipe\`, true},
		{`\\server\pipe\x`, true},
		{`\\.\pipe\a\b`, true},
		{`\\.\pipe\a/b`, true},
		{`\\.\pipe\a` + "\x00", true},
		{"/tmp/sock", true},
		{`\\.\pipe\` + strings.Repeat("a", 300), true},
	}
	for _, tt := range tests {
		if err := ValidName(tt.name); (err != nil) != tt.bad {
			t.Errorf("ValidName(%q) = %v, bad=%v", tt.name, err, tt.bad)
		}
	}
}
