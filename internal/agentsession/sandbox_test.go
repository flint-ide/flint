package agentsession

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestConfine(t *testing.T) {
	argv, env := []string{"/bin/agent", "-p"}, []string{"A=1"}
	wrap := func(argv, env []string) ([]string, []string, error) {
		return append([]string{"/launcher"}, argv...), append(env, "SPEC=x"), nil
	}
	tests := []struct {
		name     string
		c        Confiner
		argv     []string
		wantArgv []string
		wantEnv  []string
		err      bool
	}{
		{name: "no confiner: unchanged", argv: argv, wantArgv: argv, wantEnv: env},
		{name: "confined", c: wrap, argv: argv, wantArgv: []string{"/launcher", "/bin/agent", "-p"}, wantEnv: []string{"A=1", "SPEC=x"}},
		{name: "the confiner fails", c: func([]string, []string) ([]string, []string, error) { return nil, nil, errors.New("no sandbox") }, argv: argv, err: true},
		{name: "the confiner returns nothing", c: func([]string, []string) ([]string, []string, error) { return nil, nil, nil }, argv: argv, err: true},
		{name: "nothing to run", c: wrap, err: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := WithConfiner(context.Background(), tt.c)
			if Confined(ctx) != (tt.c != nil) {
				t.Errorf("Confined = %v", Confined(ctx))
			}
			gotArgv, gotEnv, err := Confine(ctx, tt.argv, env)
			if tt.err {
				if err == nil {
					t.Fatalf("Confine = %q, want an error", gotArgv)
				}
				return
			}
			if err != nil || !slices.Equal(gotArgv, tt.wantArgv) || !slices.Equal(gotEnv, tt.wantEnv) {
				t.Errorf("Confine = %q, %q, %v", gotArgv, gotEnv, err)
			}
			if !slices.Equal(argv, []string{"/bin/agent", "-p"}) || !slices.Equal(env, []string{"A=1"}) {
				t.Errorf("Confine changed its input: %q %q", argv, env)
			}
		})
	}
}

func TestRefuseConfiner(t *testing.T) {
	if err := RefuseConfiner(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	ctx := WithConfiner(context.Background(), func(a, e []string) ([]string, []string, error) { return a, e, nil })
	if err := RefuseConfiner(ctx, "x"); !errors.Is(err, ErrNoSandbox) {
		t.Fatalf("err = %v", err)
	}
}
