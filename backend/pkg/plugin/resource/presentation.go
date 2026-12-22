package resource

import (
	"context"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A type's presentation is plugin data that chooses what a person sees first, so the catalog the host serves holds of
// it only what the host may draw. The members that name a value of a record (the columns, the creation time, the status
// word and the conditions) are served only as far as the host can say that the value is not secret, from what it holds
// already: reading a catalog makes no call for a schema, because opening a list reads one.
//
//   - A path with a member name that the host's rules hold secret is dropped.
//   - A type whose schema the host holds keeps a path that the schema describes and does not mark sensitive. A document
//     that fails the hint gate keeps none.
//   - A type that has no schema keeps every path that passed the name rules.
//   - A type whose schema the host has not read keeps none yet. The block gains them when something reads the schema.
//
// The other members (the status roles, the read-only paths, the group and the list mode) show no value and pass as sent.

// presentationNotice is what the log last told of the dropped blocks of a route.
type presentationNotice struct {
	revision string
	types    int
}

// admitPresentations returns catalog with the presentation of each type cut to what the host may draw. It counts each
// type that lost a part in catalog.Dropped. The catalog's own slices and blocks are the plugin's answer, which other
// readers may share: a block that changes is replaced in a copy.
func (c *controller) admitPresentations(ctx context.Context, pluginID string, route resourcev2.AccessRoute, admission catalogAdmission, catalog resourcev2.Catalog) resourcev2.Catalog {
	var (
		types      []resourcev2.ResourceType
		resolves   bool
		asked      bool
		generation = admission.generation
	)
	for i := range catalog.Types {
		declared := catalog.Types[i].Presentation
		if declared == nil {
			continue
		}
		var (
			schema *resourcecatalog.Schema
			known  bool
		)
		if generation != nil {
			if !asked {
				resolves, asked = c.resolvesSchemas(ctx, generation), true
			}
			switch representation, ok := defaultRepresentation(&catalog.Types[i]); {
			case !resolves:
				known = true
			case ok:
				key := resourcecatalog.ConnectionKey{PluginID: pluginID, Generation: generation.generationID, Connection: route.Connection, Epoch: admission.epoch.Epoch}
				schema, known = c.schemas.Held(key, catalog.Types[i].Type, representation)
			}
		}
		admitted, dropped := admitPresentation(ctx, declared, schema, known)
		if dropped {
			catalog.Dropped.Presentation++
		}
		if admitted == declared {
			continue
		}
		if types == nil {
			types = slices.Clone(catalog.Types)
		}
		types[i].Presentation = admitted
	}
	if types != nil {
		catalog.Types = types
	}
	c.noticeDroppedPresentations(ctx, pluginID, route.Connection, catalog)
	return catalog
}

// resolvesSchemas says that the plugin can answer for a schema at all. One that cannot has no schema for any type, so
// none will ever be held. A plugin whose traits cannot be read counts as one that can, which withholds.
func (c *controller) resolvesSchemas(ctx context.Context, generation *pluginState) bool {
	c.pluginsMu.RLock()
	provider := generation.provider
	c.pluginsMu.RUnlock()
	if negotiator, ok := provider.(resourcev2.FeatureNegotiator); ok {
		features, err := negotiator.Features(ctx)
		return err != nil || features.Has(resourcev2.FeatureSchemaResolver)
	}
	_, ok := provider.(resourcev2.SchemaResolver)
	return ok
}

// defaultRepresentation is the representation that a list and a detail of the type read, whose schema the hints are of.
func defaultRepresentation(descriptor *resourcev2.ResourceType) (resourcev2.Representation, bool) {
	for _, representation := range descriptor.Representations {
		if representation.ID == descriptor.DefaultRepresentation {
			return representation, true
		}
	}
	var none resourcev2.Representation
	return none, false
}

// noticeDroppedPresentations tells a developer that blocks were dropped, once for each change of the revision or the
// count of a route. It names no text of the plugin's.
func (c *controller) noticeDroppedPresentations(ctx context.Context, pluginID, connection string, catalog resourcev2.Catalog) {
	if catalog.Dropped.Presentation == 0 {
		return
	}
	notice := presentationNotice{revision: catalog.Revision, types: catalog.Dropped.Presentation}
	if previous, _ := c.presentationNotices.Swap(schemaRoute{pluginID: pluginID, connection: connection}, notice); previous == notice {
		return
	}
	c.logger.Warnw(ctx, "resource type presentation dropped or partly dropped", "plugin_id", pluginID, "types", notice.types)
}

// presentationPaths decides the paths of one type's presentation.
type presentationPaths struct {
	privacy *resourcecatalog.PointerPrivacy // nil: no schema is consulted
	known   bool                            // the host holds the type's schema, or knows it has none
	gated   bool                            // the schema's document fails the hint gate
	refused bool                            // a path was refused for what it names, not for a schema not read yet
}

// shows says that the value at the path may be drawn. A path continues through the conditions' items into a member.
func (p *presentationPaths) shows(path ...string) bool {
	for depth, name := range path {
		if secretMemberName(name, depth) {
			p.refused = true
			return false
		}
	}
	switch {
	case !p.known:
		return false
	case p.gated:
		p.refused = true
		return false
	case p.privacy == nil:
		return true
	}
	at := p.privacy.Root()
	for _, name := range path {
		at = p.privacy.Child(at, name)
	}
	if at.Sensitive() || !at.Described() {
		p.refused = true
		return false
	}
	return true
}

func (p *presentationPaths) optional(path resourcev2.FieldPath) resourcev2.FieldPath {
	if len(path) == 0 || !p.shows(path...) {
		return nil
	}
	return path
}

// conditions is the hint with the members that may be drawn. Without its list, its type or its status there is none.
func (p *presentationPaths) conditions(hint *resourcev2.ConditionsHint) *resourcev2.ConditionsHint {
	if hint == nil || !p.shows(hint.Path...) {
		return nil
	}
	// The items of the list are read at index 0: every item has the schema of the first.
	item := slices.Concat(hint.Path, resourcev2.FieldPath{"0", ""})
	member := func(name string) string {
		if name == "" {
			return ""
		}
		item[len(item)-1] = name
		if !p.shows(item...) {
			return ""
		}
		return name
	}
	out := *hint
	out.Type, out.Status = member(hint.Type), member(hint.Status)
	out.Reason, out.Message, out.Time = member(hint.Reason), member(hint.Message), member(hint.Time)
	if out.Type == "" || out.Status == "" {
		return nil
	}
	return &out
}

// admitPresentation returns what the host serves of a declared block, which is declared itself when nothing of it is
// withheld, and whether a part was dropped. A part that only waits for its schema is withheld, not dropped. The block
// keeps the SDK's bounds and text rule, which the decoder of a remote plugin has applied already.
func admitPresentation(ctx context.Context, declared *resourcev2.TypePresentation, schema *resourcecatalog.Schema, known bool) (*resourcev2.TypePresentation, bool) {
	if declared.Validate() != nil {
		return nil, true
	}
	paths := presentationPaths{privacy: nil, known: known, gated: schema != nil && schema.WithholdsHints(), refused: false}
	if schema != nil {
		paths.privacy = resourcecatalog.NewPointerPrivacy(ctx, schema, resourcecatalog.DefaultPolicy())
	}
	out := *declared
	out.Columns = nil
	for i := range declared.Columns {
		if paths.shows(declared.Columns[i].Path...) {
			out.Columns = append(out.Columns, declared.Columns[i])
		}
	}
	out.CreatedField = paths.optional(declared.CreatedField)
	out.StatusField = paths.optional(declared.StatusField)
	out.ConditionsField = paths.conditions(declared.ConditionsField)
	if len(out.Columns) == len(declared.Columns) && len(out.CreatedField) == len(declared.CreatedField) &&
		len(out.StatusField) == len(declared.StatusField) && sameConditions(out.ConditionsField, declared.ConditionsField) {
		return declared, false
	}
	return &out, paths.refused
}

func sameConditions(a, b *resourcev2.ConditionsHint) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Type == b.Type && a.Status == b.Status && a.Reason == b.Reason && a.Message == b.Message && a.Time == b.Time
}
