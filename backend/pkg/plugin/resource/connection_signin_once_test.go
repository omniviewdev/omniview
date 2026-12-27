package resource

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// refused has each connection refused by a press of a person, under the sign-in the plugin says of it.
func refused(t *testing.T, signIns map[string]string, ids ...string) *mortal {
	t.Helper()
	m := newMortal(t)
	m.mu.Lock()
	m.listed, m.signIns = ids, signIns
	m.mu.Unlock()
	_, err := m.ctrl.LoadConnections(testInvocationContext(), comebackPlugin)
	require.NoError(t, err)
	m.answers(refusesLogin)
	for _, id := range ids {
		_, err = m.wrap.ConnectConnection(testInvocationContext(), comebackPlugin, id)
		require.Error(t, err)
	}
	m.took()
	m.answers(nil)
	return m
}

func TestOneSignInBringsBackWhatWasRefusedForIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := map[string]string{"prod": "one", "stage": "one", "gone": "one", "other": "two"}
		m := refused(t, keys, "prod", "stage", "gone", "other", "silent")
		_, err := m.wrap.DisconnectConnection(testInvocationContext(), comebackPlugin, "gone", false)
		require.NoError(t, err)

		m.connect("prod")
		synctest.Wait()

		require.Equal(t, []string{"stage"}, m.took(), "not another sign-in, not what says none, not what a person closed")
		require.Equal(t, types.ConnectionStatusConnected, m.state("stage").Readiness)
		require.True(t, m.state("gone").Held)
		shown, err := m.ctrl.GetDisplayedConnection(testInvocationContext(), comebackPlugin, "stage")
		require.NoError(t, err)
		require.Empty(t, shown.UnpromptedSignIn)
		listed, err := m.ctrl.ListConnections(testInvocationContext(), comebackPlugin)
		require.NoError(t, err)
		for _, connection := range listed {
			require.Empty(t, connection.UnpromptedSignIn)
		}
	})
}

// One proof starts each once: what is refused again stays, and the success of another that the host started is no new proof.
func TestAConnectionThatIsRefusedAgainIsNotStartedAgainByTheSameProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := refused(t, map[string]string{"a": "one", "b": "one", "c": "one"}, "a", "b", "c")
		m.answers(func(_ context.Context, id string) error {
			if id == "c" {
				return resourcev2.NewError(unauthorizedCode, "")
			}
			return nil
		})

		m.connect("a")
		synctest.Wait()

		require.Equal(t, []string{"b", "c"}, m.took())
		require.Equal(t, types.ConnectionStatusUnauthorized, m.pageAsks("c"))
		require.Error(t, m.wrap.Ctrl.MayStartByItself(comebackPlugin, "c"))
	})
}

// says has a check of a connection answer code, or what it is where code is empty.
func (m *mortal) says(id string, code types.ConnectionStatusCode) {
	m.mu.Lock()
	m.checks = map[string]types.ConnectionStatusCode{}
	if code != "" {
		m.checks[id] = code
	}
	m.mu.Unlock()
	m.pageAsks(id)
}

func TestACheckThatFindsALoginGoodAgainBringsTheOthersBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := refused(t, map[string]string{"a": "one", "b": "one"}, "b")
		m.mu.Lock()
		m.listed = []string{"a", "b"}
		m.mu.Unlock()
		_, err := m.ctrl.LoadConnections(testInvocationContext(), comebackPlugin)
		require.NoError(t, err)
		m.connect("a")
		synctest.Wait()
		m.took()
		// a connected by a press brought b back: have both refused since, and only a check of a say that the login is good.
		m.says("b", types.ConnectionStatusUnauthorized)
		m.says("a", types.ConnectionStatusUnauthorized)
		require.Empty(t, m.took())

		m.says("a", "")
		synctest.Wait()

		require.Equal(t, []string{"b"}, m.took())
	})
}

func TestNothingIsStartedForASignInThatTheReadChanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := refused(t, map[string]string{"a": "one", "b": "one", "c": "two"}, "a", "b", "c")
		m.mu.Lock()
		m.reread = map[string]string{"a": "two", "b": "one", "c": "two"}
		m.mu.Unlock()

		m.connect("a")
		synctest.Wait()

		require.Empty(t, m.took())
	})
}

func TestAConnectionThatPointsElsewhereNowIsNotStartedByAProof(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMortal(t)
		m.mu.Lock()
		m.listed, m.signIns, m.targets = []string{"a", "b"}, map[string]string{"a": "one", "b": "one"}, map[string]string{"b": "sha256:x"}
		m.mu.Unlock()
		_, err := m.ctrl.LoadConnections(testInvocationContext(), comebackPlugin)
		require.NoError(t, err)
		m.connect("b")
		m.says("b", types.ConnectionStatusUnauthorized)
		m.mu.Lock()
		m.targets = map[string]string{"b": "sha256:y"}
		m.mu.Unlock()

		m.connect("a")
		synctest.Wait()

		require.Empty(t, m.took())
	})
}
