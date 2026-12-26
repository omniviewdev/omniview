package mcprelay

import (
	"regexp"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// listedPropertyName is a name of an argument that the clients of the models send on: what Claude Code asks of a property at the top of a schema.
var listedPropertyName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// refuseUnlistable gives every tool of the catalog whose input schema a client would leave out without a word the status that says so, and answers why, by the tool's
// name, with the tools that [toolInfo] refused. The input schema of a tool is one object: the APIs of the models take no union, condition or reference at its top. What depends on another argument is said in the
// descriptions, and checked by the host. It is asked of the whole catalog, of the host's own tools, the grouped ones and the plugins', so no other code has to know it.
func refuseUnlistable(catalog []ToolInfo) map[string]string {
	var refused map[string]string
	for i := range catalog {
		tool := &catalog[i]
		name, why := tool.MCPName, ""
		switch {
		case tool.refusal != "":
			name, why = echoedName(name), tool.refusal // The name may be anything that a plugin wrote.
		case tool.Status == StatusOK:
			why = unlistableSchema(tool.InputSchema)
		}
		if why == "" {
			continue
		}
		if tool.Status == StatusOK {
			tool.Status = StatusInvalidSchema
		}
		if refused == nil {
			refused = map[string]string{}
		}
		refused[name] = why
	}
	return refused
}

func unlistableSchema(schema map[string]any) string {
	if schema[actions.SchemaKeyType] != actions.SchemaTypeObject {
		return "the input schema is not an object"
	}
	for _, key := range [...]string{actions.SchemaKeyOneOf, "anyOf", "allOf", "not", "$ref", "if", "enum", actions.SchemaKeyConst} {
		if _, ok := schema[key]; ok {
			return key + " at the top of the input schema"
		}
	}
	properties, _ := schema[actions.SchemaKeyProperties].(map[string]any)
	for name := range properties {
		if !listedPropertyName.MatchString(name) {
			// The name is what a plugin wrote, and is not repeated.
			return "a property name of the input schema is not 1 to 64 of A-Z a-z 0-9 _ . -"
		}
	}
	return ""
}
