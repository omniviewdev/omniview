package actions

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const planMapKind = "map"

// planSteps are the members a plan's path names, each as the body spells it.
func planSteps(path string) []string {
	steps := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i := range steps {
		steps[i] = strings.ReplaceAll(strings.ReplaceAll(steps[i], "~1", "/"), "~0", "~")
	}
	return steps
}

// refusedPlanPath says whether steps touch what no plan changes: a member of the identity or of the server, or one of
// the places the type says the server owns. A step that holds such a place touches it.
func refusedPlanPath(steps []string, readOnly []resourcev2.FieldPath) bool {
	// The object's identity, its revision and what only the server writes are no plan's to change, whatever a type's
	// schema says of them: the plan's plugin names paths, and these are refused by name before the person is asked.
	switch steps[0] {
	case "apiVersion", "kind", "status":
		return true
	case "metadata":
		if len(steps) == 1 {
			return true
		}
		switch steps[1] {
		case "name", "generateName", "namespace", "uid", "resourceVersion", "generation", "creationTimestamp",
			"deletionTimestamp", "deletionGracePeriodSeconds", "managedFields", "selfLink", "ownerReferences":
			return true
		}
	}
	return slices.ContainsFunc(readOnly, func(owned resourcev2.FieldPath) bool {
		n := min(len(owned), len(steps))
		return n != 0 && slices.Equal([]string(owned[:n]), steps[:n])
	})
}

// planDraft is stored with the changes of one target. Each path goes through maps only; add is for a place with no value,
// replace and remove for one that has one, so that the line the person reads is true. It answers the old value at each
// changed path, the zero Value where there was none. stored is not written to: every map on a path is copied.
func planDraft(stored resourcev2.Value, changes []resourcev2.PlanChange, readOnly []resourcev2.FieldPath) (resourcev2.Value, []resourcev2.Value, error) {
	draft := stored
	before := make([]resourcev2.Value, len(changes))
	for i := range changes {
		change := &changes[i]
		steps := planSteps(change.Path)
		// A letter that looks like another would name another field on the question than the one that is written.
		if slices.ContainsFunc(steps, func(step string) bool { return !plainKey(step) }) {
			return resourcev2.Value{}, nil, planRefusal("The plan changes " + visibleText(change.Path) + ", a field whose name the question cannot show as it is.")
		}
		if refusedPlanPath(steps, readOnly) {
			return resourcev2.Value{}, nil, planRefusal("The plan changes " + visibleText(change.Path) + ", which no plan may: the object's identity and what only the server writes.")
		}
		next, old, err := planSet(draft, steps, change)
		if err != nil {
			return resourcev2.Value{}, nil, err
		}
		draft, before[i] = next, old
	}
	return draft, before, nil
}

func planSet(value resourcev2.Value, steps []string, change *resourcev2.PlanChange) (resourcev2.Value, resourcev2.Value, error) {
	var none resourcev2.Value
	misfit := func() (resourcev2.Value, resourcev2.Value, error) {
		return none, none, planRefusal(fmt.Sprintf("The plan does not fit the object: it cannot %s %s.", change.Op, visibleText(change.Path)))
	}
	if value.Kind != planMapKind {
		return misfit()
	}
	member, held := value.Map[steps[0]]
	copied := value
	copied.Map = maps.Clone(value.Map)
	if copied.Map == nil {
		copied.Map = map[string]resourcev2.Value{}
	}
	if len(steps) > 1 {
		if !held {
			if change.Op != resourcev2.PlanAdd {
				return misfit()
			}
			member = emptyPlanMap()
		}
		next, old, err := planSet(member, steps[1:], change)
		if err != nil {
			return none, none, err
		}
		copied.Map[steps[0]] = next
		return copied, old, nil
	}
	if held == (change.Op == resourcev2.PlanAdd) {
		return misfit()
	}
	if change.Op == resourcev2.PlanRemove {
		delete(copied.Map, steps[0])
		return copied, member, nil
	}
	if change.Value == nil {
		return misfit()
	}
	copied.Map[steps[0]] = *change.Value
	return copied, member, nil
}

// emptyPlanMap is a map with no member.
func emptyPlanMap() resourcev2.Value {
	var empty resourcev2.Value
	empty.Kind, empty.Map = planMapKind, map[string]resourcev2.Value{}
	return empty
}

func planRefusal(message string) error {
	return &resourcev2.ResourceOperationError{
		Code: actionInvalidCode, Title: "The plan cannot be used", Message: message, Suggestions: nil, Err: nil, Fields: nil,
	}
}

// visibleText makes what a plugin or an object wrote show as it is: a control, a line break or a mark that turns the
// direction of text is spelled out, so that no line of a question reads as something else than it says.
func visibleText(text string) string {
	hidden := func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }
	if strings.IndexFunc(text, hidden) < 0 {
		return text
	}
	var out strings.Builder
	for _, r := range text {
		if hidden(r) {
			quoted := strconv.QuoteRuneToASCII(r)
			out.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		out.WriteRune(r)
	}
	return out.String()
}
