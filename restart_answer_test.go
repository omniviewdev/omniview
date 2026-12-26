package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// The restart's own question shows a list of the active work: its yes covers what that list named, and nothing opened since.
func TestARestartsYesCoversWhatItsListNamed(t *testing.T) {
	for _, confirmed := range []bool{false, true} {
		s, _, _ := newCachedTestService(t)
		work := []ActiveWork{{Kind: activeWorkTerminal, Description: "one"}, {Kind: activeWorkTerminal, Description: "two"}, {Kind: activeWorkPortForward, Description: "web"}}
		s.listActiveWork = func() []ActiveWork { return work }
		s.restartApp = func(context.Context) error { return nil }
		var carried []string
		s.prepareEnd = func(_ context.Context, said actions.AlsoEnds) (func(), error) {
			carried = append(carried, said.String())
			return func() {}, nil
		}
		s.ActiveWork()
		work = append(work, ActiveWork{Kind: activeWorkTerminal, Description: "opened after the list was shown"})

		if !confirmed {
			require.ErrorIs(t, s.Restart(false), errActiveWorkBlocksRestart)
			require.Empty(t, carried)
			continue
		}
		require.NoError(t, s.Restart(true))

		require.Equal(t, []string{"2 terminals, 1 port forward", "2 terminals, 1 port forward"}, carried, "before the unpacking and before the swap")
	}
}

// A call that was shown no list, as a plugin's page can make one, carries no yes: the host asks.
func TestARestartThatWasShownNoListCarriesNoYes(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	s.restartApp = func(context.Context) error { return nil }
	s.prepareEnd = func(_ context.Context, said actions.AlsoEnds) (func(), error) {
		require.Empty(t, said.String())
		return func() {}, nil
	}

	require.NoError(t, s.Restart(true))
}
