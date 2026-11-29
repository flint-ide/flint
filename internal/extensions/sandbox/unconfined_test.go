package sandbox

import (
	"errors"
	"runtime"
	"strings"
	"testing"
)

func TestDecideUnconfined(t *testing.T) {
	for _, tc := range []struct {
		goos    string
		allowed bool
		want    bool
		refused bool
	}{
		{"windows", false, false, true},
		{"windows", true, true, false},
		{"linux", false, false, false},
		{"linux", true, false, false},
		{"darwin", false, false, false},
		{"darwin", true, false, false},
	} {
		for _, k := range Kinds {
			got, err := decideUnconfined(tc.goos, k, tc.allowed)
			if got != tc.want || (err != nil) != tc.refused {
				t.Errorf("%s %s allowed=%v: (%v, %v)", tc.goos, k, tc.allowed, got, err)
			}
			if err != nil {
				if !errors.Is(err, &NotAllowedError{Kind: k}) || errors.Is(err, &NotAllowedError{Kind: "other"}) {
					t.Errorf("%s: errors.Is by kind: %v", k, err)
				}
				if !strings.Contains(err.Error(), "Windows") || !strings.Contains(err.Error(), "Settings ▸ Windows") {
					t.Errorf("%s: refusal does not name Windows and the switch: %v", k, err)
				}
			}
		}
	}
}

func TestUnconfinedFollowsPolicy(t *testing.T) {
	t.Cleanup(func() { SetUnconfinedPolicy(nil) })
	SetUnconfinedPolicy(nil)
	for _, k := range Kinds {
		on, err := Unconfined(k)
		if runtime.GOOS == "windows" {
			if on || err == nil {
				t.Errorf("%s allowed before any policy: (%v, %v)", k, on, err)
			}
		} else if on || err != nil {
			t.Errorf("%s: (%v, %v) on %s", k, on, err, runtime.GOOS)
		}
	}
	SetUnconfinedPolicy(func(k Kind) bool { return k == KindAgents })
	for _, k := range Kinds {
		on, err := Unconfined(k)
		switch {
		case runtime.GOOS != "windows":
			if on || err != nil {
				t.Errorf("%s: policy changed behaviour on %s", k, runtime.GOOS)
			}
		case k == KindAgents:
			if !on || err != nil {
				t.Errorf("agents allowed by policy: (%v, %v)", on, err)
			}
		default:
			if on || err == nil {
				t.Errorf("%s not allowed: (%v, %v)", k, on, err)
			}
		}
	}
}
