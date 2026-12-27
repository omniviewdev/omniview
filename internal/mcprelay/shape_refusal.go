package mcprelay

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// The sentences of a refusal of arguments, before the place.
const (
	resourceShapeRefused = "arguments do not match live resource schema"
	toolShapeRefused     = "arguments do not match the tool's schema"
)

// shapeRefusal is what an agent is told of arguments that a live schema refused: the first place where they differ, and what is expected there. The words of the
// validator are not passed on, as they repeat what was sent, which can be a secret. What is expected is of the catalog, which a plugin wrote: it is data, in the envelope.
func shapeRefusal(pluginID, refused string, schema *jsonschema.Schema, arguments map[string]any) error {
	if place := (shapeWalk{patterns: map[string]*regexp.Regexp{}}).misshapen(schema, arguments, "arguments"); place != "" {
		return errors.New(refused + ": " + echoed(pluginID, place))
	}
	return errors.New(refused)
}

// shapeWalk is one walk over a schema. A list has one pattern for each of its entries, and it is compiled once.
type shapeWalk struct{ patterns map[string]*regexp.Regexp }

// misshapen is the first place at or below at where value is not what schema expects, and what that is, or nothing where it finds none. It knows the keywords that the
// tools of a catalog have. It only explains: what is refused is the validator's to say. A name or a value that was sent is in no answer.
func (w shapeWalk) misshapen(schema *jsonschema.Schema, value any, at string) string {
	if schema.Type != "" && !isOfType(value, schema.Type) {
		return at + ": expected " + schema.Type
	}
	if schema.Const != nil {
		if !sameJSON(*schema.Const, value) {
			return at + ": expected " + jsonText(*schema.Const)
		}
		return ""
	}
	if len(schema.Enum) > 0 && !slices.ContainsFunc(schema.Enum, func(one any) bool { return sameJSON(one, value) }) {
		return at + ": expected one of " + jsonTexts(schema.Enum)
	}
	if len(schema.OneOf) > 0 {
		return w.misshapenAlternative(schema.OneOf, value, at)
	}
	switch value := value.(type) {
	case string:
		return w.misshapenText(schema, value, at)
	case []any:
		return w.misshapenList(schema, value, at)
	case map[string]any:
		return w.misshapenObject(schema, value, at)
	}
	return ""
}

func (w shapeWalk) misshapenText(schema *jsonschema.Schema, value, at string) string {
	length := utf8.RuneCountInString(value)
	switch {
	case schema.MinLength != nil && length < *schema.MinLength:
		return fmt.Sprintf("%s: expected at least %d characters", at, *schema.MinLength)
	case schema.MaxLength != nil && length > *schema.MaxLength:
		return fmt.Sprintf("%s: expected at most %d characters", at, *schema.MaxLength)
	case schema.Pattern != "":
		pattern, known := w.patterns[schema.Pattern]
		if !known {
			pattern, _ = regexp.Compile(schema.Pattern) // The schema was resolved, so it compiles.
			w.patterns[schema.Pattern] = pattern
		}
		if pattern != nil && !pattern.MatchString(value) {
			return at + ": expected text of the form " + schema.Pattern
		}
	}
	return ""
}

func (w shapeWalk) misshapenList(schema *jsonschema.Schema, value []any, at string) string {
	switch {
	case schema.MinItems != nil && len(value) < *schema.MinItems:
		return fmt.Sprintf("%s: expected at least %d entries", at, *schema.MinItems)
	case schema.MaxItems != nil && len(value) > *schema.MaxItems:
		return fmt.Sprintf("%s: expected at most %d entries", at, *schema.MaxItems)
	case schema.Items == nil:
		return ""
	}
	for i, entry := range value {
		if place := w.misshapen(schema.Items, entry, at+"["+strconv.Itoa(i)+"]"); place != "" {
			return place
		}
	}
	return ""
}

func (w shapeWalk) misshapenObject(schema *jsonschema.Schema, value map[string]any, at string) string {
	missing := slices.DeleteFunc(slices.Sorted(slices.Values(schema.Required)), func(name string) bool { _, ok := value[name]; return ok })
	if len(missing) > 0 {
		return at + ": missing " + strings.Join(missing, ", ")
	}
	for _, name := range slices.Sorted(maps.Keys(value)) {
		property, known := schema.Properties[name]
		place := at + "." + name
		if !known {
			// The name is what was sent, and is not said.
			property, place = schema.AdditionalProperties, at+".*"
		}
		switch {
		case property == nil:
		case !known && property.Not != nil:
			// The connection is the relay's own argument, and not one of these.
			names := slices.DeleteFunc(slices.Sorted(maps.Keys(schema.Properties)), func(name string) bool { return name == actions.MCPConnectionID })
			return at + ": a name that is not known, expected of " + strings.Join(names, ", ")
		default:
			if below := w.misshapen(property, value[name], place); below != "" {
				return below
			}
		}
	}
	return ""
}

// misshapenAlternative goes on in the alternative that the constants of value name, such as the kind of a tagged number. Where they name none, those are what is expected.
func (w shapeWalk) misshapenAlternative(alternatives []*jsonschema.Schema, value any, at string) string {
	object, _ := value.(map[string]any)
	if object == nil {
		return at + ": expected object"
	}
	for _, name := range slices.Sorted(maps.Keys(alternatives[0].Properties)) {
		var constants []any
		for _, alternative := range alternatives {
			property := alternative.Properties[name]
			if property == nil || property.Const == nil {
				continue
			}
			if sameJSON(*property.Const, object[name]) {
				return w.misshapen(alternative, value, at)
			}
			constants = append(constants, *property.Const)
		}
		if len(constants) == 0 {
			continue
		}
		if _, sent := object[name]; !sent {
			return at + ": missing " + name
		}
		return at + "." + name + ": expected one of " + jsonTexts(constants)
	}
	return ""
}

func isOfType(value any, want string) bool {
	switch value := value.(type) {
	case nil:
		return want == jsonNull
	case bool:
		return want == "boolean"
	case string:
		return want == actions.SchemaTypeString
	case float64:
		return want == "number" || want == "integer" && value == math.Trunc(value)
	case []any:
		return want == actions.SchemaTypeArray
	case map[string]any:
		return want == actions.SchemaTypeObject
	}
	return true
}

func sameJSON(a, b any) bool {
	switch a := a.(type) {
	case string:
		return a == b
	case bool:
		return a == b
	}
	return jsonText(a) == jsonText(b)
}

func jsonText(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

func jsonTexts(values []any) string {
	texts := make([]string, len(values))
	for i, value := range values {
		texts[i] = jsonText(value)
	}
	return strings.Join(texts, ", ")
}
