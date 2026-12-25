package actions

import (
	"maps"
	"slices"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// parametersWithDefaults is what a question says an action uses where its schema fills in some of what input does not send
// ([resourcev2.FillActionDefaults]): what is sent, then each default by its path. Nil where nothing is filled in.
func parametersWithDefaults(descriptor *sdkaction.Descriptor, input resourcev2.Value) ([]access.Given, error) {
	filled, err := resourcev2.FillActionDefaults(descriptor, input)
	if err != nil {
		return nil, err
	}
	var added []access.Given
	if err = addedDefaults("", input, filled, &added); err != nil || added == nil {
		return nil, err
	}
	given, err := givenParameters(input)
	if err != nil {
		return nil, err
	}
	return append(given, added...), nil
}

// addedDefaults appends what filled has and sent does not, under the objects and lists that sent does have.
func addedDefaults(path string, sent, filled resourcev2.Value, added *[]access.Given) error {
	switch {
	case filled.Kind == "map":
		for _, name := range slices.Sorted(maps.Keys(filled.Map)) {
			at := name
			if path != "" {
				at = path + "." + name
			}
			if value, ok := sent.Map[name]; ok && sent.Kind == "map" {
				if err := addedDefaults(at, value, filled.Map[name], added); err != nil {
					return err
				}
				continue
			}
			text, err := parameterText(filled.Map[name])
			if err != nil {
				return err
			}
			*added = append(*added, access.Given{Name: at, Value: text, Filled: false, Default: true})
		}
	case filled.Kind == "list" && len(sent.List) == len(filled.List):
		for i := range filled.List {
			if err := addedDefaults(path+"["+strconv.Itoa(i)+"]", sent.List[i], filled.List[i], added); err != nil {
				return err
			}
		}
	}
	return nil
}
