package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
)

// The gate's reason is the host's own sentence. An agent reads it as a person does, and not that its class of failure was refused.
func TestAnAgentReadsWhyTheGateRefused(t *testing.T) {
	for _, tool := range []ToolInfo{{ReadOnly: false}, {ReadOnly: true}} {
		result, err := toolResponse(t.Context(), tool, nil, nil, apperror.ForResource(writegate.Refuse("prod-eu is read-only."), ""))
		require.NoError(t, err)
		said, failed := toolText(t, result, nil)
		require.True(t, failed)
		require.Equal(t, "prod-eu is read-only. Nothing was changed.", said)
	}
}
