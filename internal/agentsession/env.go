package agentsession

import "context"

// A chat's process can get variables of its own (an agent task's ports). Like
// WithModel they travel in the context of Start and Resume, decided by Flint;
// the drivers add them to the environment the agent starts with.

type envKey struct{}

// WithEnv returns ctx giving the agent of the chat started with it env
// (NAME=value; none changes nothing).
func WithEnv(ctx context.Context, env []string) context.Context {
	if len(env) == 0 {
		return ctx
	}
	return context.WithValue(ctx, envKey{}, env)
}

// Env are the variables ctx carries.
func Env(ctx context.Context) []string {
	env, _ := ctx.Value(envKey{}).([]string)
	return env
}
