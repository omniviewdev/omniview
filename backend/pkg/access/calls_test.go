package access_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// fill takes the most places a principal may, and returns what gives them back.
func fill(t *testing.T, calls *access.Calls, principal invocation.Principal) []func() {
	t.Helper()
	var releases []func()
	for range access.CallLimit(principal.Kind()) {
		release, err := calls.Take(t.Context(), principal, nil)
		require.NoError(t, err)
		releases = append(releases, release)
	}
	return releases
}

// hostWindows is the realm that says which windows the host created itself.
type hostWindows map[invocation.Principal]bool

func (h hostWindows) HostWindow(principal invocation.Principal) bool { return h[principal] }

// expired is a wait that is over: a place that is not free is refused with it at once.
func expired() <-chan time.Time {
	over := make(chan time.Time)
	close(over)
	return over
}

func TestAPrincipalThatLoopsKeepsThePoolFromNoOtherPrincipal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := access.NewCalls(nil)
		looping, person := agent(), window()
		fill(t, calls, looping)

		refused := make(chan error, 1)
		go func() {
			_, err := calls.Take(t.Context(), looping, time.After(250*time.Millisecond))
			refused <- err
		}()
		synctest.Wait()
		_, err := calls.Take(t.Context(), person, nil)
		require.NoError(t, err, "a window still gets its place while the agent holds all of its own")
		_, err = calls.Take(t.Context(), agent(), nil)
		require.NoError(t, err, "and so does another agent")

		time.Sleep(250 * time.Millisecond)
		synctest.Wait()
		require.ErrorIs(t, <-refused, access.ErrBusy, "the call that waited past its time is refused")
	})
}

func TestAPrincipalThatIsAtItsLimitWaitsForOneOfItsOwnCallsToEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := access.NewCalls(nil)
		looping := plugin("p1")
		releases := fill(t, calls, looping)

		taken := make(chan error, 1)
		go func() {
			release, err := calls.Take(t.Context(), looping, nil)
			if err == nil {
				defer release()
			}
			taken <- err
		}()
		synctest.Wait()
		select {
		case err := <-taken:
			t.Fatalf("a call took a place while the principal held its most, and ended with %v", err)
		default:
		}

		releases[0]()
		synctest.Wait()
		require.NoError(t, <-taken, "a place a call gave back is the next one's")
	})
}

func TestACallThatWaitsEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := access.NewCalls(nil)
		looping := agent()
		fill(t, calls, looping)
		ctx, cancel := context.WithCancel(t.Context())

		ended := make(chan error, 1)
		go func() {
			_, err := calls.Take(ctx, looping, nil)
			ended <- err
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()

		require.ErrorIs(t, <-ended, context.Canceled)
	})
}

func TestAPlaceIsGivenBackOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := access.NewCalls(nil)
		looping := agent()
		releases := fill(t, calls, looping)

		releases[0]()
		releases[0]()
		releases[0]()
		_, err := calls.Take(t.Context(), looping, nil)
		require.NoError(t, err)
		_, err = calls.Take(t.Context(), looping, time.After(time.Second))
		require.Error(t, err, "a place that was given back three times was still only one place")
	})
}

func TestAKindThatMayRunNoCallIsRefusedAtOnce(t *testing.T) {
	calls := access.NewCalls(nil)

	release, err := calls.Take(t.Context(), invocation.Principal{}, nil)

	require.ErrorIs(t, err, access.ErrBusy)
	require.Nil(t, release)
}

// Each page of a browser is a principal of its own, and one principal may run half of the pool: two pages that loop would hold all of it if the limit were the principal's
// alone. The guests of the host, which no window of the host created, run half of the pool together, and the windows the host created itself, and the host, are never
// refused for it: they always reach the other half.
func TestTheGuestsOfTheHostTogetherRunNoMoreThanHalfThePool(t *testing.T) {
	require.Equal(t, access.CallPool/2, access.GuestPool)
	person, otherWindow := window(), window()
	calls := access.NewCalls(hostWindows{person: true, otherWindow: true})
	pages := []invocation.Principal{window(), window(), window()}

	fill(t, calls, pages[0])
	_, err := calls.Take(t.Context(), pages[1], expired())
	require.ErrorIs(t, err, access.ErrBusy, "a second page finds the share of the guests taken by the first")
	_, err = calls.Take(t.Context(), pages[2], expired())
	require.ErrorIs(t, err, access.ErrBusy)

	fill(t, calls, person)
	fill(t, calls, otherWindow)
	_, err = calls.Take(t.Context(), host(), expired())
	require.NoError(t, err, "the windows of the host and the host are never refused for what the guests run")
}

func TestAGuestThatEndsACallLeavesItsPlaceToAnotherGuest(t *testing.T) {
	calls := access.NewCalls(hostWindows{})
	first, second := window(), window()
	releases := fill(t, calls, first)
	_, err := calls.Take(t.Context(), second, expired())
	require.ErrorIs(t, err, access.ErrBusy)

	releases[0]()

	_, err = calls.Take(t.Context(), second, expired())
	require.NoError(t, err, "the place that the first page gave back is the second page's")
	_, err = calls.Take(t.Context(), second, expired())
	require.ErrorIs(t, err, access.ErrBusy, "and it is the only one")
}

// A plugin, a plugin's view and an agent are guests as the pages of a browser are: the share of the guests is one for all of them, whatever each of them may run alone.
func TestEveryPrincipalThatIsNotThePersonsOwnIsAGuest(t *testing.T) {
	calls := access.NewCalls(hostWindows{})
	fill(t, calls, plugin("p1"))
	fill(t, calls, pluginUI("p2"))
	// 4 + 4 are the eight places of the guests.
	for name, principal := range map[string]invocation.Principal{"an agent": agent(), "a page of a browser": window(), "another plugin": plugin("p3")} {
		_, err := calls.Take(t.Context(), principal, expired())
		require.ErrorIs(t, err, access.ErrBusy, "%s finds the share of the guests taken by the plugins", name)
	}
	_, err := calls.Take(t.Context(), host(), expired())
	require.NoError(t, err)
}

// A window is a guest unless the realm says the host created it: a count that was given no realm takes every window for one.
func TestACountWithNoRealmTakesEveryWindowForAGuest(t *testing.T) {
	calls := access.NewCalls(nil)
	fill(t, calls, window())

	_, err := calls.Take(t.Context(), window(), expired())

	require.ErrorIs(t, err, access.ErrBusy)
}

// A place goes back to the share it was taken from, whatever the principal is by then: a window that closed is no longer the host's, and the places it held are still given
// back as the person's.
func TestAPlaceIsGivenBackToTheShareItWasTakenFrom(t *testing.T) {
	person := window()
	hosts := hostWindows{person: true}
	calls := access.NewCalls(hosts)
	releases := fill(t, calls, person)
	delete(hosts, person)

	for _, release := range releases {
		release()
	}

	first, second := window(), window()
	fill(t, calls, first)
	_, err := calls.Take(t.Context(), second, expired())
	require.ErrorIs(t, err, access.ErrBusy, "the places of the window that was the host's took nothing from the guests, and gave nothing back to them")
}
