package actions

import (
	"context"

	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RetryRequest supplies fresh inputs for a previously recorded action attempt.
type RetryRequest struct {
	Request resourcev2.ActionRequest `json:"request"`
	RetryOf string                   `json:"retryOf"`
}

type retryActionKey struct{}

func retryAction(ctx context.Context) string {
	id, _ := ctx.Value(retryActionKey{}).(string)
	return id
}

// checkRetryAttempt refuses an attempt that is not retried before anything of the plugin is looked up. The caller names the plugin
// apart from the attempt, so it must be that plugin's.
func (h *Hub) checkRetryAttempt(pluginID, id string) error {
	native, ok := h.recorder.(*nativeRecorder)
	if !ok {
		return missingRecorder()
	}
	fromOrigin, owned := native.service.OwnedActionAttempt(nativeActionOwnerPrefix+pluginID, id)
	switch {
	case !owned:
		return retryUnavailable()
	case fromOrigin:
		return resourcev2.NewError("CONFLICT", "A finding started this run, so it is not retried. Run it again from the finding.")
	}
	return nil
}

// RetryAction re-admits and confirms the selected action before starting a new
// attempt. The native recorder checks its resolved descriptor and exact target
// against the previous attempt before committing it or allowing dispatch.
func (h *Hub) RetryAction(ctx context.Context, pluginID string, input RetryRequest) (sdkactivity.Record, error) {
	if input.RetryOf == "" {
		return sdkactivity.Record{}, resourcev2.NewError("INVALID_REQUEST", "A previous action attempt is required.")
	}
	// A different recorder cannot enforce the durable retry fence, and an
	// existing agent recording would bypass creation of a native attempt.
	if _, ok := h.recorder.(*nativeRecorder); !ok {
		return sdkactivity.Record{}, missingRecorder()
	}
	if agentRunFromContext(ctx) != nil {
		return sdkactivity.Record{}, resourcev2.NewError("FORBIDDEN", "Retry requires an admitted local caller.")
	}
	ctx = context.WithValue(ctx, retryActionKey{}, input.RetryOf)
	launch, err := h.startTrackedAction(ctx, pluginID, input.Request, nil, "", nil, false)
	if launch.recording == nil {
		return sdkactivity.Record{}, err
	}
	return launch.recording.Current(), err
}
