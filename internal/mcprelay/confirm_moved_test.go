package mcprelay

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// An agent's question about a connection that now reaches another system closes: a yes to it could no longer do anything.
func TestAQuestionAboutAConnectionThatMovedCloses(t *testing.T) {
	a, _, tool, ctx := authorityFixture(t)
	bound, err := a.Bind(ctx, tool, "north", []byte(`{}`))
	require.NoError(t, err)
	presenter := newControlledConsent()
	relay := &Relay{authority: a, broker: actions.NewBroker(presenter)}
	resolved := make(chan error, 1)
	go func() {
		resolved <- relay.askConsent(bound, relay.requests.enter(request{}, ""), a.confirmation(bound, true), a.Approve)
	}()
	shown := presenter.next(t)

	relay.ConnectionMoved(tool.PluginID, "south", "South now points at another cluster.")
	require.NoError(t, shown.ctx.Err(), "another connection's question stays")
	relay.ConnectionMoved(tool.PluginID, "north", "")
	require.NoError(t, shown.ctx.Err(), "a move that was undone meanwhile says nothing, and closes nothing")
	relay.ConnectionMoved(tool.PluginID, "north", "North now points at another cluster.")

	err = receiveRelay(t, resolved)
	require.ErrorIs(t, err, errConsentMoved)
	require.EqualError(t, err, "North now points at another cluster. A yes can no longer work.")
}

// Rules that are not loaded may give a connection something: it is not taken for one nothing was given to.
func TestARelayWithoutItsRulesCannotSayThatNothingWasGiven(t *testing.T) {
	require.True(t, (&Relay{}).HasConnectionGrants("plugin", "north"))
}
