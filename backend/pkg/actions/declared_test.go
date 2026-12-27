package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// What was listed for a run is what the host knows of its opposite afterwards, also when the list is too old to run by.
func TestDeclaredAnswersAnActionThatWasListed(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	hub, _, ctx := newPipelineGuardHub(t, fixture, nil)
	input := pipelineGuardRequest(fixture)
	typ := input.TypeTarget.Type
	_, listed := hub.Declared(pipelineGuardPlugin, input.Route, typ, fixture.list[0].ID)
	require.False(t, listed)
	_, _, err := hub.ObserveActions(ctx, pipelineGuardPlugin, input.Route, typ)
	require.NoError(t, err)
	got, listed := hub.Declared(pipelineGuardPlugin, input.Route, typ, fixture.list[0].ID)
	require.True(t, listed)
	require.Equal(t, sdkaction.ScopeType, got.Scope)
	got, listed = hub.Declared(pipelineGuardPlugin, input.Route, typ, "absent")
	require.True(t, listed, "a list that lacks the action is still a list")
	require.Empty(t, got.ID)
}
