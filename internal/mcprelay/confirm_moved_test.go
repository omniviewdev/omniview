package mcprelay

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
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

// anAccount is a host whose connections reach accounts.
type anAccount struct{ resource.Service }

func (anAccount) ConnectionReach(string, string) (string, string, string) {
	return "", "", "account"
}

// An agent is told of a move in the host's word for what the connection reaches, whether the move closed the question or was found after the yes.
func TestAnAgentIsToldOfAMoveInTheWordForTheConnection(t *testing.T) {
	relay := &Relay{connections: anAccount{}}
	for _, why := range []string{"North now points at another account.", ""} {
		moved := fmt.Errorf("asked: %w", movedQuestionError{why: why, reaches: relay.reachedNoun("plugin", "north")})
		result, err := toolResponse(t.Context(), ToolInfo{}, nil, nil, moved)
		said, failed := toolText(t, result, err)
		require.True(t, failed)
		require.Equal(t, "the connection now points at another account, so a yes can no longer work", said)
	}
	require.Equal(t, "cluster", (&Relay{}).reachedNoun("plugin", "north"))
}
