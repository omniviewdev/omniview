package resource

import (
	"context"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

type retryErrorOpener struct {
	errors chan error
}

func (o *retryErrorOpener) OpenSourceStream(context.Context, resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	return nil, <-o.errors
}

func retryTestSession(ctrl *controller, viewID string) *sourceSession {
	ctrl.sources.mu.Lock()
	defer ctrl.sources.mu.Unlock()
	return ctrl.sources.views[viewID].session
}

type retryTimer struct {
	delay time.Duration
	tick  chan time.Time
}

func retryTestClock(ctrl *controller) chan retryTimer {
	timers := make(chan retryTimer, 8)
	ctrl.sources.now = func() time.Time { return time.Unix(100, 0) }
	ctrl.sources.after = func(delay time.Duration) <-chan time.Time {
		tick := make(chan time.Time, 1)
		timers <- retryTimer{delay: delay, tick: tick}
		return tick
	}
	return timers
}
func retryTestTick(t *testing.T, timers <-chan retryTimer, expected time.Duration) {
	t.Helper()
	select {
	case timer := <-timers:
		require.Equal(t, expected, timer.delay)
		timer.tick <- time.Unix(100, 0)
	case <-time.After(5 * time.Second):
		t.Fatal("missing reopen timer")
	}
}

func TestSourceAutomaticReopenTransientFailures(t *testing.T) {
	for _, code := range []string{"UNAVAILABLE", "CONNECTION_ERROR", "TIMEOUT"} {
		t.Run(code, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t)
			timers := retryTestClock(ctrl)
			view := sourceTestOpen(t, ctrl, target)
			first := sourceNextOpen(t, provider)
			sourceSend(first.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
			retryTestTick(t, timers, time.Second)
			second := sourceNextOpen(t, provider)
			sourceSend(second.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: code, Message: "temporary"}})
			retryTestTick(t, timers, 5*time.Second)
			third := sourceNextOpen(t, provider)
			sourceSend(third.stream, sourceBoundary(resourcev2.EnumerationExhausted))
			require.Eventually(t, func() bool {
				states, err := ctrl.GetSourceStates(testInvocationContext(), "p1", target.Target.Route)
				return err == nil && states.Types[target.Target.Type].State == "following"
			}, 5*time.Second, time.Millisecond)
			require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
		})
	}
}

func TestSourceAutomaticReopenOpenErrorsExhaustBudget(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	timers := retryTestClock(ctrl)
	view := sourceTestOpen(t, ctrl, target)
	first := sourceNextOpen(t, provider)
	s := retryTestSession(ctrl, view.ViewID)
	opener := &retryErrorOpener{errors: make(chan error, 3)}
	for range 3 {
		opener.errors <- resourcev2.NewError("CONNECTION_ERROR", "temporary")
	}
	s.mu.Lock()
	s.opener = opener
	s.mu.Unlock()
	sourceSend(first.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	for _, delay := range []time.Duration{time.Second, 5 * time.Second, 15 * time.Second} {
		retryTestTick(t, timers, delay)
	}
	require.Eventually(t, func() bool {
		states, err := ctrl.GetSourceStates(testInvocationContext(), "p1", target.Target.Route)
		status := states.Types[target.Target.Type]
		return err == nil && status.State == "failed" && status.Error != nil && status.Error.Code == "RESET_REQUIRED"
	}, 5*time.Second, time.Millisecond)
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestSourceTransientFailureOutsideReopenAndPermanentFailure(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		reopen     bool
	}{
		{"initial transient", "UNAVAILABLE", false},
		{"reopen permanent", "PROVIDER_ERROR", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t)
			timers := retryTestClock(ctrl)
			view := sourceTestOpen(t, ctrl, target)
			current := sourceNextOpen(t, provider)
			if tc.reopen {
				sourceSend(current.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
				retryTestTick(t, timers, time.Second)
				current = sourceNextOpen(t, provider)
			}
			sourceSend(current.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: tc.code, Message: "failure"}})
			require.Eventually(t, func() bool {
				states, err := ctrl.GetSourceStates(testInvocationContext(), "p1", target.Target.Route)
				status := states.Types[target.Target.Type]
				return err == nil && status.State == "failed" && status.Error != nil && status.Error.Code == tc.code
			}, 5*time.Second, time.Millisecond)
			require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
		})
	}
}

type refreshCloseGate struct {
	resourcev2.SourceStream
	entered chan struct{}
	release chan struct{}
}

func (g refreshCloseGate) Close() {
	close(g.entered)
	<-g.release
	g.SourceStream.Close()
}

func TestSourceRefreshRejectsRetiringAuthority(t *testing.T) {
	t.Run("already retiring", func(t *testing.T) { testSourceRefreshDuringRetirement(t, false) })
	t.Run("starts retiring during refresh", func(t *testing.T) { testSourceRefreshDuringRetirement(t, true) })
}

func testSourceRefreshDuringRetirement(t *testing.T, whileClosing bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		catalog := searchRecoveryCatalog(t, bindingTestEpoch(t), "before")
		replacement := searchRecoveryCatalog(t, bindingTestEpoch(t), "after")
		ctrl, _, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
			p.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
				return catalog, nil
			}
		})
		ctx := testInvocationContext()
		view := sourceTestOpen(t, ctrl, target)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		original := sourceNextOpen(t, provider)
		sourceSend(original.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		var refreshed chan error
		var resumeClose func()
		var retry func() error
		if whileClosing {
			_, other := windowScope(t, ctrl)
			second, err := ctrl.openView(other, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
			require.NoError(t, err)
			retry = func() error { return ctrl.ViewArm().Refresh(other, second.ViewID) }
			s := retryTestSession(ctrl, view.ViewID)
			closeGate := refreshCloseGate{SourceStream: original.stream, entered: make(chan struct{}), release: make(chan struct{})}
			resumeClose = sync.OnceFunc(func() { close(closeGate.release) })
			defer resumeClose()
			s.mu.Lock()
			s.stream = closeGate
			s.mu.Unlock()
			refreshed = make(chan error, 1)
			go func() { refreshed <- ctrl.refreshView(ctx, "p1", view.ViewID) }()
			<-closeGate.entered
		}

		route := target.Target.Route
		resolver := ctrl.finite.authorities["p1"]
		gate := authorityRemovalGate{
			authorityFileStore: resolver.root, target: authorityRoutePath(authorityConnection{"p1", route.Connection}),
			entered: make(chan struct{}), release: make(chan struct{}),
		}
		resolver.root = gate
		resume := sync.OnceFunc(func() { close(gate.release) })
		defer resume()
		catalog = replacement
		retired := make(chan error, 1)
		go func() {
			_, _, err := ctrl.ObserveCatalog(ctx, "p1", route)
			retired <- err
		}()
		<-gate.entered
		if whileClosing {
			resumeClose()
			require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(<-refreshed))
			synctest.Wait()
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(retry()), "the failed start cannot serve a second reader's refresh")
		} else {
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(ctrl.refreshView(ctx, "p1", view.ViewID)))
			require.Equal(t, "UNAVAILABLE", resourcev2.ErrorCode(ctrl.RetryConnectionSources(ctx, "p1", route)))
			select {
			case <-original.stream.closed:
				t.Fatal("refresh closed the old stream before its binding could be replaced")
			default:
			}
		}
		states, err := ctrl.GetSourceStates(ctx, "p1", route)
		require.NoError(t, err)
		require.Equal(t, sourceStateFollowing, states.Types[target.Target.Type].State)

		resume()
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(<-retired))
		reopened := sourceNextOpen(t, provider)
		require.Equal(t, replacement.Revision, reopened.revision)
		require.NotEqual(t, target.Target.Authority, reopened.request.Target.Authority)
		sourceSend(reopened.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		states, err = ctrl.GetSourceStates(ctx, "p1", route)
		require.NoError(t, err)
		require.Equal(t, sourceStateFollowing, states.Types[target.Target.Type].State)
	})
}

func TestSourceReopenRetiredEpochDoesNotOpen(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	timers := retryTestClock(ctrl)
	view := sourceTestOpen(t, ctrl, target)
	first := sourceNextOpen(t, provider)
	s := retryTestSession(ctrl, view.ViewID)
	sourceSend(first.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
	var timer retryTimer
	select {
	case timer = <-timers:
	case <-time.After(5 * time.Second):
		t.Fatal("missing reopen timer")
	}
	func() {
		ctrl.pluginsMu.Lock()
		defer ctrl.pluginsMu.Unlock()
		generation := ctrl.plugins["p1"]
		if generation.sourceEpoch == nil {
			generation.sourceEpoch = make(map[string]uint64)
		}
		generation.sourceEpoch[target.Target.Route.Connection]++
	}()
	require.Equal(t, time.Second, timer.delay)
	timer.tick <- time.Unix(100, 0)
	require.Eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.generation != first.request.Generation
	}, 5*time.Second, time.Millisecond)
	s.mu.Lock()
	done := s.done
	s.mu.Unlock()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("retired reopen did not stop")
	}
	select {
	case <-provider.opens:
		t.Fatal("retired epoch opened a source")
	default:
	}
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestSourceBindingInvalidationBudgetSurvivesRebind(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t)
	ctrl.sources.now = func() time.Time { return time.Unix(100, 0) }
	view := sourceTestOpen(t, ctrl, target)
	sourceNextOpen(t, provider)
	s := retryTestSession(ctrl, view.ViewID)
	var firstGeneration string
	var firstEpoch sourceEpochSnapshot
	for i := range sourceReopenBackoff {
		s.mu.Lock()
		generation := s.generation
		pluginGeneration := s.pluginGeneration
		epoch := s.ctx.Value(sourceBindingKey{}).(sourceBinding).Epoch
		s.mu.Unlock()
		if i == 0 {
			firstGeneration, firstEpoch = generation, epoch
		}
		s.invalidateBinding(generation, pluginGeneration, epoch)
		sourceNextOpen(t, provider)
	}
	s.mu.Lock()
	generation := s.generation
	pluginGeneration := s.pluginGeneration
	epoch := s.ctx.Value(sourceBindingKey{}).(sourceBinding).Epoch
	s.mu.Unlock()
	s.invalidateBinding(firstGeneration, pluginGeneration, epoch)
	s.invalidateBinding(generation, pluginGeneration, firstEpoch)
	s.invalidateBinding(generation, pluginGeneration, epoch)
	s.mu.Lock()
	require.Equal(t, "failed", s.status.State)
	require.Equal(t, "Source session failed.", s.status.Error.Message)
	require.Len(t, s.attempts, len(sourceReopenBackoff))
	s.mu.Unlock()
	ctrl.pluginsMu.RLock()
	currentEpoch := pluginGeneration.sourceEpoch[epoch.Connection]
	ctrl.pluginsMu.RUnlock()
	require.Equal(t, epoch.Epoch, currentEpoch)
	select {
	case <-provider.opens:
		t.Fatal("exhausted binding recovery reopened the source")
	default:
	}
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}
