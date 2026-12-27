package actions

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the form of a planned action opens with: for each parameter that names a path (SchemaProperty.Path), what stands
// there in the chosen objects. The host reads them as the plan's rounds do, and runs no code of the plugin that
// declares the action, so a form opens while that plugin sleeps. The answer is for the window's form: the plugin is
// given none of it.

// The kinds of a value that is a number.
const (
	formInt64Kind  = "int64"
	formUint64Kind = "uint64"
	formDoubleKind = "double"
)

// What is said of a field that has no value to show: the objects have none, they have different ones, or the host cannot
// show one.
const (
	standsUnset   = "unset"
	standsDiffers = "differs"
	standsUnknown = "unknown"
)

// formDeadline bounds the reads of one form, all of them together: a person waits for it.
const formDeadline = 3 * time.Second

// standing is what stands in one field: a value, or why there is none to show.
type standing struct {
	value  resourcev2.Value
	stands string
}

func stoodAt(value resourcev2.Value) standing { return standing{value: value, stands: ""} }

func shownNot(why string) standing {
	return standing{value: noValue(), stands: why}
}

// PlannedForm answers, in the shape of a resourcev2.FormState, what stands in each parameter of input's action that
// names a path, in the objects input chose. A field it cannot say is answered as not known, never guessed: an object
// that cannot be read, or is of a type that is not lent, a covered value, and several objects that do not agree.
func (h *Hub) PlannedForm(
	ctx context.Context, consumer string, input resourcev2.ActionRequest, prepare PreparePlanned,
) (_ resourcev2.Value, retErr error) {
	var none resourcev2.Value
	target, err := RunTarget(consumer, input)
	if err != nil {
		return none, apperror.ForResource(err, "")
	}
	ctx, err = h.host.Admit(ctx, planOperation, target)
	if err != nil {
		return none, err
	}
	defer h.host.Finish(ctx, &retErr)
	request, _ := invocation.FromContext(ctx)
	defer func() {
		if retErr != nil {
			retErr = apperror.ForResource(retErr, request.ID())
		}
	}()
	if request.Principal().Kind() != invocation.KindWindow {
		return none, errBorrowedCaller
	}
	descriptor := input.ExpectedDescriptor
	if descriptor == nil || descriptor.ParamsSchema == nil {
		return none, resourcev2.DelegationNotActive()
	}
	if err = resourcev2.CheckActionChosen(input, descriptor); err != nil {
		return none, err
	}
	// The loan is taken again for the form: it says which types of the owner this plugin is lent, as they are now.
	ctx, err = h.borrow(context.WithValue(WithBorrowedRoute(ctx), plannedKey{}, true), consumer, *descriptor, input.Route.Connection)
	if err != nil {
		return none, err
	}
	// The read takes the action's own request and no more of an action that was resolved: nothing of it is run.
	action := new(preparedAction)
	action.Request = input
	run := &plannedRun{
		consumer: consumer, action: action, chosen: input.Chosen, prepare: prepare,
		lent: loanOf(ctx), ownAccess: false,
	}
	var stands map[string]standing
	reading, done := context.WithTimeout(ctx, formDeadline)
	defer done()
	for _, reference := range input.Chosen {
		// Past the deadline an object is not read, and leaves every field unknown.
		now := h.standsIn(reading, run, reference, descriptor.ParamsSchema)
		if err = ctx.Err(); err != nil {
			return none, err
		}
		stands = agreed(stands, now)
	}
	fields := make(map[string]resourcev2.Value, len(stands))
	for name, field := range stands {
		member, said := "current", field.value
		if field.stands != "" {
			member, said = "stands", formText(field.stands)
		}
		fields[name] = formMap(map[string]resourcev2.Value{member: said})
	}
	return formMap(map[string]resourcev2.Value{"fields": formMap(fields)}), nil
}

// standsIn is what stands in each field of one chosen object.
func (h *Hub) standsIn(
	ctx context.Context, run *plannedRun, reference resourcev2.ResourceReference, params *sdkaction.Schema,
) map[string]standing {
	var apply ApplyPlan
	err := ctx.Err()
	if err == nil {
		_, apply, err = h.readPlanned(ctx, run, reference, nil)
	}
	read := err == nil
	if read {
		defer apply.Release()
		// The host writes no object of a type with write-only values for a plugin, and shows none of its values here.
		read = !apply.WriteOnly.Everything && len(apply.WriteOnly.Paths) == 0
	}
	var covered applyDiff
	var scope ApplyScope
	if read {
		var sensitive bool
		scope, sensitive = apply.scope(apply.Stored, apply.Stored)
		covered.sensitive = sensitive
	}
	out := make(map[string]standing, len(params.Properties))
	for name, property := range params.Properties {
		if property.Path == "" {
			continue
		}
		out[name] = shownNot(standsUnknown)
		if read {
			out[name] = covered.standsAt(scope, apply.Stored, property)
		}
	}
	return out
}

// standsAt is what stands at a property's path, as a value of its type, where the question of an apply would show it.
func (d *applyDiff) standsAt(scope ApplyScope, body resourcev2.Value, property sdkaction.SchemaProperty) standing {
	if d.sensitive {
		return shownNot(standsUnknown)
	}
	value, scope, none := d.follow(scope, body, planSteps(property.Path))
	if none != "" {
		return shownNot(none)
	}
	text, ok := d.asWritten(scope, value)
	if !ok {
		return shownNot(standsUnknown)
	}
	return ofType(value, text, property.Type)
}

// follow walks steps into body, and answers the value there with its scope, or why the walk has none.
func (d *applyDiff) follow(scope ApplyScope, body resourcev2.Value, steps []string) (resourcev2.Value, ApplyScope, string) {
	value := body
	for _, step := range steps {
		scope = d.memberScope(scope, step)
		if scope != nil && scope.Hidden() {
			return value, nil, standsUnknown
		}
		switch value.Kind {
		case mcpMapKind:
			member, ok := value.Map[step]
			if !ok {
				return value, nil, standsUnset
			}
			value = member
		case applyListKind:
			// An index names a place, not a thing: among several entries the host cannot know that it is the one meant.
			if len(value.List) > 1 {
				return value, nil, standsUnknown
			}
			if step != "0" || len(value.List) == 0 {
				return value, nil, standsUnset
			}
			value = value.List[0]
		case valueKindNull:
			return value, nil, standsUnset
		default:
			return value, nil, standsUnknown
		}
	}
	if value.Kind == valueKindNull {
		return value, nil, standsUnset
	}
	return value, scope, ""
}

// ofType is a scalar as a value of a parameter's type: its own, or its text where the parameter is a string.
func ofType(value resourcev2.Value, text string, typ sdkaction.SchemaType) standing {
	whole := value.Kind == formInt64Kind || value.Kind == formUint64Kind
	number := whole || value.Kind == formDoubleKind
	switch {
	case typ == sdkaction.SchemaString && value.Kind == applyStringKind,
		typ == sdkaction.SchemaInteger && whole,
		typ == sdkaction.SchemaNumber && number,
		typ == sdkaction.SchemaBoolean && value.Kind == applyBoolKind:
		return stoodAt(value)
	case typ == sdkaction.SchemaString && (number || value.Kind == applyBoolKind):
		return stoodAt(formText(text))
	}
	return shownNot(standsUnknown)
}

// asWritten is a scalar as the question of an apply writes it, and false for one that it would not show, or would show
// altered: a field must never start with anything but the value that stands.
func (d *applyDiff) asWritten(scope ApplyScope, value resourcev2.Value) (string, bool) {
	if value.Kind == mcpMapKind || value.Kind == applyListKind {
		return "", false
	}
	shown := d.shown(scope, value)
	if shown == "" {
		return "", false
	}
	native, err := resourcev2.NativeFromValue(value)
	if err != nil {
		return "", false
	}
	encoded, err := json.Marshal(native)
	if err != nil || string(encoded) != shown {
		return "", false
	}
	return shown, true
}

// agreed holds what stands in several objects to what all of them say: nil before the first. One that could not be read
// leaves the field unknown, whatever the others say.
func agreed(all, one map[string]standing) map[string]standing {
	if all == nil {
		return one
	}
	for name, now := range one {
		was := all[name]
		switch {
		case was.stands == standsUnknown || now.stands == standsUnknown:
			all[name] = shownNot(standsUnknown)
		case !reflect.DeepEqual(was, now):
			all[name] = shownNot(standsDiffers)
		}
	}
	return all
}

func formText(text string) resourcev2.Value {
	value := noValue()
	value.Kind, value.String = applyStringKind, text
	return value
}

func formMap(members map[string]resourcev2.Value) resourcev2.Value {
	value := noValue()
	value.Kind, value.Map = mcpMapKind, members
	return value
}
