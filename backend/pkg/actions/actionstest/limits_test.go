package actionstest_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions/actionstest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func TestFirstSentenceStopsAtAStopThatWhiteSpaceFollows(t *testing.T) {
	for text, want := range map[string]string{
		"One. Two.":           "One.",
		"Really? Yes.":        "Really?",
		"Stop! Go on.":        "Stop!",
		"e.g. this":           "e.g.",
		"v1.2 is the version": "v1.2 is the version",
		"No stop":             "No stop",
		"Ends here.":          "Ends here.",
		"":                    "",
	} {
		require.Equal(t, want, actionstest.FirstSentence(text), text)
	}
}

func descriptor(description string) sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: "omniview/fixture.echo.v1", Label: "Echo", Description: description,
		Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead,
	}
}

func TestSearchLimitsHoldTheFirstSentenceToOneHundredAndSixtyCharacters(t *testing.T) {
	require.NoError(t, actionstest.SearchLimits(descriptor(strings.Repeat("é", 159)+".")), "160 characters pass, counted as characters")
	require.Error(t, actionstest.SearchLimits(descriptor(strings.Repeat("é", 160)+".")))
	require.NoError(t, actionstest.SearchLimits(descriptor("Short. "+strings.Repeat("x", 500))), "only the first sentence is held to 160")
	// This copy is compared with the SDK's authoring rules at the pin bump.
	const lead = "Short. "
	require.NoError(t, actionstest.SearchLimits(descriptor(lead+strings.Repeat("x", 1024-len(lead)))), "a description of exactly 1,024 characters is admitted")
	require.Error(t, actionstest.SearchLimits(descriptor(lead+strings.Repeat("x", 1025-len(lead)))), "a description of 1,025 characters is refused")
}

func TestSearchLimitsHoldTheLabelToSixtyFourCharacters(t *testing.T) {
	long := descriptor("Echoes.")
	long.Label = strings.Repeat("é", 64)
	require.NoError(t, actionstest.SearchLimits(long))
	long.Label += "é"
	require.Error(t, actionstest.SearchLimits(long))
}
