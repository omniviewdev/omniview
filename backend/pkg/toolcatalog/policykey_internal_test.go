package toolcatalog

import (
	"testing"

	"github.com/stretchr/testify/assert"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func TestThePolicyKeyTable(t *testing.T) {
	for _, c := range []struct {
		lane    Lane
		name    string
		key     string
		trusted bool
	}{
		{LaneOp, "get", "fixture-plugin/resource/read", true},
		{LaneOp, "enumerate", "fixture-plugin/resource/read", true},
		{LaneOp, "query.cel", "fixture-plugin/resource/read", true},
		{LaneOp, "scope_values", "fixture-plugin/resource/read", true},
		{LaneOp, "create", "fixture-plugin/resource/write", false},
		{LaneOp, "update", "fixture-plugin/resource/write", false},
		{LaneOp, "delete", "fixture-plugin/resource/write", false},
		{LaneOp, "events", "fixture-plugin/resource/telemetry", true},
		{LaneOp, "health", "fixture-plugin/resource/telemetry", true},
		{LaneOp, "metrics", "fixture-plugin/resource/telemetry", true},
		{LaneOp, "logs", "fixture-plugin/resource/telemetry", true},
		{LaneOp, "unknown", "", false},
		{LaneAction, "get", "fixture-plugin/resource/action", false},
		{LaneConnectionAction, "drain", "fixture-plugin/drain", false},
		{LanePluginAction, "check", "fixture-plugin/check", false},
	} {
		assert.Equal(t, c.key, policyKey(c.lane, fixturePlugin, c.name), "%s %s", c.lane, c.name)
		assert.Equal(t, c.trusted, trustedRead(c.lane, c.name, sdkaction.EffectRead), "%s %s", c.lane, c.name)
	}
	assert.Equal(t, "omniview/graph.find.v1", policyKey(LaneHost, "omniview", "graph.find.v1"))
	assert.True(t, trustedRead(LaneHost, "graph.find.v1", sdkaction.EffectRead))
	for _, effect := range []sdkaction.Effect{sdkaction.EffectWrite, sdkaction.EffectDestructive, ""} {
		assert.False(t, trustedRead(LaneHost, "graph.find.v1", effect), "%q", effect)
	}
}
