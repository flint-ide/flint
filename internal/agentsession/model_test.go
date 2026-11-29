package agentsession

import (
	"context"
	"testing"
)

func TestWithModel(t *testing.T) {
	for _, tc := range []struct{ name, set, want string }{
		{"none", "", ""},
		{"set", "opus", "opus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Model(WithModel(context.Background(), tc.set)); got != tc.want {
				t.Errorf("Model = %q, want %q", got, tc.want)
			}
		})
	}
}
