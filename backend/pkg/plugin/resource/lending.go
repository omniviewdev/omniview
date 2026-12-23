package resource

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a plugin reads of another's connection leaves the host without its write-only values, by the same schema and the
// same rules as a check's reading of a body.

// Withheld is records of one type as they may be lent, with the schema read once for them all. A type whose schema marks
// nothing, or whose plugin resolves no schemas, is lent as it is. Where the schema marks a place, the body is lent only as far as the host can take the
// values out: a record it cannot admit whole has an empty body and says that it is partial, and a text that is itself a
// JSON object or array, which may be a copy of what was taken out, is withheld. It reports whether the schema marks any place, and fails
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
		if resourcecatalog.Permanent(err) {
			return nil, false, resourcev2.NewError(sourceReadUnavailableCode, "The schema of this type cannot be read, so what it may show is not known.")
		}
		return nil, false, notRead
	}
	if !schema.places.Everything && len(schema.places.Paths) == 0 {
		return records, false, nil
	}
	for i := range records {
		records[i].Derived = nil
		body, whole := schema.lend(ctx, records[i])
		records[i].Body = body
		if !whole {
			records[i].Coverage.Kind = "partial"
			records[i].Coverage.Reason = "The body is withheld: the values that may not be shown could not be told apart."
		}
	}
	return records, true, ctx.Err()
}

// lend is the body of a record with every marked value taken out, or an empty object, and false, where that cannot be
// done.
func (s checkSchema) lend(ctx context.Context, record resourcev2.Record) (resourcev2.Value, bool) {
	var none resourcev2.Value
	none.Kind, none.Map = packedSourceMapKind, map[string]resourcev2.Value{}
	if s.document == nil || record.Coverage.Kind != readCoverageComplete || record.Body.Kind == "" {
		return none, false
	}
	body, err := resourcecatalog.WithoutRefusedNulls(ctx, s.document, record.Body, resourcecatalog.DefaultPolicy())
	if err != nil {
		return none, false
	}
	admission, err := resourcecatalog.Admit(ctx, s.document, body, record.Coverage, resourcecatalog.DefaultPolicy())
	if err != nil || !s.admits(admission) {
		return none, false
	}
	withheld, ok := resourcecatalog.Withhold(body, s.places)
	if !ok {
		return none, false
	}
	return withoutTextCopies(withheld), true
}

// withoutTextCopies replaces every text of a value that is a JSON object or array: a copy of the object kept as text
// holds what the schema marks where no path of the schema leads. The value was admitted, which bounds its depth and size.
// The value given is not changed.
func withoutTextCopies(value resourcev2.Value) resourcev2.Value {
	if text := strings.TrimSpace(value.String); len(text) > 1 && (text[0] == '{' || text[0] == '[') && json.Valid([]byte(text)) {
		value.String = resourcecatalog.Withheld
	}
	if value.List != nil {
		list := make([]resourcev2.Value, len(value.List))
		for i, item := range value.List {
			list[i] = withoutTextCopies(item)
		}
		value.List = list
	}
	if value.Map != nil {
		members := make(map[string]resourcev2.Value, len(value.Map))
		for name, member := range value.Map {
			members[name] = withoutTextCopies(member)
		}
		value.Map = members
	}
	return value
}
