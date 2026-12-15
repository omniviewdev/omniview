package graphquery

import (
	"context"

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
	return CatalogResult{Page: page, Types: entriesOf(out.Types), Relationships: entriesOf(out.Relationships), LabelKeys: entriesOf(out.LabelKeys)}, nil
}

func entriesOf(entries []graphhistory.CatalogEntry) []CatalogEntry {
	listed := make([]CatalogEntry, len(entries))
	for i, entry := range entries {
		listed[i] = CatalogEntry{Name: entry.Name, Count: entry.Count}
	}
	return listed
}
