package resource

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A mutation takes the consent and the recheck of a window for a window alone. The host's own mutation and an agent's,
// which the relay has already asked about, take neither, and a kind with no rule here is refused, not let through as the
// host is.
func TestAMutationIsHeldToTheRuleOfItsCallersKind(t *testing.T) {
	for _, tc := range []struct {
		kind    invocation.Kind
		human   bool
		refused bool
	}{
		{invocation.KindHost, false, false},
		{invocation.KindWindow, true, false},
		{invocation.KindAgent, false, false},
		{invocation.KindPluginUI, false, true},
		{invocation.KindPlugin, false, true},
		{invocation.KindAutomation, false, true},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			human, err := mutationCaller(tc.kind)
			require.Equal(t, tc.human, human)
			if tc.refused {
				require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
			} else {
				require.NoError(t, err)
			}
		})
	}
}
