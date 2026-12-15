package hubtest_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

func request() signals.QueryRequest {
	return signals.QueryRequest{
		Connection: "c1", Subjects: []signals.QuerySubject{hubtest.Subject(hubtest.Alpha, "c1", "pods", "a")}, Signals: []string{"cpu"},
		Window: signals.ReadWindow{Current: &signals.CurrentRead{At: 1, MaxSampleAge: 0}, Range: nil, Rows: nil}, Recipes: nil, Deadline: 1,
	}
}

func TestAHeldCallWaitsInTheProviderUntilTheGateIsReleasedAndIsLoggedWhenItComes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		release := fake.Hold()
		done := make(chan error, 1)
		go func() {
			_, err := fake.Query(t.Context(), request())
			done <- err
		}()
		synctest.Wait()
		require.Len(t, fake.Queries(), 1, "the call is logged while it waits")
		require.Empty(t, done)

		release()
		release() // A second release is not a second close.
		synctest.Wait()
		require.NoError(t, <-done)
	})
}

func TestAHeldCallEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := hubtest.NewFake()
		fake.Hold()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			_, err := fake.Describe(ctx, signals.DescribeRequest{Connection: "c1"})
			done <- err
		}()
		synctest.Wait()
		cancel()
		synctest.Wait()
		require.ErrorIs(t, <-done, context.Canceled)
	})
}

func TestInjectedErrorsAndScriptsAnswerInPlaceOfTheDefaults(t *testing.T) {
	fake := hubtest.NewFake()
	boom := errors.New("boom")
	fake.FailQuery(boom)
	_, err := fake.Query(t.Context(), request())
	require.ErrorIs(t, err, boom)

	fake.FailQuery(nil)
	frame := signals.NoData(signals.KindNumeric, signals.StatusMissing, "")
	fake.OnQuery(func(context.Context, signals.QueryRequest) (signals.QueryResponse, error) {
		return signals.QueryResponse{Frames: []signals.Frame{frame}, NextCursor: ""}, nil
	})
	response, err := fake.Query(t.Context(), request())
	require.NoError(t, err)
	require.Equal(t, []signals.Frame{frame}, response.Frames)

	fake.SetCatalog(signals.Catalog{Descriptors: nil, Epoch: "e1"})
	catalog, err := fake.Describe(t.Context(), signals.DescribeRequest{Connection: "c1"})
	require.NoError(t, err)
	require.Equal(t, "e1", catalog.Epoch)
	require.Len(t, fake.Describes(), 1)
	require.Len(t, fake.Calls(), 3)
}
