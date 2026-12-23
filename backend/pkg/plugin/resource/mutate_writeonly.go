package resource

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	// mutationUpdate is the operation of a public mutation that changes a stored object.
	mutationUpdate  = "update"
	mutateUnchecked = "The stored object could not be read whole with its revision, so this write cannot be checked."
)

// guardWriteOnly holds a public update to the rule of the host's apply (see [actions.WriteOnlyRefusal]). A type whose
// schema marks no write-only place is sent as it is. Of one that marks a place, the stored object is read as the caller,
// and the request that is answered is fenced to the revision that was checked. What cannot be checked is refused.
func (c *controller) guardWriteOnly(ctx context.Context, source actionCatalogSource, generation *pluginState, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest) (resourcev2.MutationRequest, error) {
	stamp, err := source.stamp(ctx)
	if err != nil {
		return request, err
	}
	places, err := c.markedPlaces(ctx, source, generation, descriptor, request)
	if err != nil || !places.Root().Within() {
		return request, err
	}
	getter, ok := source.provider.(resourcev2.Getter)
	if !ok {
		return request, resourcev2.NewError("UNSUPPORTED", mutateUnchecked)
	}
	stored, err := c.readApplyBase(ctx, source, getter, descriptor, request)
	if err != nil {
		code := resourcev2.ErrorCode(err)
		if code == applyConflictCode || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return request, err
		}
		return request, resourcev2.NewError(code, mutateUnchecked)
	}
	if err = source.checkStamp(ctx, stamp); err != nil {
		return request, err
	}
	if refusal := actions.WriteOnlyRefusal(places, stored.Body, request.Patch); refusal != "" {
		return request, resourcev2.NewError("INVALID_REQUEST", refusal)
	}
	request.ExpectedRevision = stored.SourceRevision
	return request, nil
}

// markedPlaces is the write-only places of the representation that the object is read in, or of the first of its type's
// representations that marks one when the type names no whole one. The schema is read as the host: the marks are metadata
// of the type, and a caller that may not read schemas is refused no update of a type that marks nothing.
func (c *controller) markedPlaces(ctx context.Context, source actionCatalogSource, generation *pluginState, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest) (resourcecatalog.WriteOnly, error) {
	var places resourcecatalog.WriteOnly
	host, whole := invocation.HostContext(ctx), deleteRepresentation(descriptor)
	for _, representation := range descriptor.Representations {
		if whole != "" && representation.ID != whole {
			continue
		}
		schema, withheld := c.applySchema(host, source.plugin, source.provider, generation, request, representation)
		var err error
		if places, err = c.writeOnlyOf(host, source.plugin, request, representation, schema, withheld); err != nil || places.Root().Within() {
			return places, err
		}
	}
	return places, nil
}
