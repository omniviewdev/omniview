package resource

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// NeverLent says that no other plugin is lent anything of a type: its history is sensitive, or it is hidden from agents.
// The broker of borrowed connections and the windows' lending both ask it, so that the two cannot differ.
func NeverLent(typ resourcev2.ResourceType) bool {
	return typ.History != nil && typ.History.Sensitive || typ.HiddenFromAgents()
}

// PluginLending is what the manifests of two plugins give one of the other, as the two are now.
type PluginLending struct {
	// Running says that both plugins run.
	Running bool
	// Requirement is what the borrower's manifest asks of the owner.
	Requirement config.ConnectionRequirement
	// Offered is what the owner's exports hold of it, met or not. It grants nothing.
	Offered config.ConnectionGrant
	// Grant is what the two give: a required connection whole or nothing, an optional one what is offered.
	Grant config.ConnectionGrant
	// Actions are the owner's actions that its exports name for others' fixes.
	Actions []string
}

type windowLenders struct {
	plugins func(contributor, owner string) PluginLending
	held    *controller
}

// NewLenders lends between the windows of plugins: plugins answers for the two manifests, and the catalog that the host
// holds for the owner's connection answers for the marks of a type. The controller must be the host's own; over any other
// no type is known.
func NewLenders(plugins func(contributor, owner string) PluginLending, ctrl Controller) access.Lenders {
	implementation, _ := ctrl.(*controller)
	return windowLenders{plugins: plugins, held: implementation}
}

// terms is what the two manifests say of one operation on a type. It says nothing of the type itself.
func (l PluginLending) terms(operation, typ string) access.Terms {
	return access.Terms{
		Running:  l.Running,
		Asked:    l.Requirement.Asks(operation, typ),
		Exported: l.Offered.Allows(operation, typ),
		Granted:  l.Grant.Allows(operation, typ),
		Listed:   false, NeverLent: false,
	}
}

// Terms is [access.Lenders.Terms].
func (l windowLenders) Terms(_ context.Context, contributor string, owner access.Key, operation string, types []string) ([]access.Terms, error) {
	lending := l.plugins(contributor, owner.Plugin)
	terms := make([]access.Terms, len(types))
	for i, typ := range types {
		terms[i] = lending.terms(operation, typ)
		if l.held != nil {
			declared, listed, known := l.held.heldDeclaration(owner.Plugin, owner.Connection, typ, true)
			terms[i].Listed, terms[i].NeverLent = known, listed && NeverLent(declared)
		}
	}
	return terms, nil
}

// What a plugin reads of another's connection leaves the host without its write-only values, by the same schema and the
// same rules as a check's reading of a body.

// Withheld is records of one type as they may be lent, with the schema read once for them all. A type whose schema marks
// nothing, or whose plugin resolves no schemas, is lent as it is. Where the schema marks a place, the body is lent only as far as the host can take the
// values out: a record it cannot admit whole has an empty body and says that it is partial, and a text that is itself a
// JSON object or array, plain or packed, which may be a copy of what was taken out, is withheld. It reports whether the schema marks any place, and fails
// while the schema cannot be read. Without records it answers that report alone. The records given are changed.
func (c *controller) Withheld(
	ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ, representation string, records []resourcev2.Record,
) ([]resourcev2.Record, bool, error) {
	schema, err := c.lendingSchema(ctx, pluginID, route, typ, representation)
	if err != nil {
		return nil, false, err
	}
	if schema == nil {
		return records, false, nil
	}
	schema.lendEach(ctx, records)
	return records, true, ctx.Err()
}

// lendingSchema is the schema that records of a type are withheld by, or nil where nothing is to be taken out of them. It asks the plugin for its catalog, so a reader that lends
// many times holds what it answered.
func (c *controller) lendingSchema(ctx context.Context, pluginID string, route resourcev2.AccessRoute, typ, representation string) (*checkSchema, error) {
	notRead := resourcev2.NewError(sourceReadUnavailableCode, "The schema of this type is not read, so what it may show is not known. Try again.")
	catalog, err := c.Catalog(ctx, pluginID, resourcev2.CatalogRequest{Route: route, Refresh: false})
	if err != nil {
		return nil, err
	}
	at := typeIndex(&catalog, typ)
	if at < 0 {
		return nil, notRead
	}
	format := slices.IndexFunc(catalog.Types[at].Representations, func(r resourcev2.Representation) bool { return r.ID == representation })
	if format < 0 {
		return nil, notRead
	}
	schema, err := c.readCheckSchema(ctx, pluginID, resourcev2.SchemaRequest{
		Route: route, Type: typ,
		Target: resourcev2.SchemaTarget{Representation: &catalog.Types[at].Representations[format], Auxiliary: nil},
	})
	if err != nil {
		// A plugin that resolves no schemas marks nothing. For any other, a schema that did not come is not known.
		if !c.resolvesSchemas(ctx, pluginID) {
			return nil, nil //nolint:nilnil // nothing is marked
		}
		if resourcecatalog.Permanent(err) {
			return nil, resourcev2.NewError(sourceReadUnavailableCode, "The schema of this type cannot be read, so what it may show is not known.")
		}
		return nil, notRead
	}
	if !schema.places.Everything && len(schema.places.Paths) == 0 {
		return nil, nil //nolint:nilnil // nothing is marked
	}
	return &schema, nil
}

// lendEach takes every marked value out of the records, which are changed.
func (s *checkSchema) lendEach(ctx context.Context, records []resourcev2.Record) {
	for i := range records {
		records[i].Derived = nil
		body, whole := s.lend(ctx, records[i])
		records[i].Body = body
		if !whole {
			records[i].Coverage.Kind = "partial"
			records[i].Coverage.Reason = "The body is withheld: the values that may not be shown could not be told apart."
		}
	}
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

// packedLayers is how many layers of base64 are looked through, as the detector of gzip does.
const packedLayers = 3

// textCopy says that a text may be a copy of an object, as tools keep the object they applied: JSON as it is or as a
// quoted string, either in base64, or gzip in base64 ([agentout.HoldsGzip]).
func textCopy(text string) bool {
	text = unquoted(text)
	if objectText(text) || agentout.HoldsGzip(text) {
		return true
	}
	for range packedLayers {
		// What base64 writes first of a brace, a bracket, a quote and the white space before one, and then of its own such
		// text ('Z', 'V', 'S', 'Q' and 'R', and 'U' a layer on). It keeps the ordinary text from being decoded.
		if text == "" || strings.IndexByte("eWICDZVSQRU", text[0]) < 0 {
			return false
		}
		trimmed := strings.TrimRight(text, "=")
		encoding := base64.RawStdEncoding
		if strings.ContainsAny(trimmed, "-_") {
			encoding = base64.RawURLEncoding
		}
		decoded, err := encoding.DecodeString(trimmed)
		if err != nil {
			return false
		}
		text = unquoted(string(decoded))
		if objectText(text) {
			return true
		}
	}
	return false
}

// unquoted is text without the white space around it, and what it quotes when it is a string of JSON.
func unquoted(text string) string {
	text = strings.TrimSpace(text)
	for strings.HasPrefix(text, `"`) {
		var quoted string
		if json.Unmarshal([]byte(text), &quoted) != nil {
			break
		}
		text = strings.TrimSpace(quoted)
	}
	return text
}

// objectText says that a text is a JSON object or array.
func objectText(text string) bool {
	return len(text) > 1 && (text[0] == '{' || text[0] == '[') && json.Valid([]byte(text))
}

// withoutTextCopies replaces every text of a value that is a JSON object or array, plain or packed: a copy of the object kept as text
// holds what the schema marks where no path of the schema leads. The value was admitted, which bounds its depth and size.
// The value given is not changed.
func withoutTextCopies(value resourcev2.Value) resourcev2.Value {
	if textCopy(value.String) {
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
