package resource

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a plugin reads of another's connection leaves the host without its write-only values, by the same schema and the
// same rules as a check's reading of a body.

// Withheld is records of one type as they may be lent, with the schema read once for them all. A type whose schema marks
// nothing, or whose plugin resolves no schemas, is lent as it is. Where the schema marks a place, the body is lent only as far as the host can take the
// values out: a record it cannot admit whole has an empty body. It reports whether the schema marks any place, and fails
// while the schema cannot be read. Without records it answers that report alone. The records given are changed.
func (c *controller) Withheld(
	ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ, representation string, records []resourcev2.Record,
) ([]resourcev2.Record, bool, error) {
	notRead := resourcev2.NewError(sourceReadUnavailableCode, "The schema of this type is not read, so what it may show is not known. Try again.")
	catalog, err := c.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, false, err
	}
	at := typeIndex(&catalog, typ)
	if at < 0 {
		return nil, false, notRead
	}
	format := slices.IndexFunc(catalog.Types[at].Representations, func(r resourcev2.Representation) bool { return r.ID == representation })
	if format < 0 {
		return nil, false, notRead
	}
	schema, err := c.readCheckSchema(ctx, pluginID, resourcev2.SchemaRequest{
		Route: route, Type: typ,
		Target: resourcev2.SchemaTarget{Representation: &catalog.Types[at].Representations[format], Auxiliary: nil},
	})
	if err != nil {
		// A plugin that resolves no schemas marks nothing. For any other, a schema that did not come is not known.
		if !c.resolvesSchemas(ctx, pluginID) {
			return records, false, nil
		}
		return nil, false, notRead
	}
	if !schema.places.Everything && len(schema.places.Paths) == 0 {
		return records, false, nil
	}
	for i := range records {
		records[i].Derived = nil
		records[i].Body = schema.lend(ctx, records[i])
	}
	return records, true, ctx.Err()
}

// lend is the body of a record with every marked value taken out, or an empty object where that cannot be done.
func (s checkSchema) lend(ctx context.Context, record resourcev2.Record) resourcev2.Value {
	var none resourcev2.Value
	none.Kind, none.Map = packedSourceMapKind, map[string]resourcev2.Value{}
	if s.document == nil || record.Coverage.Kind != readCoverageComplete || record.Body.Kind == "" {
		return none
	}
	body, err := resourcecatalog.WithoutRefusedNulls(ctx, s.document, record.Body, resourcecatalog.DefaultPolicy())
	if err != nil {
		return none
	}
	admission, err := resourcecatalog.Admit(ctx, s.document, body, record.Coverage, resourcecatalog.DefaultPolicy())
	if err != nil || !s.admits(admission) {
		return none
	}
	withheld, ok := resourcecatalog.Withhold(body, s.places)
	if !ok {
		return none
	}
	return withheld
}
