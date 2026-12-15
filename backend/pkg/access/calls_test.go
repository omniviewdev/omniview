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

func TestAPrincipalThatLoopsKeepsThePoolFromNoOtherPrincipal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := access.NewCalls()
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
		calls := access.NewCalls()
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
		calls := access.NewCalls()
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
		calls := access.NewCalls()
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
	calls := access.NewCalls()

	release, err := calls.Take(t.Context(), invocation.Principal{}, nil)

	require.ErrorIs(t, err, access.ErrBusy)
	require.Nil(t, release)
}
