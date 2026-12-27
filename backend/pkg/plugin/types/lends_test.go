package types

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// What is lent is every type of every grant, and only an update of its own grant makes it changeable.
func TestLentTypesOfAllGrants(t *testing.T) {
	meta := config.PluginMeta{Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{
		Operations: []string{"get", "update"}, ResourceTypes: []string{"a", "*"},
		Grants: []config.RequirementGrant{{Operations: []string{"get"}, ResourceTypes: []string{"b", "a"}}},
	}}}

	assert.Equal(t, []LentType{{Type: "a", Changes: true}, {Type: "*"}, {Type: "b"}}, lentTypes(meta))
}
