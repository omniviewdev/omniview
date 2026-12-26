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
	_, found := hub.Declared(pipelineGuardPlugin, input.Route, typ, fixture.list[0].ID)
	require.False(t, found)
	_, _, err := hub.ObserveActions(ctx, pipelineGuardPlugin, input.Route, typ)
	require.NoError(t, err)
	got, found := hub.Declared(pipelineGuardPlugin, input.Route, typ, fixture.list[0].ID)
	require.True(t, found)
	require.Equal(t, sdkaction.ScopeType, got.Scope)
}
