package graphquery

import (
	"context"
	"errors"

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
	var asked options
	for _, option := range opts {
		option(&asked)
	}
	c, err := h.openFor(ctx, OperationCatalog, principal, request.Target, opts)
	var none noRecordError
	if errors.As(err, &none) {
		// What can link to a type is what types declare, which a connection the history holds nothing of says like any other.
		return c.unrecordedCatalog(ctx, request, asked.typesOf, none.words)
	}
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
	linked, err := c.linkedTypes(ctx, request.Target, request.Type, asked.typesOf)
	if err != nil {
		return CatalogResult{}, err
	}
	return CatalogResult{
		Page: page, Types: entriesOf(out.Types), Relationships: entriesOf(out.Relationships), LabelKeys: entriesOf(out.LabelKeys), KeyKinds: c.keyKinds(ctx),
		LinkedTypes: linked,
	}, nil
}

// unrecordedCatalog answers [CatalogRequest.Type] of a connection that the history holds nothing of: an empty catalog with the types that can link to it, for a caller that is told of any.
// A window that follows no link (the page of a browser) asks too, for every list it shows, and gets the empty catalog alone, which is what it gets once something is recorded.
// Where no type is asked about, or a caller other than a window is told of none, the answer is `none`.
func (c *call) unrecordedCatalog(ctx context.Context, request CatalogRequest, of string, none error) (CatalogResult, error) {
	linked, err := c.linkedTypes(ctx, request.Target, request.Type, of)
	if err != nil {
		return CatalogResult{}, err
	}
	if linked == nil && (request.Type == "" || c.principal.Kind() != invocation.KindWindow) {
		return CatalogResult{}, none
	}
	// The history was asked nothing, so there is nothing of it to tell.
	var coverage graphhistory.Coverage
	var truncation graphhistory.Truncation
	page, err := c.pageOf("", coverage, truncation, "")
	if err != nil {
		return CatalogResult{}, err
	}
	return CatalogResult{
		Page: page, Types: []CatalogEntry{}, Relationships: []CatalogEntry{}, LabelKeys: []CatalogEntry{}, KeyKinds: c.keyKinds(ctx), LinkedTypes: linked,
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
