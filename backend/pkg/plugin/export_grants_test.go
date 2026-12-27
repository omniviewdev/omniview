package plugin

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// A group asked for one operation is narrowed to what the grants of that operation hold, never another grant's types.
func TestExportedWithinKeepsEachGrantToItsOperations(t *testing.T) {
	owner := config.PluginMeta{ID: "owner", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{
		Operations: []string{"update"}, ResourceTypes: []string{"acme:g/pools"},
		Grants: []config.RequirementGrant{{Operations: []string{"get"}, ResourceTypes: []string{"acme:g/overlays"}}},
	}}}

	assert.Equal(t, []string{"acme:g/pools"}, exportedWithin(owner, config.ConnectionPair{Operation: "update", ResourceType: "acme:g/*"}))
	assert.Equal(t, []string{"acme:g/overlays"}, exportedWithin(owner, config.ConnectionPair{Operation: "get", ResourceType: "acme:g/*"}))
}
