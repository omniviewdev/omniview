package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// RunDeleteBatch is the native execution lane for the reserved delete builtin.
// It does not route through public Mutate, which retains its own protection.
func (c *controller) RunDeleteBatch(ctx context.Context, pluginID string, input actions.DeleteBatchRequest) (actions.DeleteBatchResult, error) {
	return c.RunNativeDeleteBatch(ctx, pluginID, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (actions.NativeDeletePlan, error) {
		return c.prepareDeleteBatch(ctx, pluginID, requests)
	})
}

func mutationTarget(pluginID string, request resourcev2.MutationRequest) invocation.Target {
	target := referenceTarget(pluginID, request.Route, request.Reference)
	target.Action = request.Operation
	return target
}

func (c *controller) prepareDeleteBatch(ctx context.Context, pluginID string, requests []resourcev2.MutationRequest) (_ actions.NativeDeletePlan, retErr error) {
	first := requests[0]
	if err := (actionHost{c}).ConnectionMoved(pluginID, first.Route.Connection); err != nil {
		return actions.NativeDeletePlan{}, err
	}
	provider, generation, ctx, release, err := c.operationGeneration(ctx, pluginID, first.Route)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	defer func() {
		if retErr != nil {
			release()
		}
	}()
	mutator, ok := provider.(resourcev2.Mutator)
	if !ok {
		return actions.NativeDeletePlan{}, resourcev2.NewError("UNSUPPORTED", "Deletion is not supported.")
	}
	source := actionCatalogSource{ctrl: c, plugin: pluginID, route: first.Route, provider: provider, admission: captureCatalogAdmission(ctx, generation)}
	expected, err := mutationCatalogExpectation(ctx, source)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	defer c.beginCatalogRead()()
	catalog, read, err := c.askCatalog(ctx, provider, resourcev2.CatalogRequest{Route: first.Route, Refresh: false})
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	var stamp actions.Stamp
	unread := ctx
	address := first.Reference.Address
	ctx, descriptor, err := c.admitBoundOperationCatalog(ctx, pluginID, generation, first.Route, catalog, read, address.Authority, address.Provider, first, expected, &stamp)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	// Where the yes came with the call no question follows, and each target is read right before its own DELETE instead.
	review := actions.DeleteRecheck{Evidence: make([]*actions.DeleteEvidence, len(requests)), Lost: nil}
	if !actions.YesHolds(ctx, digest) {
		if review, err = c.prepareDeleteEvidence(ctx, source, catalog, descriptor, requests, false); err != nil {
			return actions.NativeDeletePlan{}, err
		}
		// No question is asked about a target that is already gone or replaced.
		for i := range requests {
			if review.Lost[i] != nil {
				return actions.NativeDeletePlan{}, review.Lost[i]
			}
		}
	}
	if err = source.checkStamp(ctx, stamp); err != nil {
		return actions.NativeDeletePlan{}, err
	}
	return actions.NativeDeletePlan{
		// Each target is read and sent under the revision that offers it then.
		Context: unread, Lifetime: generation.ctx, Generation: generation.generationID, Digest: digest, DisplayName: descriptor.DisplayName, DeletesContents: descriptor.DeletesContents, Revision: stamp.Changes, Evidence: review.Evidence,
		TypeName: func(typ string) string {
			for _, declared := range catalog.Types {
				if declared.Type == typ && declared.DisplayName != "" {
					return declared.DisplayName
				}
			}
			return typ
		},
		Lost: func() bool { return c.connectionLost(pluginID, first.Route.Connection) },
		Recheck: func(ctx context.Context, place int) (actions.DeleteRecheck, error) {
			return c.recheckDeleteTarget(ctx, source, stamp, digest, requests[place])
		},
		Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, commit actions.DeleteDispatchGate) (resourcev2.ResourceReference, error) {
			return c.dispatchBatchDelete(ctx, source, mutator, stamp, digest, request, commit)
		},
		Release: release,
	}, nil
}

func (c *controller) prepareDeleteEvidence(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, requests []resourcev2.MutationRequest, forSend bool) (actions.DeleteRecheck, error) {
	var none actions.DeleteRecheck
	relationshipObservation, err := deleteRelationshipObservation(ctx, source, catalog, descriptor)
	if err != nil {
		return none, err
	}
	for i, request := range requests {
		// All targets share native authority and type, but catalog scope and
		// invocation policy must still admit each exact object separately.
		child := ctx
		if i != 0 {
			child, err = c.admit(ctx, "resource.Mutate", mutationTarget(source.plugin, request))
			if err != nil {
				return none, err
			}
			if _, err = resourcev2.AdmitCatalogOperation(catalog, request); err != nil {
				return none, err
			}
		}
		if _, err = c.reauthorizeDeleteScope(child, source, request, descriptor); err != nil {
			return none, err
		}
	}
	// Mutation admission is mandatory even when the optional reads run out of time. Each read has its own admission as the caller.
	review := deleteReview{source: source, catalog: catalog, descriptor: descriptor, observation: relationshipObservation, forSend: forSend}
	return review.read(ctx, requests)
}

// Optional relationship discovery uses its ordinary admission path but must
// never acquire a replacement epoch while previewing this exact mutation.
func deleteRelationshipObservation(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType) (Observation, error) {
	var absent Observation
	if !offersRelationships(source) {
		return absent, nil
	}
	if observed, ok := ctx.Value(observationKey{}).(Observation); ok {
		return observed, nil
	}
	encoded, err := json.Marshal(catalog)
	if err != nil {
		return absent, resourcev2.NewError("PROVIDER_ERROR", "The provider catalog cannot be retained for deletion review.")
	}
	return Observation{admission: source.admission, plugin: source.plugin, route: source.route, digest: sha256.Sum256(encoded), discovery: nil}, nil
}

// recheckDeleteTarget reads one target again right before its DELETE, for the host to compare with what its question showed of it.
func (c *controller) recheckDeleteTarget(ctx context.Context, source actionCatalogSource, stamp actions.Stamp, digest string, request resourcev2.MutationRequest) (actions.DeleteRecheck, error) {
	var none actions.DeleteRecheck
	ctx = context.WithValue(ctx, sourceEpochKey{}, source.admission.epoch)
	now, err := c.offeredAgain(ctx, source, stamp, digest, request)
	if err != nil {
		return none, err
	}
	review, err := c.readDeleteTarget(ctx, source, now, request)
	// A plugin answers a read under a catalog of before with the class of an object that was replaced.
	replaced := resourcev2.ErrorCode(err) == scopeCodeResetRequired || err == nil && resourcev2.ErrorCode(review.Lost[0]) == scopeCodeResetRequired
	if !replaced && (err != nil || source.checkStamp(ctx, now.stamp) == nil) {
		return review, err
	}
	again, lookErr := c.offeredAgain(ctx, source, stamp, digest, request)
	if lookErr != nil {
		return none, lookErr
	}
	if replaced && again.stamp.Revision != now.stamp.Revision {
		return c.readDeleteTarget(ctx, source, again, request)
	}
	return review, err
}

// readDeleteTarget reads one target as now offers its deletion.
func (c *controller) readDeleteTarget(ctx context.Context, source actionCatalogSource, now offered, request resourcev2.MutationRequest) (actions.DeleteRecheck, error) {
	var none actions.DeleteRecheck
	ctx = resourcev2.WithCatalogRevision(ctx, now.stamp.Revision)
	// The review admits every target after the first, as before the question.
	ctx, err := c.admit(ctx, "resource.Mutate", mutationTarget(source.plugin, request))
	if err != nil {
		return none, err
	}
	if _, err = resourcev2.AdmitCatalogOperation(now.catalog, request); err != nil {
		return none, err
	}
	return c.prepareDeleteEvidence(ctx, source, now.catalog, now.descriptor, []resourcev2.MutationRequest{request}, true)
}

func (c *controller) reauthorizeDeleteScope(ctx context.Context, source actionCatalogSource, request resourcev2.MutationRequest, descriptor resourcev2.ResourceType) (context.Context, error) {
	scope, err := resourcev2.ScopeForAddress(request.Reference.Address, descriptor)
	if err != nil {
		return ctx, err
	}
	target := mutationTarget(source.plugin, request)
	target.Scope["query-scope"] = encodeInvocationQueryScope(scope)
	return c.boundary.Reauthorize(ctx, target)
}

func (c *controller) dispatchBatchDelete(ctx context.Context, source actionCatalogSource, mutator resourcev2.Mutator, stamp actions.Stamp, digest string, request resourcev2.MutationRequest, commit actions.DeleteDispatchGate) (_ resourcev2.ResourceReference, retErr error) {
	var reference resourcev2.ResourceReference
	ctx, err := c.admit(ctx, "resource.Mutate", mutationTarget(source.plugin, request))
	if err != nil {
		return reference, err
	}
	defer func() {
		if retErr != nil {
			finishResource(ctx, &retErr)
		}
	}()
	ctx = context.WithValue(ctx, sourceEpochKey{}, source.admission.epoch)
	unread := ctx
	now, err := c.offeredAgain(unread, source, stamp, digest, request)
	if err != nil {
		return reference, err
	}
	ctx = resourcev2.WithCatalogRevision(ctx, now.stamp.Revision)
	ctx, err = c.reauthorizeDeleteScope(ctx, source, request, now.descriptor)
	if err != nil {
		return reference, err
	}
	// Another target may have had the host take over a new catalog just now.
	var pass writegate.Pass
	if err = commit(ctx, func() error {
		if source.checkStamp(ctx, now.stamp) != nil {
			var moved error
			if now, moved = c.offeredAgain(unread, source, stamp, digest, request); moved != nil {
				return moved
			}
		}
		var refused error
		pass, refused = c.mayWrite(ctx, source.plugin, request.Route.Connection)
		return refused
	}); err != nil {
		return reference, err
	}
	ctx = resourcev2.WithCatalogRevision(ctx, now.stamp.Revision)
	record, err := c.dispatchOnceMore(ctx, unread, pass, source, mutator, now, request)
	return record.Reference, err
}
