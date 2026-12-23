package resource

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// AgentWriteOnlySentence is what an agent is told of an update of a type that has write-only values. It may not read the
// stored object inside its update, so the host cannot check one.
const AgentWriteOnlySentence = "This type has write-only values, so an agent cannot update it."

// ErrAgentWriteOnly refuses such an update.
var ErrAgentWriteOnly = resourcev2.NewError(forbiddenCode, AgentWriteOnlySentence)

var errSchemaMoved = resourcev2.NewError(scopeCodeResetRequired, "The schema changed while this write was checked. Read the object again.")

const (
	// mutationUpdate is the operation of a public mutation that changes a stored object.
	mutationUpdate  = "update"
	mutateUnchecked = "The stored object could not be read whole with its revision, so this write cannot be checked."
)

// schemaSeen is one observation of a schema that a write was cleared by.
type schemaSeen struct {
	admitted    schemaTargetAdmission
	observation string
}

// KnowsWriteOnly says that a read of the type's schema marked a value write-only, for the catalog that the connection
// has now. Where a reading marked one, the plugin is asked for that catalog, so an old mark refuses nothing that a newer
// catalog allows. False is also what is not known, and what a plugin does not answer within [routeBindingTimeout]: an
// agent's request, which this runs under, may have no deadline.
func (c *controller) KnowsWriteOnly(ctx context.Context, pluginID, connection, typ string) bool {
	marked := func() bool {
		writeOnly, _, known := c.readMarks(pluginID, connection, typ)
		return known && writeOnly.Root().Within()
	}
	if !marked() {
		return false
	}
	// The read makes the answer the route's catalog, which drops the marks of another.
	read, cancel := context.WithTimeout(invocation.HostContext(ctx), routeBindingTimeout)
	defer cancel()
	_, err := c.Catalog(read, pluginID, resourcev2.CatalogRequest{Route: resourcev2.AccessRoute{Connection: connection}, Refresh: false})
	return err == nil && marked()
}

// guardWriteOnly holds a public update to the rule of the host's apply (see [actions.WriteOnlyRefusal]). A type whose
// schema marks no write-only place is sent as it is. Of one that marks a place, the stored object is read as the caller,
// and the request that is answered is fenced to the revision that was checked. What cannot be checked is refused.
// admitted is the stamp of the mutation's admission. The fence that is answered says that what cleared the write still
// holds: it waits for nothing and asks the plugin for nothing, and belongs right before the dispatch.
func (c *controller) guardWriteOnly(ctx context.Context, source actionCatalogSource, generation *pluginState, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest, admitted actions.Stamp) (resourcev2.MutationRequest, func() error, error) {
	var seen []schemaSeen
	places, err := c.markedPlaces(ctx, source, generation, descriptor, request, &seen)
	if err != nil {
		return request, nil, err
	}
	marked := places.Root().Within()
	if marked {
		if request, err = c.checkStored(ctx, source, descriptor, request, places); err != nil {
			return request, nil, err
		}
	}
	route := request.Route
	return request, func() error {
		// The host saving an authority stops only a write of a marked type.
		check := source.sameCatalog
		if marked {
			check = source.checkStamp
		}
		if moved := check(ctx, admitted); moved != nil {
			return moved
		}
		return c.checkSchemasSeen(ctx, source.plugin, generation, route, seen)
	}, nil
}

// checkSchemasSeen says that each observation is still its schema's current one.
func (c *controller) checkSchemasSeen(ctx context.Context, pluginID string, generation *pluginState, route resourcev2.AccessRoute, seen []schemaSeen) error {
	for _, read := range seen {
		if err := c.checkSchemaDelivery(ctx, pluginID, generation, route, read.admitted, read.observation); err != nil {
			return err
		}
	}
	return nil
}

// checkStored holds the update of a type that marks a place to what is stored.
func (c *controller) checkStored(ctx context.Context, source actionCatalogSource, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest, places resourcecatalog.WriteOnly) (resourcev2.MutationRequest, error) {
	if invoked, ok := invocation.FromContext(ctx); ok && invoked.Principal().Kind() == invocation.KindAgent {
		return request, ErrAgentWriteOnly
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
	if refusal := actions.WriteOnlyRefusal(places, stored.Body, request.Patch); refusal != "" {
		return request, resourcev2.NewError("INVALID_REQUEST", refusal)
	}
	request.ExpectedRevision = stored.SourceRevision
	return request, nil
}

// markedPlaces is the write-only places of the representation that the object is read in, or of the first of its type's
// representations that marks one when the type names no whole one. The schema is read as the host: the marks are metadata
// of the type, and a caller that may not read schemas is refused no update of a type that marks nothing.
func (c *controller) markedPlaces(ctx context.Context, source actionCatalogSource, generation *pluginState, descriptor resourcev2.ResourceType, request resourcev2.MutationRequest, seen *[]schemaSeen) (resourcecatalog.WriteOnly, error) {
	var places resourcecatalog.WriteOnly
	host, whole := invocation.HostContext(ctx), deleteRepresentation(descriptor)
	for _, representation := range descriptor.Representations {
		if whole != "" && representation.ID != whole {
			continue
		}
		schema, withheld, cause := c.applySchema(host, source.plugin, source.provider, generation, request, representation, seen)
		var err error
		if places, err = c.writeOnlyOf(host, source.plugin, request, representation, schema, withheld, cause); err != nil || places.Root().Within() {
			return places, err
		}
	}
	return places, nil
}
