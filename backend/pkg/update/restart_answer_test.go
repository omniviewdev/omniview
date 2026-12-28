package update

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// The restart's own question shows a list of the active work: its yes covers what that list named, and nothing opened since. Where there is
// more by now, on any system, nothing ends and the page asks again with a new list.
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
		require.ErrorIs(t, s.Restart(true), errActiveWorkBlocksRestart)
		require.Empty(t, carried)

		s.ActiveWork()
		work = work[1:] // One that ended since is no reason to ask again.
		require.NoError(t, s.Restart(true))

		require.Equal(t, []string{"3 terminals, 1 port forward", "3 terminals, 1 port forward"}, carried, "before the unpacking and before the swap")
	}
}

// As many as were listed is not enough: a terminal that was opened in place of a listed one was named to nobody. A log stream that started again is
// no new work, and a terminal in which another program runs by now is the one that was listed.
func TestARestartKnowsTheListedTerminalsFromOthers(t *testing.T) {
	listed := []ActiveWork{{Kind: activeWorkTerminal, Description: "zsh", id: "a"}, {Kind: activeWorkTerminal, Description: "zsh", id: "b"}, {Kind: activeWorkLogStream, Description: "web"}}
	require.False(t, moreWork(listed, []ActiveWork{{Kind: activeWorkTerminal, Description: "zsh (running vim)", id: "b"}, {Kind: activeWorkLogStream, Description: "api"}}))
	require.True(t, moreWork(listed, []ActiveWork{{Kind: activeWorkTerminal, Description: "zsh", id: "a"}, {Kind: activeWorkTerminal, Description: "zsh", id: "c"}}))
	require.True(t, moreWork(listed, []ActiveWork{{Kind: activeWorkPortForward, id: "a"}}))
	require.True(t, moreWork(nil, listed))
}

// The unpacking takes a while, and the windows stay in use: what is opened meanwhile is not ended either, and the update stays ready.
func TestWorkOpenedWhileARestartUnpacksIsNotEnded(t *testing.T) {
	s, _, _ := newCachedTestService(t)
	work := []ActiveWork{{Kind: activeWorkTerminal, Description: "one"}}
	s.listActiveWork = func() []ActiveWork { return work }
	s.restartApp = func(context.Context) error { require.Fail(t, "the app restarted"); return nil }
	asked := 0
	s.prepareEnd = func(context.Context, actions.AlsoEnds) (func(), error) {
		if asked++; asked == 1 {
			work = append(work, ActiveWork{Kind: activeWorkTerminal, Description: "opened during the unpacking"})
		}
		return func() {}, nil
	}
	s.ActiveWork()

	require.ErrorIs(t, s.Restart(true), errActiveWorkBlocksRestart)

	require.Equal(t, 1, asked, "the page asks, not the host")
	status := s.Status()
	require.Empty(t, status.Error, "a question to ask again is no failure of the update")
	require.True(t, s.ready)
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

// countedTerminals is all terminals, and those of them that have more than a shell at its prompt.
type countedTerminals struct{ all, busy int }

func (c countedTerminals) CountSessions(string, string) int { return c.all }
func (c countedTerminals) CountBusySessions() int           { return c.busy }

func TestWhatElseADisconnectEnds(t *testing.T) {
	none := func() int { return 0 }
	require.Empty(t, EndsWith(countedTerminals{}, countedSessions(0), none, false)("p", "c").String())
	for _, onlyRunning := range []bool{false, true} {
		ends := EndsWith(countedTerminals{all: 2, busy: 0}, countedSessions(1), func() int { return 1 }, onlyRunning)
		require.Equal(t, "2 terminals, 1 port forward", ends("p", "c").String(), "a disconnect ends a shell at its prompt too, on every system")
	}
}

// A quit counts what a disconnect counts, and the open questions.
func TestWhatElseAQuitEnds(t *testing.T) {
	asking := func() int { return 1 }
	require.Equal(t, "2 terminals, 1 port forward, 1 open question",
		EndsWith(countedTerminals{all: 2, busy: 1}, countedSessions(1), asking, false)("", "").String())
}

// A quit on macOS asks only where something runs: a shell at its prompt and an open question are no reason to.
func TestWhatElseAQuitOnMacOSEnds(t *testing.T) {
	asking := func() int { return 1 }
	require.Empty(t, EndsWith(countedTerminals{all: 3, busy: 0}, countedSessions(0), asking, true)("", "").String())
	require.Equal(t, "1 terminal", EndsWith(countedTerminals{all: 3, busy: 1}, countedSessions(0), asking, true)("", "").String())
	require.Equal(t, "2 port forwards", EndsWith(countedTerminals{all: 1, busy: 0}, countedSessions(2), asking, true)("", "").String())
}
