package actions

import (
	"maps"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// questionParameters is every parameter a question says an action runs with: what is sent, then each default that its schema fills in
// ([resourcev2.FillActionDefaults]) by its path. It is what a person approves, so it lists what they set too. Empty where the action
// takes parameters and none has a value; nil where it takes none.
func questionParameters(descriptor *sdkaction.Descriptor, input resourcev2.Value) ([]access.Given, error) {
	filled, err := resourcev2.FillActionDefaults(descriptor, input)
	if err != nil {
		return nil, err
	}
	parameters, err := givenParameters(input)
	if err != nil {
		return nil, err
	}
	if err = addedDefaults("", input, filled, &parameters); err != nil {
		return nil, err
	}
	schema := descriptor.ParamsSchema
	if schema == nil {
		return parameters, nil
	}
	if parameters == nil && len(schema.Properties) > 0 {
		return []access.Given{}, nil
	}
	for i := range parameters {
		parameters[i].Label = schema.Properties[parameters[i].Name].Title
	}
	return parameters, nil
}

// addedDefaults appends what filled has and sent does not, under the objects and lists that sent does have.
func addedDefaults(path string, sent, filled resourcev2.Value, added *[]access.Given) error {
	switch {
	case filled.Kind == mcpMapKind:
		return addedMembers(path, sent, filled, added)
	case filled.Kind == "list" && len(sent.List) == len(filled.List):
		for i := range filled.List {
			if err := addedDefaults(path+"["+strconv.Itoa(i)+"]", sent.List[i], filled.List[i], added); err != nil {
				return err
			}
		}
	}
	return nil
}

// addedMembers is addedDefaults of an object: a member that sent does not have is a default.
func addedMembers(path string, sent, filled resourcev2.Value, added *[]access.Given) error {
	for _, name := range slices.Sorted(maps.Keys(filled.Map)) {
		at := name
		if path != "" {
			at = path + "." + name
		}
		if value, ok := sent.Map[name]; ok && sent.Kind == mcpMapKind {
			if err := addedDefaults(at, value, filled.Map[name], added); err != nil {
				return err
			}
			continue
		}
		text, err := parameterText(filled.Map[name])
		if err != nil {
			return err
		}
		*added = append(*added, access.Given{Name: at, Value: text, Filled: false, Default: true, Label: ""})
	}
	return nil
}
