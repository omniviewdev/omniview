package graphquery

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// Catalog lists the resource types, relationships and label keys that what the caller may read holds, with counts, for completion and filters. A type the
// connection does not observe is not listed, and nothing of it is counted.
func (h *Hub) Catalog(ctx context.Context, principal invocation.Principal, request CatalogRequest, opts ...Option) (CatalogResult, error) {
	if err := ValidateTarget(request.Target, TargetOptional); err != nil {
		return CatalogResult{}, err
	}
	if request.Type != "" && (request.Target.Route.Connection == "" || len(request.Type) > maxTypeName) {
		return CatalogResult{}, Invalid("Name the connection of the type, and a type of at most 256 bytes.")
	}
	c, err := h.open(ctx, OperationCatalog, principal, request.Target, opts)
	if err != nil {
		return CatalogResult{}, err
	}
	out, err := h.reader.Catalog(ctx, graphhistory.CatalogQuery{Allow: c.reach.Allow()})
	if err != nil {
		return CatalogResult{}, c.words(ctx, err)
	}
	if err = checkBounds(max(len(out.Types), len(out.Relationships), len(out.LabelKeys)), MaxCatalogEntries, out.Coverage, c.reach.Allow()); err != nil {
		return CatalogResult{}, err
	}
	if err = checkCatalogTypes(out.Types, c.reach.Allow()); err != nil {
		return CatalogResult{}, err
	}
	page, err := c.pageOf("", out.Coverage, out.Truncation, out.Settled)
	if err != nil {
		return CatalogResult{}, err
	}
	var asked options
	for _, option := range opts {
		option(&asked)
	}
	linked, err := c.linkedTypes(ctx, request.Target, request.Type, asked.typesOf)
	if err != nil {
		return CatalogResult{}, err
	}
	return CatalogResult{
		Page: page, Types: entriesOf(out.Types), Relationships: entriesOf(out.Relationships), LabelKeys: entriesOf(out.LabelKeys), KeyKinds: c.keyKinds(ctx),
		LinkedTypes: linked,
	}, nil
}

// maxTypeName bounds the name of the type a catalog is asked about.
const maxTypeName = 256

// keyKinds lists the kinds of key that the catalogs of the connections the call may read declare. Reach decides before anything is listed: a kind that no connection of the reach names is
// not in the answer, whatever the host holds, and nothing is counted. Only a window or the host is told of keys, as only they follow links.
func (c *call) keyKinds(ctx context.Context) []KeyKind {
	src := c.hub.links
	if src == nil || !c.hub.linkCaller(ctx, c.principal) || !c.hub.gate.Active() {
		return nil
	}
	return src.Kinds(c.readableCatalogs())
}

// readableCatalogs limits both the list of key kinds and a lookup by name to the connections of this call.
func (c *call) readableCatalogs() []access.Key {
	var allowed []access.Key
	for _, connection := range c.reach.Connections() {
		if readsReason(connection.Reason) {
			allowed = append(allowed, connection.Key)
		}
	}
	return allowed
}

func entriesOf(entries []graphhistory.CatalogEntry) []CatalogEntry {
	listed := make([]CatalogEntry, len(entries))
	for i, entry := range entries {
		listed[i] = CatalogEntry{Name: entry.Name, Count: entry.Count}
	}
	return listed
}
