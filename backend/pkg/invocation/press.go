package invocation

import "context"

type pressKey struct{}

// ByPerson says that a person asked for the call at one of the app's windows. The bindings of those windows say so, and nothing else does: an agent,
// an automation or a developer tool that asks for the same is not a person, and a caller that says nothing is taken for none.
func ByPerson(ctx context.Context) context.Context { return context.WithValue(ctx, pressKey{}, true) }

// IsByPerson says whether a person asked for the call (ByPerson).
func IsByPerson(ctx context.Context) bool {
	pressed, _ := ctx.Value(pressKey{}).(bool)
	return pressed
}
