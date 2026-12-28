package update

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

type countedSessions int

func (c countedSessions) CountSessions(string, string) int { return int(c) }

func TestWhatElseADisconnectEnds(t *testing.T) {
	none := func() int { return 0 }
	require.Empty(t, EndsWith(countedSessions(0), countedSessions(0), none, true)("p", "c").String())
	require.Equal(t, "2 terminals, 1 port forward", EndsWith(countedSessions(2), countedSessions(1), func() int { return 1 }, true)("p", "c").String())
}

// A quit counts what a disconnect counts, and the open questions; the system says whether it asks about them.
func TestWhatElseAQuitEnds(t *testing.T) {
	asking := func() int { return 1 }
	require.Equal(t, "2 terminals, 1 port forward, 1 open question", EndsWith(countedSessions(2), countedSessions(1), asking, true)("", "").String())
	require.Empty(t, EndsWith(countedSessions(2), countedSessions(1), asking, false)("", "").String(), "a system whose quit asks nothing of them")
}
