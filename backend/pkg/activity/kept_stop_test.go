package activity

import (
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func unreached(code string) error {
	problem := apperror.ForResource(resourcev2.NewError(code, "away"), "request")
	problem.Err = nil
	return problem
}

func (f *hostWindowsFixture) view(t *testing.T, id string) Record {
	t.Helper()
	view, err := f.frontend.Snapshot(f.other)
	require.NoError(t, err)
	return nativeActionView(t, view, id)
}

// A stop that did not reach the plugin is asked for as long as the run lives, and every window knows that it was not given yet.
func TestAStopThatDidNotReachThePluginIsKept(t *testing.T) {
	for _, code := range []string{"TIMEOUT", "UNAVAILABLE", "CONNECTION_ERROR"} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newHostWindowsFixture(t)
				var asked atomic.Int32
				attempt := f.started(t, func() error {
					if asked.Add(1) < 4 {
						return unreached(code)
					}
					return nil
				})
				record, err := f.stop(f.starter, attempt.ID)
				require.NoError(t, err, "it is kept, and nothing failed")
				require.Equal(t, cancellationRequested, record.Task.Cancellation)
				require.True(t, record.StopPending)
				require.True(t, f.view(t, attempt.ID).StopPending)

				record, err = f.stop(f.other, attempt.ID)
				require.NoError(t, err)
				require.True(t, record.StopPending)
				require.EqualValues(t, 1, asked.Load(), "a second yes asks for the same stop")

				time.Sleep(time.Minute)
				synctest.Wait()
				require.EqualValues(t, 4, asked.Load())
				seen := f.view(t, attempt.ID)
				require.False(t, seen.StopPending)
				require.Equal(t, cancellationRequested, seen.Task.Cancellation, "it is stopped when the plugin says so")
				time.Sleep(time.Hour)
				synctest.Wait()
				require.EqualValues(t, 4, asked.Load())
			})
		})
	}
}

// Until the plugin has answered, nobody says that it has the stop: not to a second press, and not to another window.
func TestAStopThatIsUnderWayIsPending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHostWindowsFixture(t)
		answer := make(chan error)
		attempt := f.started(t, func() error { return <-answer })
		first := make(chan Record, 1)
		go func() {
			record, err := f.stop(f.starter, attempt.ID)
			if err != nil {
				t.Error(err)
			}
			first <- record
		}()
		synctest.Wait()
		require.True(t, f.view(t, attempt.ID).StopPending)
		record, err := f.stop(f.other, attempt.ID)
		require.NoError(t, err)
		require.True(t, record.StopPending)
		answer <- nil
		require.False(t, (<-first).StopPending)
		require.False(t, f.view(t, attempt.ID).StopPending)
	})
}

// A kept stop ends with its run, however that ended.
func TestAKeptStopEndsWithItsRun(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *hostWindowsFixture, sdk.Record){
		"it succeeded": func(t *testing.T, f *hostWindowsFixture, attempt sdk.Record) {
			t.Helper()
			finishNativeAttempt(t, f.service, attempt, stateSucceeded)
		},
		"its plugin is gone": func(t *testing.T, f *hostWindowsFixture, _ sdk.Record) {
			t.Helper()
			require.NoError(t, f.service.retire(nativeAttemptOwner))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newHostWindowsFixture(t)
				var asked atomic.Int32
				attempt := f.started(t, func() error { asked.Add(1); return unreached("UNAVAILABLE") })
				_, err := f.stop(f.starter, attempt.ID)
				require.NoError(t, err)
				end(t, f, attempt)
				before := asked.Load()
				time.Sleep(time.Hour)
				synctest.Wait()
				require.Equal(t, before, asked.Load(), "nobody is asked to stop what has ended")
				seen := f.view(t, attempt.ID)
				require.False(t, active(seen.Record))
				require.False(t, seen.StopPending)
			})
		})
	}
}

// A run that ends while its stop is given is answered as it ended, whatever came of the stop, and nothing is kept of it.
func TestARunThatEndsWhileItsStopIsGivenIsAnsweredAsItEnded(t *testing.T) {
	for name, answer := range map[string]error{"lost": unreached("TIMEOUT"), "unreached": unreached("UNAVAILABLE"), "refused": errors.New("not now")} {
		t.Run(name, func(t *testing.T) {
			f := newHostWindowsFixture(t)
			var attempt sdk.Record
			attempt = f.started(t, func() error {
				finishNativeAttempt(t, f.service, attempt, stateSucceeded)
				return answer
			})
			record, err := f.stop(f.starter, attempt.ID)
			require.NoError(t, err)
			require.Equal(t, stateSucceeded, record.Task.State)
			require.False(t, record.StopPending)
			require.Empty(t, f.service.pendingStops)
		})
	}
}

// Only a stop that the plugin may have heard of is why a run was cancelled.
func TestARunIsStoppedByThePersonOnlyWhereThePluginMayHaveHeard(t *testing.T) {
	for code, said := range map[string]string{"": StoppedByPerson, "TIMEOUT": StoppedByPerson, "UNAVAILABLE": "", "CONNECTION_ERROR": ""} {
		t.Run(code, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newHostWindowsFixture(t)
				attempt := f.started(t, func() error {
					if code == "" {
						return nil
					}
					return unreached(code)
				})
				_, err := f.stop(f.starter, attempt.ID)
				require.NoError(t, err)
				finishNativeAttempt(t, f.service, attempt, stateCancelled)
				require.Equal(t, said, f.view(t, attempt.ID).Presentation.Message)
				time.Sleep(time.Hour)
				synctest.Wait()
			})
		})
	}
}

// What the plugin answers is an answer: it is not asked again by itself, at once or after a stop that was kept.
func TestAKeptStopThatIsRefusedIsOfferedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHostWindowsFixture(t)
		var asked atomic.Int32
		attempt := f.started(t, func() error {
			if asked.Add(1) == 1 {
				return unreached("TIMEOUT")
			}
			return errors.New("not now")
		})
		_, err := f.stop(f.starter, attempt.ID)
		require.NoError(t, err)
		time.Sleep(time.Hour)
		synctest.Wait()
		require.EqualValues(t, 2, asked.Load())
		seen := f.view(t, attempt.ID)
		require.False(t, seen.StopPending)
		require.Equal(t, cancellationAvailable, seen.Task.Cancellation)
	})
}
