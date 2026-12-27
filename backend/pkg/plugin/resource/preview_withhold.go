package resource

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PreviewWithholds says which changes of a dry run are never told (see [actions.Host]). The object of the dry run is read
// whole and as the host, when the changes are at hand, and only to judge them: where it cannot be read, no value is told.
func (h actionHost) PreviewWithholds(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (func([]sdkaction.Change) []bool, error) {
	places, err := h.ctrl.previewPlaces(ctx, pluginID, request, descriptor)
	if err != nil {
		return nil, err
	}
	return func(changes []sdkaction.Change) []bool {
		object, unread := h.ctrl.previewObject(ctx, pluginID, request, descriptor)
		if unread != nil {
			return withholdsAll(changes)
		}
		return withheldChanges(object, places, changes)
	}, nil
}

var errNoObject = errors.New("the dry run has no object that can be read whole")

// previewObject is the body of the object that a dry run is of, as it reads now.
func (c *controller) previewObject(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (_ resourcev2.Value, err error) {
	var none resourcev2.Value
	representation := deleteRepresentation(descriptor)
	if request.TypeTarget != nil || representation == "" {
		return none, errNoObject
	}
	get := resourcev2.GetRequest{Route: request.Route, Reference: request.Reference, Representation: representation}
	if ctx, err = c.admit(invocation.HostContext(ctx), "resource.Get", referenceTarget(pluginID, get.Route, get.Reference)); err != nil {
		return none, err
	}
	defer func() { finishResource(ctx, &err) }()
	provider, _, work, cleanup, err := c.operationGeneration(ctx, pluginID, get.Route)
	if err != nil {
		return none, err
	}
	defer cleanup()
	getter, ok := provider.(resourcev2.Getter)
	if !ok {
		return none, errNoObject
	}
	record, err := getter.Get(work, get)
	if err != nil {
		return none, err
	}
	if err = resourcev2.ValidateOperationResult(get, record, descriptor); err != nil {
		return none, err
	}
	if record.Coverage.Kind != readCoverageComplete {
		return none, errNoObject
	}
	return record.Body, nil
}

func withholdsAll(changes []sdkaction.Change) []bool {
	return slices.Repeat([]bool{true}, len(changes))
}

// withheldChanges says which changes of a dry run over object are not told. A value is judged by the two rules that the
// host has and no third: what a page covers ([coveredOf]) and what the decoding of a fix's params finds a secret in
// ([readWalk.secretText]). A page's rule is asked of the object as it stands, and with the dry run's values in place of
// what it holds, before and after: so what stands beside a value counts, and a segment of a path is the item or the
// member that the object says it is. A change whose place the object does not say is not told.
func withheldChanges(object resourcev2.Value, places resourcecatalog.WriteOnly, changes []sdkaction.Change) []bool {
	withheld := make([]bool, len(changes))
	// The object as it stands, and as the dry run says it was and would be.
	sides := [3]resourcev2.Value{object, object, object}
	at := make([][3][]string, len(changes))
	for i, change := range changes {
		at[i], withheld[i] = placeChange(&sides, change)
	}
	for side := range sides {
		covered, err := coveredOf(sides[side], places)
		if err != nil {
			return withholdsAll(changes)
		}
		for i := range changes {
			told := side == 1 && changes[i].Before == "" || side == 2 && changes[i].After == ""
			withheld[i] = withheld[i] || !told && touches(covered, at[i][side])
		}
	}
	return withheld
}

// placeChange places the values of a change in the sides of the object that they are of, before and after, and says
// where each lies in its side, and whether the change is withheld already: the decoding of a fix's params finds a secret
// in a value of it, or the object does not say its place.
func placeChange(sides *[3]resourcev2.Value, change sdkaction.Change) ([3][]string, bool) {
	path, pointed := pointerSteps(change.Path)
	at, withheld := [3][]string{path, path, path}, false
	for side, text := range [3]string{1: change.Before, 2: change.After} {
		if text == "" {
			continue
		}
		value, read := readDocument(text)
		walk := readWalk{looked: 0, read: 0, own: ""}
		withheld = withheld || !read || walk.secretString(value)
		var placedAt []string
		if placedAt, pointed = put(&sides[side], path, value, pointed && read); pointed {
			at[side] = placedAt
		}
		withheld = withheld || !pointed
	}
	return at, withheld || !pointed
}

// secretString says that a string of a value may hold a secret by the reading of the params of a fix (see
// [readWalk.secretText]), which decodes what a page's rule takes as it is: a credential that base64 carries stays
// untold under any name. It reads no name of the value, which a page's rule judges.
func (w *readWalk) secretString(value resourcev2.Value) bool {
	if w.looked++; w.looked > maxReadNodes {
		return true
	}
	if value.Kind == valueKindString {
		return w.secretText(value.String, 0)
	}
	for _, member := range value.Map {
		if w.secretString(member) {
			return true
		}
	}
	return slices.ContainsFunc(value.List, w.secretString)
}

// touches says that a covered value lies at or beneath the path: a page covers values, not the groups and lists that
// hold them. A step of the path that stands for every item or member ([eval.EveryElement]) is any step.
func touches(covered [][]string, path []string) bool {
	return slices.ContainsFunc(covered, func(steps []string) bool {
		return len(steps) >= len(path) && slices.EqualFunc(steps[:len(path)], path, func(step, asked string) bool {
			return step == asked || asked == eval.EveryElement
		})
	})
}

// pointerSteps is the steps of a JSON Pointer, and whether it is one.
func pointerSteps(path string) ([]string, bool) {
	if path == "" {
		return []string{}, true
	}
	rest, pointed := strings.CutPrefix(path, "/")
	if !pointed {
		return nil, false
	}
	steps := strings.Split(rest, "/")
	for i := range steps {
		steps[i] = strings.ReplaceAll(strings.ReplaceAll(steps[i], "~1", "/"), "~0", "~")
	}
	return steps, true
}

// put places a value at the steps of an object, where pointed and the object says what they go through.
func put(object *resourcev2.Value, steps []string, value resourcev2.Value, pointed bool) ([]string, bool) {
	if !pointed {
		return nil, false
	}
	next, at, ok := placed(*object, steps, value)
	if ok {
		*object = next
	}
	return at, ok
}

// placed is object with value at the steps, which shares what lies beside the way to it, and the steps as it has them:
// "-" is the index that it made. It is false where the object does not say what the steps go through.
func placed(object resourcev2.Value, steps []string, value resourcev2.Value) (resourcev2.Value, []string, bool) {
	var none resourcev2.Value
	if len(steps) == 0 {
		return value, []string{}, true
	}
	step, rest := steps[0], steps[1:]
	switch object.Kind {
	case packedSourceMapKind:
		member, held := object.Map[step]
		if !held && len(rest) != 0 {
			// What is not there yet holds only what the dry run makes: a group, unless the next step may be the item of a list.
			if isIndex(rest[0]) {
				return none, nil, false
			}
			member.Kind = packedSourceMapKind
		}
		child, at, ok := placed(member, rest, value)
		members := make(map[string]resourcev2.Value, len(object.Map)+1)
		maps.Copy(members, object.Map)
		members[step] = child
		object.Map = members
		return object, append([]string{step}, at...), ok
	case packedSourceListKind:
		i, err := strconv.Atoi(step)
		if step == "-" {
			i, err = len(object.List), nil
		}
		if err != nil || i < 0 || i > len(object.List) {
			return none, nil, false
		}
		items := slices.Clone(object.List)
		if i == len(items) {
			items = append(items, none)
		}
		child, at, ok := placed(items[i], rest, value)
		items[i] = child
		object.List = items
		return object, append([]string{strconv.Itoa(i)}, at...), ok
	}
	return none, nil, false
}

// isIndex says a segment of a pointer may be an item of a list.
func isIndex(segment string) bool {
	return segment == "-" || segment != "" && strings.Trim(segment, "0123456789") == ""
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
