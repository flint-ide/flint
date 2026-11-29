package agentsession

import "context"

// A chat's model can be chosen by the one who starts it (a workflow step's
// model: key). Like WithReviewer it travels in the context of Start, decided
// by Flint, never by the UI or an agent; the drivers replace the model of
// their settings with it.

type modelKey struct{}

// WithModel returns ctx asking the chat started with it to run on model
// ("" changes nothing).
func WithModel(ctx context.Context, model string) context.Context {
	if model == "" {
		return ctx
	}
	return context.WithValue(ctx, modelKey{}, model)
}

// Model is the model ctx asks for ("" = none: the settings' model).
func Model(ctx context.Context) string {
	v, _ := ctx.Value(modelKey{}).(string)
	return v
}
