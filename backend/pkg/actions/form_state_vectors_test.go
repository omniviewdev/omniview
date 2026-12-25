package actions

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// TestFormStateVectorsAreWhatTheSDKReads holds testdata/form_state.json to resourcev2.ParseFormState. The window reads a form's state
// itself (ui-next/plugins/host/actions/formState.ts) and is tested against the same file, so that the two readings cannot drift.
func TestFormStateVectorsAreWhatTheSDKReads(t *testing.T) {
	read, err := os.ReadFile("testdata/form_state.json")
	require.NoError(t, err)
	var fixture struct {
		Params sdkaction.Schema `json:"params"`
		Cases  []struct {
			Name   string                    `json:"name"`
			Result resourcev2.Value          `json:"result"`
			Fields map[string]map[string]any `json:"fields"`
		} `json:"cases"`
	}
	require.NoError(t, json.Unmarshal(read, &fixture))
	require.NotEmpty(t, fixture.Cases)

	for _, vector := range fixture.Cases {
		state, refused := resourcev2.ParseFormState(vector.Result, fixture.Params)
		if vector.Fields == nil {
			require.Error(t, refused, vector.Name)
			continue
		}
		require.NoError(t, refused, vector.Name)
		require.Equal(t, vector.Fields, asTheVectorsWriteIt(state), vector.Name)
	}
}

// asTheVectorsWriteIt is a form state as the vectors write one: every scalar as a text or a yes or no.
func asTheVectorsWriteIt(state resourcev2.FormState) map[string]map[string]any {
	written := make(map[string]map[string]any, len(state.Fields))
	for name, field := range state.Fields {
		members := map[string]any{}
		for member, value := range map[string]*resourcev2.Value{"current": field.Current, "minimum": field.Minimum, "maximum": field.Maximum} {
			if value != nil {
				members[member] = scalarAsWritten(*value)
			}
		}
		for member, text := range map[string]string{"unit": field.Unit, "setBy": field.SetBy} {
			if text != "" {
				members[member] = text
			}
		}
		written[name] = members
	}
	return written
}

func scalarAsWritten(value resourcev2.Value) any {
	switch value.Kind {
	case "bool":
		return value.Bool
	case "string":
		return value.String
	case "int64":
		return value.Int
	case "uint64":
		return value.Uint
	default:
		return strconv.FormatFloat(value.Double, 'g', -1, 64)
	}
}
