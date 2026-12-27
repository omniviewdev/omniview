package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// An agent whose question nobody saw is not told that the person said no.
func TestAnAgentThatNobodyWasAskedForIsToldSo(t *testing.T) {
	for _, reason := range []string{"busy", "unseen"} {
		require.Contains(t, consentError(reason).message(), "nobody was asked")
		require.Equal(t, sdkaction.OutcomeCancelled, consentError(reason).outcome())
	}
	require.Equal(t, sdkaction.OutcomeCancelled, errConsentUnavailable.outcome(), "a question that was not shown is no no")
	require.Equal(t, sdkaction.OutcomeDenied, consentError("denied").outcome())
}
