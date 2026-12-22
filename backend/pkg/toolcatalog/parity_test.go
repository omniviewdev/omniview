package toolcatalog_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/toolcatalog"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The index says what the policy says of a read: a tool is a trusted read only where the host classifies it, as
// actions.AgentToolPolicy.TrustedReadOnly does of the class that each lane is dispatched as.
func TestTrustedReadIsThePolicysTrustedReadOnly(t *testing.T) {
	classes := map[toolcatalog.Lane]actions.AgentToolClass{ //nolint:exhaustive // An operation is checked below, by its name.
		toolcatalog.LaneAction:           actions.AgentResourceAction,
		toolcatalog.LaneConnectionAction: actions.AgentCustomTool,
		toolcatalog.LanePluginAction:     actions.AgentCustomTool,
		toolcatalog.LaneHost:             actions.AgentHostTool,
	}
	for lane, class := range classes {
		for _, effect := range []sdkaction.Effect{sdkaction.EffectRead, sdkaction.EffectWrite, sdkaction.EffectDestructive} {
			want := actions.AgentToolPolicy{Name: "tool", Class: class, ReadOnlyHint: effect == sdkaction.EffectRead}.TrustedReadOnly()
			assert.Equal(t, want, toolcatalog.TrustedRead(lane, "tool", effect), "%s %s", lane, effect)
		}
	}
	// An operation is dispatched as a host tool, and is read-only when its group is: the read and the telemetry ones.
	for op, readOnly := range map[string]bool{"get": true, "query.cel": true, "logs": true, "create": false, "delete": false} {
		want := actions.AgentToolPolicy{Name: "tool", Class: actions.AgentHostTool, ReadOnlyHint: readOnly}.TrustedReadOnly()
		assert.Equal(t, want, toolcatalog.TrustedRead(toolcatalog.LaneOp, op, ""), "%s", op)
	}
}
