package graphquery

import (
	"context"
	"slices"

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
	return CatalogResult{Page: page, Types: entriesOf(out.Types), Relationships: entriesOf(out.Relationships), LabelKeys: entriesOf(out.LabelKeys), KeyKinds: c.keyKinds()}, nil
}

// keyKinds lists the kinds of key that the catalogs of the connections the call may read declare. Reach decides before anything is listed: a kind that no connection of the reach names is
// not in the answer, whatever the host holds, and nothing is counted. Only a window or the host is told of keys, as only they follow links.
func (c *call) keyKinds() []KeyKind {
	src := c.hub.links
	if src == nil || !linksFor(c.principal.Kind()) || !c.hub.gate.Active() {
		return nil
	}
	var listed []KeyKind
	for _, kind := range src.Kinds() {
		if !slices.ContainsFunc(kind.Connections, c.readsConnection) {
			continue
		}
		listed = append(listed, KeyKind{Name: kind.Name, Cardinality: kind.Cardinality, Strength: kind.Strength, Sensitive: src.Sensitive(kind.Name)})
	}
	return listed
}

// readsConnection says whether the reach of the call reads the connection as far as its keys go (see [readsReason]).
func (c *call) readsConnection(key access.Key) bool {
	for _, connection := range c.reach.Connections() {
		if connection.Key == key {
			return readsReason(connection.Reason)
		}
	}
	return false
}

func entriesOf(entries []graphhistory.CatalogEntry) []CatalogEntry {
	listed := make([]CatalogEntry, len(entries))
	for i, entry := range entries {
		listed[i] = CatalogEntry{Name: entry.Name, Count: entry.Count}
	}
	return listed
}
