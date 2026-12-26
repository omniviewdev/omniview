package actions

import (
	"context"
	"time"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// deleteYesLife is how long after a yes a delete may still be sent: as long as its question lives.
const deleteYesLife = questionLife

// afterYesKey marks a read made after the person's yes, and holds when it was given.
type afterYesKey struct{}

func afterYes(ctx context.Context, yes time.Time) context.Context {
	return context.WithValue(ctx, afterYesKey{}, yes)
}

// AfterYes reports whether a read is made after the person's yes to a delete. Such a read is between the yes and the delete, so a caller gives it a short limit of its own and sends nothing without its answer.
func AfterYes(ctx context.Context) bool {
	_, after := ctx.Value(afterYesKey{}).(time.Time)
	return after
}

// ErrNoAnswer is a delete whose target was not read in time after the yes.
func ErrNoAnswer() error {
	return resourcev2.NewError("TIMEOUT", "No answer. Nothing was sent.")
}
