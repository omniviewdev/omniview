package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/internal/devdiag"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// PreviewWithholds says which changes of a dry run are never told (see [actions.Host]). Of an action that a page asks
// about, those are of the payload at the object's root alone ([withholdsRootPayload]). Of a fix, the object is read
// whole and as the host, only to judge the dry run, and while the plugin makes it, so that the read adds no time of its
// own. No value is told, and the answer is nil, where the object cannot be read, or is not shown to be the version that
// the dry run was made of: a read of another says nothing of what stands beside a value.
func (h actionHost) PreviewWithholds(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (func(sdkaction.Preview) []bool, error) {
	if !actions.OfFix(ctx) {
		return withholdsRootPayload, nil
	}
	places, err := h.ctrl.previewPlaces(ctx, pluginID, request, descriptor)
	if err != nil {
		return nil, err
	}
	read := func() (resourcev2.Record, string) {
		record, unread := h.ctrl.previewObject(ctx, pluginID, request, descriptor)
		if unread != nil || record.SourceRevision == nil {
			return record, ""
		}
		return record, *record.SourceRevision
	}
	type object struct {
		record   resourcev2.Record
		revision string
	}
	// Room for the answer of a dry run that fails, which nobody waits for.
	beside := make(chan object, 1)
	go func() {
		var of object
		// A panic here would end the application: the dry run is then judged as one whose object was not read.
		defer func() {
			_ = recover()
			beside <- of
		}()
		of.record, of.revision = read()
	}()
	return func(preview sdkaction.Preview) []bool {
		of := <-beside
		// The object may have moved between the dry run and the read beside it.
		if preview.Revision != "" && of.revision != "" && of.revision != preview.Revision {
			of.record, of.revision = read()
		}
		if preview.Revision == "" || of.revision != preview.Revision {
			return nil
		}
		return withheldChanges(of.record.Body, places, preview.Changes)
	}, nil
}

// withholdsRootPayload is what is not told of the dry run that a page asks of an action: a change of the payload at the
// object's root, data, stringData or binaryData ([privateMember]), or of a whole object that holds one. Nothing else of
// it is judged, and nothing is read: a plugin's paths need be no places of the object.
func withholdsRootPayload(preview sdkaction.Preview) []bool {
	withheld := make([]bool, len(preview.Changes))
	for i, change := range preview.Changes {
		steps, pointed := pointerSteps(change.Path)
		switch {
		case !pointed:
		case len(steps) != 0:
			withheld[i] = privateMember(steps[0], 0)
		default:
			withheld[i] = holdsRootPayload(change.Before) || holdsRootPayload(change.After)
		}
	}
	return withheld
}

func holdsRootPayload(text string) bool {
	value, read := readDocument(text)
	if !read {
		return false
	}
	for name := range value.Map {
		if privateMember(name, 0) {
			return true
		}
	}
	return false
}

var errNoObject = errors.New("the dry run has no object that can be read whole")

// previewObject is the object that a dry run is of, read whole as it is now.
func (c *controller) previewObject(ctx context.Context, pluginID string, request resourcev2.ActionRequest, descriptor resourcev2.ResourceType) (_ resourcev2.Record, err error) {
	var none resourcev2.Record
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
	return record, nil
}

func withholdsAll(changes []sdkaction.Change) []bool {
	return slices.Repeat([]bool{true}, len(changes))
}

// The sides of an object that a dry run's values are judged in: as it stands, as it says it was, and as it would be.
const (
	sideBefore = iota + 1
	sideAfter
)

// withheldChanges says which changes of a dry run over object are not told. A value is judged by the two rules that the
// host has and no third: what a page covers ([coveredOf]) and what the decoding of a fix's params finds a secret in
// ([readWalk.secretText]). A page's rule is asked of the object as it stands, with the dry run's values in place of what
// it holds, before and after, and after without what it removes: so what stands beside a value counts, and a segment of a
// path is the item or the member that the object says it is. A change is not told where the object does not say its
// place, or does not hold what the change says was there, or what it replaces or removes.
func withheldChanges(object resourcev2.Value, places resourcecatalog.WriteOnly, changes []sdkaction.Change) []bool {
	withheld := make([]bool, len(changes))
	// The object as it stands, and as the dry run says it was and would be.
	sides := [3]resourcev2.Value{object, object, object}
	at := make([][3][]string, len(changes))
	for i, change := range changes {
		at[i], withheld[i] = placeChange(&sides, change, len(changes))
		_, there := valueAt(object, at[i][0])
		withheld[i] = withheld[i] || change.Op != sdkaction.ChangeAdd && !there ||
			change.Before != "" && !saidToHold(object, at[i][0], change.Before)
	}
	// What the object would be without what is removed, which what is left beside it is judged in too.
	left := judgeAsLeft(withheld, object, sides[sideAfter], at, changes)
	for side, value := range [4]resourcev2.Value{sides[0], sides[1], sides[2], left} {
		covered, err := coveredOf(value, places)
		if err != nil {
			return withholdsAll(changes)
		}
		for i := range changes {
			told := side == sideBefore && changes[i].Before == "" || side >= sideAfter && changes[i].After == ""
			withheld[i] = withheld[i] || !told && touches(covered, at[i][min(side, sideAfter)])
		}
	}
	return withheld
}

// judgeAsLeft withholds what the removals and additions of a dry run leave unjudged, and returns the object as it would
// be without what is removed.
func judgeAsLeft(withheld []bool, object, after resourcev2.Value, at [][3][]string, changes []sdkaction.Change) resourcev2.Value {
	left := after
	for i, change := range changes {
		_, there := valueAt(object, at[i][0])
		switch {
		case change.Op == sdkaction.ChangeRemove:
			left = withoutAt(left, at[i][sideAfter])
			withholdMoved(withheld, object, at, i)
		// An item that is added where one stands moves those after it.
		case change.Op == sdkaction.ChangeAdd && there:
			withholdMoved(withheld, object, at, i)
		}
		// What a value would be is not said: nothing that stands beside it can be judged by it.
		if change.Op != sdkaction.ChangeRemove && !saysValue(change.After) {
			withholdGroup(withheld, at, i)
		}
	}
	return left
}

// placeChange places the values of a change in the sides of the object that they are of, before and after, and says
// where each lies in its side, and whether the change is withheld already: the decoding of a fix's params finds a secret
// in a value of it, or the object does not say its place.
func placeChange(sides *[3]resourcev2.Value, change sdkaction.Change, changes int) ([3][]string, bool) {
	path, pointed := pointerSteps(change.Path)
	at, withheld := [3][]string{path, path, path}, false
	for side, text := range [3]string{sideBefore: change.Before, sideAfter: change.After} {
		if text == "" {
			continue
		}
		value, read := readDocument(text)
		walk := readWalk{looked: 0, read: 0, own: ""}
		withheld = withheld || !read || walk.secretString(value)
		var placedAt []string
		if placedAt, pointed = put(&sides[side], path, value, changes, pointed && read); pointed {
			at[side] = placedAt
		}
		withheld = withheld || !pointed
	}
	return at, withheld || !pointed
}

// saidToHold says that the object has the value of the JSON text at the steps.
func saidToHold(object resourcev2.Value, steps []string, text string) bool {
	value, held := valueAt(object, steps)
	said, read := readDocument(text)
	if !held || !read {
		return false
	}
	one, err := resourcev2.NativeFromValue(value)
	other, unsaid := resourcev2.NativeFromValue(said)
	if err != nil || unsaid != nil {
		return false
	}
	first, err := json.Marshal(one)
	second, unsaid := json.Marshal(other)
	return err == nil && unsaid == nil && bytes.Equal(first, second)
}

func valueAt(object resourcev2.Value, steps []string) (resourcev2.Value, bool) {
	var none resourcev2.Value
	for _, step := range steps {
		switch object.Kind {
		case packedSourceMapKind:
			member, held := object.Map[step]
			if !held {
				return none, false
			}
			object = member
		case packedSourceListKind:
			i, err := strconv.Atoi(step)
			if err != nil || i < 0 || i >= len(object.List) {
				return none, false
			}
			object = object.List[i]
		default:
			return none, false
		}
	}
	return object, true
}

// withoutAt is object without what is at the steps, which shares what lies beside the way to it.
func withoutAt(object resourcev2.Value, steps []string) resourcev2.Value {
	if len(steps) == 0 {
		var nothing resourcev2.Value
		nothing.Kind = packedSourceNullKind
		return nothing
	}
	if _, held := valueAt(object, steps[:1]); !held {
		return object
	}
	step, rest := steps[0], steps[1:]
	if object.Kind == packedSourceMapKind {
		members := maps.Clone(object.Map)
		if len(rest) == 0 {
			delete(members, step)
		} else {
			members[step] = withoutAt(members[step], rest)
		}
		object.Map = members
		return object
	}
	i, err := strconv.Atoi(step)
	if err != nil {
		return object
	}
	items := slices.Clone(object.List)
	if len(rest) == 0 {
		items = slices.Delete(items, i, i+1)
	} else {
		items[i] = withoutAt(items[i], rest)
	}
	object.List = items
	return object
}

// withholdMoved withholds every change of a list that loses the item of the change at removal and has another change: the
// dry run does not say which item a number beside a removal is of.
func withholdMoved(withheld []bool, object resourcev2.Value, at [][3][]string, removal int) {
	steps := at[removal][0]
	if len(steps) == 0 {
		return
	}
	list := steps[:len(steps)-1]
	if value, held := valueAt(object, list); !held || value.Kind != packedSourceListKind {
		return
	}
	beside := func(i int) bool {
		return i != removal && len(at[i][0]) > len(list) && slices.Equal(at[i][0][:len(list)], list)
	}
	for i := range at {
		if beside(i) {
			withheld[i], withheld[removal] = true, true
		}
	}
}

// saysValue says that a side of a change states a value: not one that was left out, or marked as taken out.
func saysValue(text string) bool {
	return text != "" && !strings.Contains(text, devdiag.Placeholder) && !strings.Contains(text, resourcecatalog.Withheld)
}

// withholdGroup withholds every change of what holds the value of the change at of.
func withholdGroup(withheld []bool, at [][3][]string, of int) {
	group := at[of][0]
	if len(group) != 0 {
		group = group[:len(group)-1]
	}
	for i := range at {
		if len(at[i][0]) >= len(group) && slices.Equal(at[i][0][:len(group)], group) {
			withheld[i] = true
		}
	}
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
func put(object *resourcev2.Value, steps []string, value resourcev2.Value, changes int, pointed bool) ([]string, bool) {
	if !pointed {
		return nil, false
	}
	next, at, ok := placed(*object, steps, value, changes)
	if ok {
		*object = next
	}
	return at, ok
}

// placed is object with value at the steps, which shares what lies beside the way to it, and the steps as it has them:
// "-" is the index that it made. It is false where the object does not say what the steps go through.
func placed(object resourcev2.Value, steps []string, value resourcev2.Value, changes int) (resourcev2.Value, []string, bool) {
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
			if mayBeNewItem(rest[0], changes) {
				return none, nil, false
			}
			member.Kind = packedSourceMapKind
		}
		child, at, ok := placed(member, rest, value, changes)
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
		child, at, ok := placed(items[i], rest, value, changes)
		items[i] = child
		object.List = items
		return object, append([]string{strconv.Itoa(i)}, at...), ok
	}
	return none, nil, false
}

// mayBeNewItem says that a step under what is not there may be an item of a list that the dry run makes: "-", or an
// index as one is written, of which a new list has no more than the dry run has changes. Any other is a member's name.
func mayBeNewItem(step string, changes int) bool {
	i, err := strconv.Atoi(step)
	return step == "-" || err == nil && strconv.Itoa(i) == step && i >= 0 && i < changes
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
				marked.Closed = schema.ClosedPlaces(ctx, secretTextName)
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
		// The marks are those of every representation; a list is of the one the object is read in.
		if representation.ID == deleteRepresentation(descriptor) {
			places.Closed = marked.Closed
		}
	}
	return places, ctx.Err()
}
