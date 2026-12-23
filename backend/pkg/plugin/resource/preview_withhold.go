package resource

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PreviewWithholds says which values of a dry run are never told (see [actions.Host]): one under a member that names a
// secret, one at, beneath or above a place that the type's schema marks sensitive, and one that may be a secret by the
// rules of the params of a fix.
func (h actionHost) PreviewWithholds(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (func(path, value string) bool, error) {
	places, err := h.ctrl.previewPlaces(ctx, pluginID, request, descriptor)
	if err != nil {
		return nil, err
	}
	return withholdsDryRun(places), nil
}

// withholdsDryRun is [withholdsValue] for the dry run of a plugin, which is told without the object it changes: what
// names one value inside a list is beside it, in neither its path nor its value. A value called as the value of a pair
// is, inside an item of a list, is withheld, and so is a string that is an item itself.
func withholdsDryRun(places resourcecatalog.WriteOnly) func(path, value string) bool {
	rule := withholdsValue(places)
	return func(path, value string) bool {
		return value != "" && (liesInAList(path, value) || rule(path, value))
	}
}

func liesInAList(path, value string) bool {
	inItem, atItem := false, false
	for segment := range strings.SplitSeq(path, "/") {
		if atItem = isIndex(segment); atItem {
			inItem = true
		} else if inItem && isValueName(segment) {
			return true
		}
	}
	return atItem && strings.HasPrefix(value, `"`)
}

// isIndex says a segment of a pointer may be an item of a list.
func isIndex(segment string) bool {
	return segment == "-" || segment != "" && strings.Trim(segment, "0123456789") == ""
}

// withholdsPlanned is [withholdsValue] for the host's own apply, which holds the objects that it compares: what lies
// beside the path in one of them may name the value a secret.
func withholdsPlanned(objects ...resourcev2.Value) func(path, value string) bool {
	rule := withholdsValue(resourcecatalog.WriteOnly{Everything: false, Paths: nil})
	return func(path, value string) bool {
		if value == "" {
			return false
		}
		if rule(path, value) {
			return true
		}
		var segments []string
		if path != "" {
			for segment := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
				segments = append(segments, unescapeSegment(segment))
			}
		}
		return slices.ContainsFunc(objects, func(object resourcev2.Value) bool {
			walk := readWalk{looked: 0, read: 0, own: object.Map["metadata"].Map["name"].String}
			return walk.secretOn(object, segments, walk.ownName(object, segments))
		})
	}
}

func unescapeSegment(segment string) string {
	return strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
}

// placesKey names the schema of one representation of a type, which its revision changes with.
type placesKey struct {
	plugin, generation, connection, typ string
	representation                      resourcev2.Representation
}

// maxPlacesKept is the most representations whose places are kept: all are forgotten at the next one.
const maxPlacesKept = 1024

// keptPlaces keeps the sensitive places that were read, so that a preview asks for a schema once. The zero value is
// ready.
type keptPlaces struct {
	mu   sync.Mutex
	held map[placesKey]resourcecatalog.WriteOnly
}

func (k *keptPlaces) of(key placesKey) (resourcecatalog.WriteOnly, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	places, held := k.held[key]
	return places, held
}

func (k *keptPlaces) keep(key placesKey, places resourcecatalog.WriteOnly) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.held == nil || len(k.held) >= maxPlacesKept {
		k.held = make(map[placesKey]resourcecatalog.WriteOnly)
	}
	k.held[key] = places
}

// previewPlaces is the sensitive places of the type that is previewed, in any of its representations. Where a schema of
// it cannot be read now, every value may be at one. The schema is read as the host: the marks are metadata of the type.
func (c *controller) previewPlaces(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (resourcecatalog.WriteOnly, error) {
	var places resourcecatalog.WriteOnly
	typ := request.Reference.Address.Type
	if request.TypeTarget != nil {
		typ = request.TypeTarget.Type
	}
	if typ == "" || len(descriptor.Representations) == 0 || !c.resolvesSchemas(ctx, pluginID) {
		return places, nil
	}
	provider, generation, _, cleanup, err := c.operationGeneration(ctx, pluginID, request.Route)
	if err != nil {
		return places, err
	}
	defer cleanup()
	var named resourcev2.MutationRequest
	named.Route, named.Reference = request.Route, request.Reference
	named.Reference.Address.Type = typ
	for _, representation := range descriptor.Representations {
		key := placesKey{
			plugin: pluginID, generation: generation.generationID, connection: request.Route.Connection, typ: typ,
			representation: representation,
		}
		marked, kept := c.previewMarks.of(key)
		if !kept {
			schema, withheld, _ := c.applySchema(invocation.HostContext(ctx), pluginID, provider, generation, named, representation, nil)
			switch {
			case schema != nil:
				marked = schema.Sensitive(ctx)
			case withheld:
				marked = resourcecatalog.WriteOnly{Everything: true, Paths: nil}
			}
			// What could not be read is asked again.
			if !withheld && ctx.Err() == nil {
				c.previewMarks.keep(key, marked)
			}
		}
		places.Everything = places.Everything || marked.Everything
		places.Paths = append(places.Paths, marked.Paths...)
	}
	return places, ctx.Err()
}

// withholdsValue is the rule over the places: path is the JSON Pointer of the value in the object, and value its JSON
// text.
func withholdsValue(places resourcecatalog.WriteOnly) func(path, value string) bool {
	return func(path, value string) bool {
		if value == "" {
			return false
		}
		if places.Everything || pointsAtASecret(places, path) {
			return true
		}
		decoded, read := readDocument(value)
		walk := readWalk{looked: 0, read: 0, own: ""}
		return !read || walk.secretWhole(decoded, 0)
	}
}

// pointsAtASecret says the pointer goes through a member that names a secret, or leads at, beneath or above a place
// that is marked.
func pointsAtASecret(places resourcecatalog.WriteOnly, path string) bool {
	live := []resourcecatalog.WriteOnlyPlace{places.Root()}
	if path != "" {
		for segment := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
			name := unescapeSegment(segment)
			next, marked := stepPlaces(live, name)
			if marked || agentout.CredentialKey(name) {
				return true
			}
			live = next
		}
	}
	return slices.ContainsFunc(live, resourcecatalog.WriteOnlyPlace.Within)
}

// stepPlaces is the places that a segment leads to from those that are live, and whether one of them is marked.
func stepPlaces(live []resourcecatalog.WriteOnlyPlace, name string) ([]resourcecatalog.WriteOnlyPlace, bool) {
	var next []resourcecatalog.WriteOnlyPlace
	for _, place := range live {
		// A segment of digits may be an item of a list or a member of a map.
		candidates := []resourcecatalog.WriteOnlyPlace{place.Member(name, false)}
		if name == "" || isIndex(name) {
			candidates = append(candidates, place.Member(name, true))
		}
		for _, member := range candidates {
			if member.Marked() {
				return nil, true
			}
			if member.Within() {
				next = append(next, member)
			}
		}
	}
	return next, false
}
