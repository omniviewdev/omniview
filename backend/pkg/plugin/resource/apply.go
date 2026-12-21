package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunApply is the native execution lane of the host's apply. It does not route through public Mutate: the hub asks the person with the change list
// and records the run, and this controller reads the stored object and sends the one fenced update.
func (c *controller) RunApply(ctx context.Context, pluginID string, input actions.ApplyRequest) (sdkactivity.Record, error) {
	return c.RunNativeApply(ctx, pluginID, input, func(ctx context.Context, request resourcev2.MutationRequest) (actions.ApplyPlan, error) {
		return c.prepareApply(ctx, pluginID, request)
	})
}

// Preview routes the host's apply to its own preview, which reads the stored object and diffs it. Every other action is the hub's preview.
func (c *controller) Preview(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (sdkaction.Preview, actions.ActionObservation, error) {
	if request.Action != actions.ApplyActionID {
		return c.Hub.Preview(ctx, pluginID, request)
	}
	preview, err := c.PreviewNativeApply(ctx, pluginID, request, func(ctx context.Context, request resourcev2.MutationRequest) (actions.ApplyPlan, error) {
		return c.prepareApply(ctx, pluginID, request)
	})
	var none actions.ActionObservation
	return preview, none, err
}

// prepareApply admits the update capability of the catalog and reads the whole stored object at the expected revision. It refuses, before anyone is
// asked: a type that cannot be read and updated, a projection of the object, an object with no revision to fence the write, and a stale revision.
func (c *controller) prepareApply(ctx context.Context, pluginID string, request resourcev2.MutationRequest) (_ actions.ApplyPlan, retErr error) {
	provider, generation, ctx, release, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	defer func() {
		if retErr != nil {
			release()
		}
	}()
	mutator, writes := provider.(resourcev2.Mutator)
	getter, reads := provider.(resourcev2.Getter)
	if !writes || !reads {
		return actions.ApplyPlan{}, resourcev2.NewError("UNSUPPORTED", "Apply is not supported for this resource.")
	}
	source := actionCatalogSource{ctrl: c, plugin: pluginID, route: request.Route, provider: provider, admission: captureCatalogAdmission(ctx, generation)}
	var stamp actions.Stamp
	ctx, descriptor, err := c.admitMutation(ctx, source, request, &stamp)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	stored, err := c.readApplyBase(ctx, source, getter, descriptor, request)
	if err != nil {
		return actions.ApplyPlan{}, err
	}
	if err = source.checkStamp(ctx, stamp); err != nil {
		return actions.ApplyPlan{}, err
	}
	verified := descriptor
	return actions.ApplyPlan{
		Context: ctx, Lifetime: generation.ctx, Generation: generation.generationID, Digest: digest, DisplayName: descriptor.DisplayName,
		Revision: stamp.Changes, Stored: stored.Body, Sensitive: descriptor.History != nil && descriptor.History.Sensitive,
		Recheck: func(ctx context.Context) error {
			current, recheckErr := recheckDelete(ctx, source, stamp, digest, request)
			verified = current
			return recheckErr
		},
		Dispatch: func(ctx context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
			return c.dispatchMutation(ctx, source, mutator, request, verified)
		},
		Release: release,
	}, nil
}

// readApplyBase reads the object an apply replaces, as the caller, in the type's whole representation. The answer must be the whole object at the
// expected revision: the host never diffs or fences against a projection, and never lets a write over a newer object through.
func (c *controller) readApplyBase(ctx context.Context, source actionCatalogSource, getter resourcev2.Getter, descriptor resourcev2.ResourceType, mutation resourcev2.MutationRequest) (resourcev2.Record, error) {
	var none resourcev2.Record
	representation := deleteRepresentation(descriptor)
	if representation == "" {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs a resource type with one whole representation.")
	}
	request := resourcev2.GetRequest{Route: mutation.Route, Reference: mutation.Reference, Representation: representation}
	ctx, err := c.admit(ctx, "resource.Get", referenceTarget(source.plugin, request.Route, request.Reference))
	if err != nil {
		return none, err
	}
	target, err := exactReadTarget(request, descriptor)
	if err != nil {
		return none, err
	}
	if ctx, err = c.boundary.Reauthorize(ctx, referenceQueryTarget(source.plugin, target, request.Reference)); err != nil {
		return none, err
	}
	if err = source.current(ctx); err != nil {
		return none, err
	}
	stored, err := getter.Get(ctx, request)
	if err != nil {
		return none, err
	}
	if err = invocation.Recheck(ctx); err != nil {
		return none, err
	}
	if err = source.current(ctx); err != nil {
		return none, err
	}
	if err = resourcev2.ValidateOperationResult(request, stored, descriptor); err != nil {
		return none, err
	}
	if stored.Coverage.Kind != readCoverageComplete {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs the whole stored object, and the plugin returned part of it.")
	}
	if stored.SourceRevision == nil {
		return none, resourcev2.NewError("UNSUPPORTED", "Apply needs a resource that reports its revision.")
	}
	if *stored.SourceRevision != *mutation.ExpectedRevision {
		return none, resourcev2.NewError("CONFLICT", "The resource changed since it was read.")
	}
	return stored, nil
}
