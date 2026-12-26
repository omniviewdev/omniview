package leftopen

import (
	"math"
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Verdict is whether an action's conditions hold on a held record.
type Verdict string

const (
	Offered    Verdict = "offered"
	NotOffered Verdict = "notOffered"
	Unknown    Verdict = "unknown"
)

// Judge evaluates the conditions of an action on a record, as the window does (ui-next/plugins/host/actions/availability.ts).
// testdata/conditions.json is the table that both run. A field that a cut record does not have is unknown, never false.
// projectedFrom is the coverage kind before a field cut, empty for a record that was not cut.
func Judge(when []sdkaction.Condition, body resourcev2.Value, coverage resourcev2.Coverage, projectedFrom string) Verdict {
	if body.Kind != "map" {
		return Unknown
	}
	acquisition := projectedFrom
	if acquisition == "" {
		acquisition = coverage.Kind
	}
	if acquisition != "complete" && len(coverage.Paths) == 0 {
		return Unknown
	}
	verdict := Offered
	for _, condition := range when {
		value, found := fieldAt(body, condition.Field)
		if (projectedFrom != "" && !found) || (acquisition != "complete" && limited(coverage.Paths, condition.Field, found)) {
			verdict = Unknown
			continue
		}
		present := found && value.Kind != "null"
		var holds bool
		switch condition.Op {
		case sdkaction.ConditionEquals:
			holds = found && equal(value, condition.Value)
		case sdkaction.ConditionNotEquals:
			holds = !found || !equal(value, condition.Value)
		case sdkaction.ConditionPresent:
			holds = present
		case sdkaction.ConditionAbsent:
			holds = !present
		default:
			verdict = Unknown
			continue
		}
		if !holds {
			return NotOffered
		}
	}
	return verdict
}

func fieldAt(at resourcev2.Value, path []string) (resourcev2.Value, bool) {
	for _, key := range path {
		if at.Kind != "map" {
			return at, false
		}
		next, ok := at.Map[key]
		if !ok {
			return next, false
		}
		at = next
	}
	return at, true
}

var pointerEscape = strings.NewReplacer("~", "~0", "/", "~1")

// limited says whether a coverage path leaves the field not acquired.
func limited(paths, field []string, found bool) bool {
	var pointer strings.Builder
	for _, key := range field {
		pointer.WriteByte('/')
		_, _ = pointerEscape.WriteString(&pointer, key)
	}
	at := pointer.String()
	for _, path := range paths {
		if path == at || strings.HasPrefix(at, path+"/") || (!found && strings.HasPrefix(path, at+"/")) {
			return true
		}
	}
	return false
}

func equal(value resourcev2.Value, expected *sdkaction.Scalar) bool {
	if expected == nil || string(value.Kind) != string(expected.Kind) {
		return false
	}
	switch value.Kind {
	case "null":
		return true
	case "bool":
		return value.Bool == expected.Bool
	case "string":
		return value.String == expected.String
	case "int64":
		return value.Int == expected.Int
	case "uint64":
		return value.Uint == expected.Uint
	case "double":
		return math.Float64bits(value.Double) == math.Float64bits(expected.Double)
	case "timestamp":
		return value.Timestamp == expected.Timestamp
	}
	return false
}
