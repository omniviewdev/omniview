package resource

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PreviewWithholds says which values of a dry run are never told (see [actions.Host]): those that a page of the object
// would cover ([coveredOf]), and those of which only the object beside them could say.
func (h actionHost) PreviewWithholds(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (func(path, value string) bool, error) {
	places, err := h.ctrl.previewPlaces(ctx, pluginID, request, descriptor)
	if err != nil {
		return nil, err
	}
	return withholdsDryRun(places), nil
}

// withholdsDryRun is what is not told of the dry run of a plugin, by the JSON Pointer of a value in the object and its
// JSON text. The dry run comes without the object it changes: what names one value inside a list is beside it, in neither
// its path nor its value. A value called as the value of a pair is, inside an item of a list, is withheld, and so is a
// string that is an item itself. A type whose schema was not read withholds every value, as its pages show none.
func withholdsDryRun(places resourcecatalog.WriteOnly) func(path, value string) bool {
	return func(path, value string) bool {
		if value == "" {
			return false
		}
		if places.Everything || liesInAList(path, value) {
			return true
		}
		decoded, read := readDocument(value)
		return !read || covers(places, path, decoded)
	}
}

// covers says that the pages' rule covers something of a value where it stands in an object. The object is not at hand:
// what is built around the value is the way to it alone, a list for a segment of digits and a group for any other.
func covers(places resourcecatalog.WriteOnly, path string, value resourcev2.Value) bool {
	if path != "" {
		segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
		for _, segment := range slices.Backward(segments) {
			var around resourcev2.Value
			if isIndex(segment) {
				around.Kind, around.List = packedSourceListKind, []resourcev2.Value{value}
			} else {
				around.Kind, around.Map = packedSourceMapKind, map[string]resourcev2.Value{unescapeSegment(segment): value}
			}
			value = around
		}
	}
	found, err := coveredOf(value, places)
	return err != nil || len(found) != 0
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
