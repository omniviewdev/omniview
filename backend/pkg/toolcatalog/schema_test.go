package toolcatalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// A description that is too long to be read is not written out with the schema; the names and values stay.
func TestObjectSchemaBoundsDescriptionsBeforeItWritesThem(t *testing.T) {
	long := strings.Repeat("d", agentout.TextBytes+1)
	schema := &sdkaction.Schema{
		Description: long, AdditionalProperties: new(false), Required: []string{"name"},
		Properties: map[string]sdkaction.SchemaProperty{
			"name": {Type: sdkaction.SchemaString, Enum: []string{"a"}, Description: long},
			"many": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{
				Type: sdkaction.SchemaObject, Properties: map[string]sdkaction.SchemaProperty{"one": {Type: sdkaction.SchemaString, Description: long}},
			}},
		},
	}
	projected, ok := toolcatalog.ObjectSchema(schema)
	require.True(t, ok)
	encoded, err := json.Marshal(projected)
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"object","description":"Description too long to show.","additionalProperties":false,"required":["name"],"properties":{
		"name":{"type":"string","enum":["a"],"description":"Description too long to show."},
		"many":{"type":"array","items":{"type":"object","properties":{"one":{"type":"string","description":"Description too long to show."}}}}}}`, string(encoded))
	require.Equal(t, long, schema.Description, "the declaration is not changed")
	require.Equal(t, long, schema.Properties["many"].Items.Properties["one"].Description)
}
