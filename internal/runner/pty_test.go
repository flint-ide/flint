package runner

import "testing"

func TestUseTerminal(t *testing.T) {
	tests := []struct {
		name      string
		pty       bool
		supported bool
		want      bool
	}{
		{"asked and supported", true, true, true},
		{"asked, not supported (Windows)", true, false, false},
		{"not asked", false, true, false},
		{"neither", false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := useTerminal(Spec{PTY: tt.pty}, tt.supported); got != tt.want {
				t.Errorf("useTerminal = %v, want %v", got, tt.want)
			}
		})
	}
}
