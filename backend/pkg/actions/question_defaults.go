package actions

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// QuestionParameters is every parameter a question says an action runs with: what is sent, then, each named by its path and called by its
// schema's title, what the schema declares and nothing was sent for: the default that it fills in ([resourcev2.FillActionDefaults]), or,
// where it states none, that the parameter is not set. It is what a person approves, so it lists what they set too. Nil where there is none.
func QuestionParameters(descriptor *sdkaction.Descriptor, input resourcev2.Value) ([]access.Given, error) {
	parameters, err := givenParameters(input)
	schema := descriptor.ParamsSchema
	if err != nil || schema == nil {
		return parameters, err
	}
	for i, sent := range parameters {
		parameters[i].Name, parameters[i].Label = parameterPath("", sent.Name), schema.Properties[sent.Name].Title
	}
	filled, err := resourcev2.FillActionDefaults(descriptor, input)
	if err != nil {
		return nil, err
	}
	// An input of null stays null where nothing is filled: every parameter is still one that was not sent.
	if filled.Kind == mcpMapKind || filled.Kind == valueKindNull {
		if err = addedMembers("", schema.Properties, input, filled, &parameters); err != nil {
			return nil, err
		}
	}
	return parameters, nil
}

// parameterPath names one parameter apart from every other: a key that holds a sign of a path is written quoted, in brackets.
func parameterPath(path, key string) string {
	switch {
	case key == "" || strings.ContainsAny(key, `.[]"`):
		return path + "[" + strconv.Quote(key) + "]"
	case path == "":
		return key
	}
	return path + "." + key
}

// markFilled marks each parameter that the host took from the chosen object: fill is by a parameter's name, a given one by its path.
func markFilled(given []access.Given, fill map[string]string) {
	taken := make(map[string]bool, len(fill))
	for name := range fill {
		taken[parameterPath("", name)] = true
	}
	for i := range given {
		given[i].Filled = taken[given[i].Name]
	}
}

// addedDefaults appends what sent does not have, under the objects and lists that sent does have; property is their schema.
func addedDefaults(path string, property sdkaction.SchemaProperty, sent, filled resourcev2.Value, added *[]access.Given) error {
	switch {
	case filled.Kind == mcpMapKind:
		return addedMembers(path, property.Properties, sent, filled, added)
	case filled.Kind == "list" && len(sent.List) == len(filled.List) && property.Items != nil:
		for i := range filled.List {
			if err := addedDefaults(path+"["+strconv.Itoa(i)+"]", *property.Items, sent.List[i], filled.List[i], added); err != nil {
				return err
			}
		}
	}
	return nil
}

// addedMembers is addedDefaults of an object with those properties: a member that sent does not have is a default where filled has it,
// and else one that is not set.
func addedMembers(path string, properties map[string]sdkaction.SchemaProperty, sent, filled resourcev2.Value, added *[]access.Given) error {
	names := slices.AppendSeq(slices.Collect(maps.Keys(filled.Map)), maps.Keys(properties))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		at, member := parameterPath(path, name), properties[name]
		after, runs := filled.Map[name]
		if value, ok := sent.Map[name]; ok && sent.Kind == mcpMapKind {
			if err := addedDefaults(at, member, value, after, added); err != nil {
				return err
			}
			continue
		}
		if !runs {
			*added = append(*added, access.Given{Name: at, Value: "", Filled: false, Default: false, Label: member.Title, Unset: true})
			continue
		}
		text, err := parameterText(after)
		if err != nil {
			return err
		}
		*added = append(*added, access.Given{Name: at, Value: text, Filled: false, Default: true, Label: member.Title, Unset: false})
	}
	return nil
}
