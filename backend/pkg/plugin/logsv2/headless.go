package logsv2

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// The terms of a headless read are the ones of contract v1's: a tail of 0 is 200 lines and the most is 5,000, and a read has 30 s of the controller's clock to end, whatever its session does.
const (
	headlessTimeout = 30 * time.Second
	// classNotFound is the class of the answer of a plugin that does not know the session it is asked to close, which is what a close asks for.
	classNotFound = "NOT_FOUND"
)

// errReadTimedOut is the cause the clock of the controller gives the context of a read whose time ran out.
var errReadTimedOut = errors.New("logsv2: the time of the headless read ran out")

// HeadlessRequest asks for a finite read of the logs of one resource.
type HeadlessRequest struct {
	ResourceKey  string
	ResourceID   string
	ResourceData *resourcev2.Value
	// Reference and Route are the caller's bindings, which the host admits with the invocation identity of the caller. Both are required.
	Reference *resourcev2.ResourceReference
	Route     *resourcev2.AccessRoute
	// Target names one source of the resource by the value of one of its dimensions; empty reads the default sources.
	Target string
	// TailLines is the number of lines wanted: 0 is 200, and the most is 5,000.
	TailLines int64
}

// ReadResourceLogs reads the logs of one resource to their end, for the host's own consumers (the MCP relay): a session that does not follow, of the default sources or of the ones a target names, which the plugin
// makes on its one stream and the host reads there. No window names the session or is told of it. The answer is in the output shape of contract v1's headless read, with the string ID of each source.
//
//nolint:nonamedreturns // The deferred span records the returned error, and the cleanup replaces the result.
func (c *controller) ReadResourceLogs(
	ctx context.Context, pluginID string, request HeadlessRequest,
) (result *hostlogs.HeadlessResult, err error) {
	ctx, end := startOp(ctx, "logs.v2.ReadResourceLogs", attribute.String("plugin_id", pluginID))
	defer end(&err)
	tail, err := tailOf(request)
	if err != nil {
		return nil, err
	}
	// The read has its time whatever the session does: the clock of the controller cuts it short, and the calls it makes with it.
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timeout := c.clock.AfterFunc(headlessTimeout, func() { cancel(errReadTimedOut) })
	defer timeout.Stop()

	admitted, err := c.admitHeadless(ctx, pluginID, request)
	if err != nil {
		return nil, readFailure(ctx, err)
	}
	stream, err := c.openStream(pluginID)
	if err != nil {
		return nil, err
	}
	opts, err := headlessOptions(stream.resources, request, tail)
	if err != nil {
		return nil, err
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("session_id", opts.SessionID))
	sink := newHeadlessSink(c, pluginID, opts.SessionID, tail)
	s := &session{
		id: opts.SessionID, pluginID: pluginID, connectionID: request.Route.Connection, window: invocation.WindowIdentity{}, headless: true, sink: sink,
	}
	if err = c.reserve(s, stream); err != nil {
		return nil, err
	}
	defer func() { result, err = c.closeHeadless(admitted, stream, s, result, err) }()

	// The session is in the index before the plugin is called: its first lines can reach the host before the reply does.
	reply, err := stream.provider.CreateSession(sessionContext(admitted, s.connectionID), opts)
	switch {
	case err != nil:
		err = creationFailure(ctx, err)
	case reply == nil || reply.ID != opts.SessionID:
		err = resourcev2.NewError("PROVIDER_ERROR", "Log provider returned an invalid session.")
	}
	if err != nil {
		return nil, readFailure(ctx, err)
	}
	select {
	case <-ctx.Done():
		return nil, readFailure(ctx, ctx.Err())
	case <-sink.done:
		return sink.outcome()
	}
}

// tailOf is the tail a request asks for, once the request is one the host can read.
func tailOf(request HeadlessRequest) (int64, error) {
	if request.Reference == nil || request.Route == nil {
		return 0, resourcev2.NewError("INVALID_REQUEST", "Resource reference and route are required.")
	}
	tail := request.TailLines
	if tail == 0 {
		tail = agentout.LogTailDefault
	}
	if tail < 1 || tail > agentout.LogTailMax {
		return 0, resourcev2.NewError("INVALID_REQUEST", fmt.Sprintf("Tail must be between 1 and %d lines.", agentout.LogTailMax))
	}
	return tail, nil
}

// admitHeadless admits the reference of the read with the admission the host bound for its own consumers, which keeps the invocation identity of the caller: the admission of a window is not the host's own.
func (c *controller) admitHeadless(ctx context.Context, pluginID string, request HeadlessRequest) (context.Context, error) {
	c.mu.RLock()
	admit := c.referenceAdmitter
	c.mu.RUnlock()
	if admit == nil {
		return ctx, resourcev2.NewError("UNSUPPORTED", "Resource reference admission is unavailable.")
	}
	return admit(ctx, "logs.CreateSession", pluginID, *request.Route, *request.Reference)
}

// headlessOptions is the session a read asks the plugin for: one that does not follow and keeps no replay markers, whose tail budget is the tail, of the default sources or of the ones the target names.
func headlessOptions(resources []sdklogs.ResourceInfo, request HeadlessRequest, tail int64) (sdklogs.CreateSessionOptions, error) {
	selection := sdklogs.DefaultSelection()
	if request.Target != "" {
		var err error
		if selection, err = targetSelection(resources, request.ResourceKey, request.Target); err != nil {
			return sdklogs.CreateSessionOptions{}, err
		}
	}
	opts := sdklogs.CreateSessionOptions{
		SessionID: uuid.NewString(),
		Origins: []sdklogs.SourceOrigin{{
			ResourceKey: request.ResourceKey, ResourceID: request.ResourceID, ResourceData: request.ResourceData,
			Reference: request.Reference, Route: request.Route,
		}},
		Selection: selection,
		Limit:     0,
		Options: sdklogs.LogSessionOptions{
			Follow: false, TailBudget: tail, SinceTime: nil, Previous: false, ReplayMarkers: false,
		},
	}
	// What the SDK would refuse never reaches the index or the plugin.
	if err := opts.Validate(); err != nil {
		return sdklogs.CreateSessionOptions{}, err
	}
	return opts, nil
}

// targetSelection selects the sources whose value of any dimension of the resource is the target: one rule for each dimension, and the rules are alternatives. No rule is bound to the default sources, since a target
// that names a source the default rule leaves out, an init container, is the one the caller wants. A resource with no dimension has nothing to name a source by.
func targetSelection(resources []sdklogs.ResourceInfo, resourceKey, target string) (sdklogs.SourceSelection, error) {
	i := slices.IndexFunc(resources, func(r sdklogs.ResourceInfo) bool { return r.Resource == resourceKey })
	if i < 0 {
		return sdklogs.SourceSelection{}, resourcev2.NewError("UNSUPPORTED", "Logs are not supported for this resource kind.")
	}
	dimensions := resources[i].Dimensions
	if len(dimensions) == 0 {
		return sdklogs.SourceSelection{}, resourcev2.NewError("INVALID_REQUEST", "This resource has no dimension to name a source by.")
	}
	rules := make([]sdklogs.SourceRule, len(dimensions))
	for j, d := range dimensions {
		rules[j] = sdklogs.SourceRule{
			DefaultsOnly: false, Text: "", Where: []sdklogs.DimensionFilter{{Key: d.Key, Values: []string{target}, Not: false}},
		}
	}
	return sdklogs.SourceSelection{Rules: rules, Include: nil, Exclude: nil}, nil
}

// creationFailure is the error of a creation that the plugin failed, as it leaves the controller: the class of the failure and a text of the host's own, since an agent may read the error and the plugin's words are the
// plugin's. A caller that gave up is told so, as itself, whatever the plugin made of it.
func creationFailure(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return resourcev2.NewError(resourcev2.ErrorCode(err), "Log session could not be created.")
}

// readFailure is the error of a read that failed or was cut short. A read whose time ran out says so, whatever the call it was in made of the context that ended.
func readFailure(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), errReadTimedOut) {
		return resourcev2.NewError("TIMEOUT", "The logs were not read in time.")
	}
	return err
}

// closeHeadless ends a read: the plugin is asked to close the session, and the session leaves the index, which stops its sink. The plugin is asked whatever the read made of its session, since the reply to the creation
// may have been lost after the plugin made it, and not with the context of the read, which is over when the caller gives up or the time runs out. A close that fails makes the read fail, with no result: the failure of the
// read comes first.
func (c *controller) closeHeadless(
	admitted context.Context, stream *pluginStream, s *session, result *hostlogs.HeadlessResult, readErr error,
) (*hostlogs.HeadlessResult, error) {
	closeErr := closeAtPlugin(admitted, stream.provider, s)
	c.release(s)
	if closeErr == nil {
		return result, readErr
	}
	c.logger.Errorw(admitted, "log session cleanup failed", "sessionID", s.id, "errorClass", telemetryutil.ErrorClass(closeErr))
	cleanup := resourcev2.NewError("INTERNAL", "Log session cleanup failed.")
	if readErr == nil {
		return nil, cleanup
	}
	return nil, errors.Join(readErr, cleanup)
}
