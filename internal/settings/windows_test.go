package settings

import "testing"

func TestWindowsDefaultsAllOff(t *testing.T) {
	if Default().Windows != (Windows{}) {
		t.Errorf("default = %+v, want every switch off", Default().Windows)
	}
	if err := Validate(Default()); err != nil {
		t.Fatal(err)
	}
}

func TestWindowsDecode(t *testing.T) {
	for _, tc := range []struct {
		name, json string
		want       AllowUnconfined
	}{
		{"empty", `{}`, AllowUnconfined{}},
		{"missing keys are false", `{"windows":{"allowUnconfined":{"agents":true}}}`, AllowUnconfined{Agents: true}},
		{"all", `{"windows":{"allowUnconfined":{"agents":true,"scriptSteps":true,"extensions":true}}}`, AllowUnconfined{true, true, true}},
		{"unknown kind reads false", `{"windows":{"allowUnconfined":{"future":true}}}`, AllowUnconfined{}},
		{"not a boolean reads false", `{"windows":{"allowUnconfined":{"agents":"yes"}}}`, AllowUnconfined{}},
	} {
		s, _ := decode([]byte(tc.json))
		if got := s.Windows.AllowUnconfined; got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestAllowUnconfinedKind(t *testing.T) {
	var a AllowUnconfined
	for _, k := range []string{"agents", "scriptSteps", "extensions"} {
		if a.Kind(k) {
			t.Errorf("%s on by default", k)
		}
		a = a.WithKind(k, true)
		if !a.Kind(k) {
			t.Errorf("%s not set", k)
		}
		a = a.WithKind(k, false)
	}
	if a != (AllowUnconfined{}) || a.WithKind("other", true) != a || a.Kind("other") {
		t.Error("an unknown kind changed something")
	}
}
