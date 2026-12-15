package resource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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
	catalog, err := provider.Catalog(ctx, resourcev2.CatalogRequest{Route: first.Route, Refresh: false})
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	var stamp actions.Stamp
	address := first.Reference.Address
	ctx, descriptor, err := c.admitBoundOperationCatalog(ctx, pluginID, generation, first.Route, catalog, address.Authority, address.Provider, first, expected, &stamp)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	digest, err := deleteDescriptorDigest(descriptor)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	evidence, err := c.prepareDeleteEvidence(ctx, source, catalog, descriptor, requests)
	if err != nil {
		return actions.NativeDeletePlan{}, err
	}
	if err = source.checkStamp(ctx, stamp); err != nil {
		return actions.NativeDeletePlan{}, err
	}
	return actions.NativeDeletePlan{
		Context: ctx, Lifetime: generation.ctx, Generation: generation.generationID, Digest: digest, Revision: stamp.Changes, Evidence: evidence,
		Recheck: func(ctx context.Context) error {
			return c.recheckDeleteBatch(ctx, source, stamp, digest, requests)
		},
		Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, commit actions.DeleteDispatchGate) (resourcev2.ResourceReference, error) {
			return c.dispatchBatchDelete(ctx, source, mutator, stamp, digest, request, commit)
		},
		Release: release,
	}, nil
}

func (c *controller) prepareDeleteEvidence(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType, requests []resourcev2.MutationRequest) ([]*actions.DeleteEvidence, error) {
	relationshipObservation, err := deleteRelationshipObservation(ctx, source, catalog, descriptor)
	if err != nil {
		return nil, err
	}
	evidence := make([]*actions.DeleteEvidence, len(requests))
	for i, request := range requests {
		// All targets share native authority and type, but catalog scope and
		// invocation policy must still admit each exact object separately.
		child := ctx
		if i != 0 {
			child, err = c.admit(ctx, "resource.Mutate", mutationTarget(source.plugin, request))
			if err != nil {
				return nil, err
			}
			if _, err = resourcev2.AdmitCatalogOperation(catalog, request); err != nil {
				return nil, err
			}
		}
		child, err = c.reauthorizeDeleteScope(child, source, request, descriptor)
		if err != nil {
			return nil, err
		}
		preview, previewErr := c.readDeleteEvidence(child, source, catalog, descriptor, request, relationshipObservation)
		if previewErr != nil {
			return nil, previewErr
		}
		if preview.Propagation != "" || len(preview.Finalizers)+len(preview.Dependents)+len(preview.Warnings) > 0 {
			evidence[i] = &preview
		}
	}
	return evidence, nil
}

// Optional relationship discovery uses its ordinary admission path but must
// never acquire a replacement epoch while previewing this exact mutation.
func deleteRelationshipObservation(ctx context.Context, source actionCatalogSource, catalog resourcev2.Catalog, descriptor resourcev2.ResourceType) (Observation, error) {
	var absent Observation
	if _, ok := source.provider.(resourcev2.RelationshipProvider); !ok || slices.Contains(descriptor.Links, deleteDependentLink) {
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

func (c *controller) recheckDeleteBatch(ctx context.Context, source actionCatalogSource, stamp actions.Stamp, digest string, requests []resourcev2.MutationRequest) error {
	ctx = context.WithValue(ctx, sourceEpochKey{}, source.admission.epoch)
	ctx = resourcev2.WithCatalogRevision(ctx, stamp.Revision)
	if err := invocation.Recheck(ctx); err != nil {
		return err
	}
	catalog, err := currentDeleteCatalog(ctx, source, stamp)
	if err != nil {
		return err
	}
	descriptor, err := verifyDeleteDescriptor(catalog, digest, requests[0])
	if err != nil {
		return err
	}
	for _, request := range requests {
		child, admitErr := c.admit(ctx, "resource.Mutate", mutationTarget(source.plugin, request))
		if admitErr != nil {
			return admitErr
		}
		if _, err = resourcev2.AdmitCatalogOperation(catalog, request); err != nil {
			return err
		}
		child, err = c.reauthorizeDeleteScope(child, source, request, descriptor)
		if err != nil {
			return err
		}
		if _, err = c.observeDeleteRecord(child, source, catalog, descriptor, request); err != nil && !errors.Is(err, errDeleteReadRefused) {
			return err
		}
	}
	return source.checkStamp(ctx, stamp)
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
	ctx = resourcev2.WithCatalogRevision(ctx, stamp.Revision)
	descriptor, err := recheckDelete(ctx, source, stamp, digest, request)
	if err != nil {
		return reference, err
	}
	ctx, err = c.reauthorizeDeleteScope(ctx, source, request, descriptor)
	if err != nil {
		return reference, err
	}
	if err = commit(ctx, func() error { return source.checkStamp(ctx, stamp) }); err != nil {
		return reference, err
	}
	record, err := c.dispatchMutation(ctx, source, mutator, request, descriptor)
	return record.Reference, err
}
