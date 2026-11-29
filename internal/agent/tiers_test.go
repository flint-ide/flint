package agent

import (
	"maps"
	"strings"
	"testing"
)

func TestIsTier(t *testing.T) {
	for model, want := range map[string]bool{"fast": true, "balanced": true, "strong": true, "Strong": false, "opus": false, "": false} {
		if IsTier(model) != want {
			t.Errorf("IsTier(%q) = %v", model, !want)
		}
	}
}

func TestCheckTiers(t *testing.T) {
	tests := []struct {
		name  string
		tiers map[string]string
		err   string
	}{
		{name: "none", tiers: nil},
		{name: "all", tiers: map[string]string{"fast": "haiku", "balanced": "claude-sonnet-4-5", "strong": "us.anthropic.claude-opus-4-1[1m]"}},
		{name: "cleared", tiers: map[string]string{"strong": ""}},
		{name: "unknown tier", tiers: map[string]string{"huge": "opus"}, err: `unknown model tier "huge"`},
		{name: "flag", tiers: map[string]string{"fast": "--yolo"}, err: "tier fast: invalid model"},
		{name: "spaces", tiers: map[string]string{"strong": "a b"}, err: "tier strong"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckTiers(tt.tiers)
			if tt.err == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Fatalf("err %v, want %q", err, tt.err)
			}
		})
	}
}

func TestTierModels(t *testing.T) {
	tests := []struct {
		name     string
		k        Kind
		settings map[string]string
		want     map[string]string
	}{
		{name: "claude defaults", k: Claude, want: map[string]string{"fast": "haiku", "balanced": "sonnet", "strong": "opus"}},
		{name: "claude override", k: Claude, settings: map[string]string{"strong": "claude-opus-4-1"},
			want: map[string]string{"fast": "haiku", "balanced": "sonnet", "strong": "claude-opus-4-1"}},
		{name: "claude default cleared", k: Claude, settings: map[string]string{"fast": ""},
			want: map[string]string{"balanced": "sonnet", "strong": "opus"}},
		{name: "codex has no defaults", k: Codex, want: map[string]string{}},
		{name: "codex mapped", k: Codex, settings: map[string]string{"strong": "gpt-5-codex", "fast": ""},
			want: map[string]string{"strong": "gpt-5-codex"}},
		{name: "unknown tier ignored", k: Codex, settings: map[string]string{"huge": "x"}, want: map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := TierModels(tt.k, tt.settings); !maps.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
	// The defaults are a fresh map each time: changing one changes nothing else.
	DefaultTiers(Claude)["fast"] = "x"
	if DefaultTiers(Claude)["fast"] != "haiku" {
		t.Fatal("DefaultTiers shares its map")
	}
}

func TestChooseModel(t *testing.T) {
	claudeCfg := Config{Model: "configured", Tiers: TierModels(Claude, nil)}
	codexCfg := Config{Tiers: TierModels(Codex, nil)}
	for _, tc := range []struct {
		name          string
		k             Kind
		c             Config
		step          string
		stepEngine    Kind
		defined       string
		definedEngine Kind
		want          ModelChoice
	}{
		{"step tier mapped", Claude, claudeCfg, TierStrong, "", "", "", ModelChoice{"opus", FromStep}},
		{"step beats defined", Claude, claudeCfg, TierFast, "", TierStrong, "", ModelChoice{"haiku", FromStep}},
		{"step tier unmapped falls to defined", Codex, codexCfg, TierStrong, "", "gpt-x", Codex, ModelChoice{"gpt-x", FromAgent}},
		{"step tier unmapped falls to settings", Codex, Config{Model: "gpt-y", Tiers: map[string]string{}}, TierFast, "", "", "", ModelChoice{"gpt-y", FromSettings}},
		{"step tier unmapped, nothing else: cli", Codex, codexCfg, TierFast, "", "", "", ModelChoice{"", FromCLI}},
		{"step name on its engine", Claude, claudeCfg, "claude-haiku-4-5", Claude, "", "", ModelChoice{"claude-haiku-4-5", FromStep}},
		{"step name on another engine", Codex, codexCfg, "claude-haiku-4-5", Claude, "", "", ModelChoice{"", FromCLI}},
		{"defined tier", Claude, claudeCfg, "", "", TierBalanced, "", ModelChoice{"sonnet", FromAgent}},
		{"defined name", Claude, claudeCfg, "", "", "claude-x", Claude, ModelChoice{"claude-x", FromAgent}},
		{"defined name on another engine", Claude, claudeCfg, "", "", "gpt-x", Codex, ModelChoice{"configured", FromSettings}},
		{"nothing set", Claude, Config{}, "", "", "", "", ModelChoice{"", FromCLI}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ChooseModel(tc.k, tc.c, tc.step, tc.stepEngine, tc.defined, tc.definedEngine); got != tc.want {
				t.Errorf("ChooseModel = %+v, want %+v", got, tc.want)
			}
		})
	}
}
