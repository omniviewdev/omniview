package resource

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The host asks every connection it started whether its server still answers (connection_health.go): one entry for each
// started connection, a check every 30 s, a loss shown when the server has not answered for 15 s, a backoff of 5 s to 60 s while it
// lasts, none while the login is refused, and CONNECTED again, announced to every window, at the first check that finds it healthy.

type healthTimers struct {
	mu      sync.Mutex
	pending []*healthTimer
	clock   time.Time
}

type healthTimer struct {
	d         time.Duration
	f         func()
	cancelled bool
}

func (h *healthTimers) after(d time.Duration, f func()) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	timer := &healthTimer{d: d, f: f}
	h.pending = append(h.pending, timer)
	return func() {
		h.mu.Lock()
		timer.cancelled = true
		h.mu.Unlock()
	}
}

func (h *healthTimers) live() []*healthTimer {
	h.mu.Lock()
	defer h.mu.Unlock()
	var live []*healthTimer
	for _, timer := range h.pending {
		if !timer.cancelled {
			live = append(live, timer)
		}
	}
	return live
}

// fire runs the one timer that is waiting and returns how long it waited.
func (h *healthTimers) fire(t *testing.T) time.Duration {
	t.Helper()
	live := h.live()
	require.Len(t, live, 1, "exactly one check is waiting")
	h.mu.Lock()
	live[0].cancelled = true
	h.clock = h.clock.Add(live[0].d)
	h.mu.Unlock()
	live[0].f()
	return live[0].d
}

type healthHarness struct {
	*failureHarness
	timers *healthTimers
	mu     sync.Mutex
	answer func(context.Context) (types.ConnectionStatus, error)
	checks int
}

func newHealthHarness(t *testing.T) *healthHarness {
	t.Helper()
	h := &healthHarness{failureHarness: newFailureHarness(t, listedConnection("c1", "One", "e1")), timers: &healthTimers{clock: time.Date(2026, 12, 7, 14, 0, 0, 0, time.UTC)}}
	h.ctrl.health.after = h.timers.after
	h.ctrl.health.now = func() time.Time { return h.timers.clock }
	h.setReadiness(types.ConnectionStatusConnected)
	h.base.CheckConnectionFunc = func(ctx context.Context, id string) (types.ConnectionStatus, error) {
		h.mu.Lock()
		answer := h.answer
		h.checks++
		h.mu.Unlock()
		if answer != nil {
			return answer(ctx)
		}
		return h.connected(id), nil
	}
	require.NoError(t, h.startErr("c1"))
	return h
}

func (h *healthHarness) answers(status types.ConnectionStatusCode, err error) {
	h.mu.Lock()
	h.answer = func(context.Context) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: status}, err
	}
	h.mu.Unlock()
}

func (h *healthHarness) refused() { h.answers(types.ConnectionStatusUnavailable, nil) }
func (h *healthHarness) healthy() { h.answers(types.ConnectionStatusConnected, nil) }

// lose has the checks fail until the connection is lost.
func (h *healthHarness) lose() {
	h.t.Helper()
	for range 3 {
		h.timers.fire(h.t)
	}
	require.Equal(h.t, types.ConnectionStatusFailed, h.state("c1").Readiness)
}

func (h *healthHarness) lastEvent() ConnectionStatusPayload {
	events := h.statusEvents()
	require.NotEmpty(h.t, events)
	return events[len(events)-1]
}

func TestHealthStartedConnectionIsCheckedEvery30SecondsAndStaysConnected(t *testing.T) {
	h := newHealthHarness(t)
	require.Equal(t, healthInterval, h.timers.fire(t))
	require.Equal(t, 1, h.checks)
	require.Equal(t, healthInterval, h.timers.fire(t))
	h.requireReads("c1", types.ConnectionStatusConnected)
}

func TestHealthAServerIsLostWhenItHasNotAnsweredForFifteenSeconds(t *testing.T) {
	h := newHealthHarness(t)
	h.refused()
	events := len(h.statusEvents())
	h.timers.fire(t)
	h.requireReads("c1", types.ConnectionStatusConnected)
	require.Len(t, h.statusEvents(), events, "a blip is not announced")

	require.Equal(t, healthRetryFirst, h.timers.fire(t))
	h.requireReads("c1", types.ConnectionStatusConnected)
	require.Len(t, h.statusEvents(), events, "nor is an outage of seconds: the pages would drop their rows")

	require.Equal(t, 2*healthRetryFirst, h.timers.fire(t))
	state := h.state("c1")
	require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
	require.NotNil(t, state.ReadinessError)
	require.Equal(t, 503, state.ReadinessError.Status)
	require.Equal(t, "reconnect", state.ReadinessError.Recovery)
	require.NotNil(t, state.ReadinessSince)
	require.Equal(t, h.timers.clock, *state.ReadinessSince)
	event := h.lastEvent()
	require.Equal(t, "FAILED", event.Status)
	require.NotNil(t, event.Error)
	require.NotNil(t, event.Since)
}

func TestHealthBackoffGrowsToAMinuteAndKeepsTheFirstSince(t *testing.T) {
	h := newHealthHarness(t)
	h.refused()
	h.timers.fire(t)
	var waits []time.Duration
	for range 6 {
		waits = append(waits, h.timers.fire(t))
	}
	require.Equal(t, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second, 60 * time.Second}, waits,
		"what fails may be a login helper that the plugin did not recognize: 13 times in ten minutes")
	state := h.state("c1")
	require.Equal(t, time.Date(2026, 12, 7, 14, 0, 45, 0, time.UTC), *state.ReadinessSince)
	failed := 0
	for _, event := range h.statusEvents() {
		if event.Status == "FAILED" {
			failed++
		}
	}
	require.Equal(t, 1, failed, "a loss is announced once, not at every check")
}

// A login that the plugin says is refused needs a person: a helper that is asked again could open a browser each time.
func TestHealthARefusedLoginIsNotAskedAgainUntilAPersonActs(t *testing.T) {
	check := func(h *healthHarness) {
		_, err := h.ctrl.CheckConnection(testInvocationContext(), failurePlugin, "c1")
		require.NoError(t, err)
	}
	h := newHealthHarness(t)
	h.answers(types.ConnectionStatusUnauthorized, nil)
	h.timers.fire(t)
	require.Equal(t, healthRetryFirst, h.timers.fire(t), "one refusal can be an accident of the server")
	require.Equal(t, types.ConnectionStatusFailed, h.state("c1").Readiness)
	require.Empty(t, h.timers.live())
	h.ctrl.healthSuspect(failurePlugin, "c1")
	h.ctrl.healthRead(failurePlugin, "c1")
	require.Empty(t, h.timers.live(), "nor for a source that fails, or a page that opens")

	check(h) // The person pressed Retry, or came back to the window, and has not signed in.
	require.Empty(t, h.timers.live())
	h.healthy()
	check(h)
	require.Equal(t, "CONNECTED", h.lastEvent().Status)
	require.Len(t, h.timers.live(), 1)

	h.answers(types.ConnectionStatusUnauthorized, nil)
	h.timers.fire(t)
	h.timers.fire(t)
	require.Empty(t, h.timers.live())
	h.healthy()
	require.NoError(t, h.startErr("c1"))
	require.Equal(t, healthRetryFirst, h.timers.fire(t), "a start asks once")
	h.requireReads("c1", types.ConnectionStatusConnected)
}

func TestHealthAccessThatIsDeniedIsAskedAgainLessAndLess(t *testing.T) {
	h := newHealthHarness(t)
	h.answers(types.ConnectionStatusForbidden, nil)
	h.timers.fire(t)
	var waits []time.Duration
	for range 6 {
		waits = append(waits, h.timers.fire(t))
	}
	require.Equal(t, []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second, 60 * time.Second}, waits)
}

func TestHealthTheFirstHealthyCheckAnnouncesConnectedAgain(t *testing.T) {
	h := newHealthHarness(t)
	h.refused()
	h.lose()
	h.healthy()
	h.timers.fire(t)
	h.requireReads("c1", types.ConnectionStatusConnected)
	require.Equal(t, "CONNECTED", h.lastEvent().Status)
	// The sources that were told that nothing answers are told that it does after a second check.
	require.Equal(t, healthRetryFirst, h.timers.fire(t))
	require.Equal(t, healthInterval, h.timers.live()[0].d)
}

func TestHealthAFailureOnlyTheHostSawEndsInSilence(t *testing.T) {
	h := newHealthHarness(t)
	h.refused()
	events := len(h.statusEvents())
	h.timers.fire(t)
	h.timers.fire(t)
	h.healthy()
	h.timers.fire(t)
	require.Len(t, h.statusEvents(), events, "a window that is told CONNECTED opens all that it reads again")
}

func TestHealthAFailureOnlyAWindowsCheckSawIsClearedByTheNextHealthyCheck(t *testing.T) {
	h := newHealthHarness(t)
	h.refused()
	_, err := h.ctrl.CheckConnection(testInvocationContext(), failurePlugin, "c1")
	require.NoError(t, err)
	h.requireReads("c1", types.ConnectionStatusConnected)
	require.Equal(t, healthRetryFirst, h.timers.live()[0].d, "a failed check of a window brings the next sooner")

	h.healthy()
	h.timers.fire(t)
	require.Equal(t, "CONNECTED", h.lastEvent().Status, "every window is told, so a page that showed the failure recovers")
}

func TestHealthASecondFailureCanComeFromAWindowsCheck(t *testing.T) {
	h := newHealthHarness(t)
	h.answers(types.ConnectionStatusUnauthorized, nil)
	h.timers.fire(t)
	_, err := h.ctrl.CheckConnection(testInvocationContext(), failurePlugin, "c1")
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusFailed, h.state("c1").Readiness)
}

func TestHealthTheClassOfWhatTheCheckFoundIsTold(t *testing.T) {
	for _, c := range []struct {
		status types.ConnectionStatusCode
		want   int
	}{{types.ConnectionStatusUnauthorized, 401}, {types.ConnectionStatusForbidden, 403}} {
		status, want := c.status, c.want
		h := newHealthHarness(t)
		h.answers(status, nil)
		h.timers.fire(t)
		h.timers.fire(t)
		require.Equal(t, want, h.state("c1").ReadinessError.Status, status)
	}
}

func TestHealthACheckThatDoesNotAnswerInTimeIsAFailureAndTheDeadlineIsBounded(t *testing.T) {
	h := newHealthHarness(t)
	var deadline time.Duration
	h.mu.Lock()
	h.answer = func(ctx context.Context) (types.ConnectionStatus, error) {
		at, ok := ctx.Deadline()
		require.True(t, ok)
		deadline = time.Until(at)
		return types.ConnectionStatus{}, context.DeadlineExceeded
	}
	h.mu.Unlock()
	h.lose()
	require.LessOrEqual(t, deadline, healthProbeTimeout)
}

func TestHealthSaysNothingOfAServerWhenTheCheckWasCancelledOrTheClientIsNotRegistered(t *testing.T) {
	h := newHealthHarness(t)
	h.mu.Lock()
	h.answer = func(context.Context) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, context.Canceled
	}
	h.mu.Unlock()
	h.timers.fire(t)
	h.timers.fire(t)
	h.answers(types.ConnectionStatusDisconnected, nil)
	h.timers.fire(t)
	h.timers.fire(t)
	h.requireReads("c1", types.ConnectionStatusConnected)
}

func TestHealthNothingIsCheckedForAConnectionThatIsStoppedOrWasNeverStarted(t *testing.T) {
	h := newHealthHarness(t)
	require.NoError(t, h.stopErr("c1"))
	require.Empty(t, h.timers.live())

	failing := newHealthHarness(t)
	failing.setStart(func(context.Context, string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, errors.New("boom")
	})
	require.Error(t, failing.startErr("c1"))
	require.Empty(t, failing.timers.live(), "a failed start leaves no check behind")
}

func TestHealthTheEntryGoesWhenTheConnectionLeavesTheList(t *testing.T) {
	h := newHealthHarness(t)
	h.setList()
	h.watchRefresh()
	require.Empty(t, h.timers.live())
}

func TestHealthStartingALostConnectionKeepsTheLossAndChecksSoon(t *testing.T) {
	h := newHealthHarness(t)
	h.refused()
	h.lose()

	status, err := h.ctrl.StartConnection(testInvocationContext(), failurePlugin, "c1") // joins the live client; the server is still down
	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusFailed, status.Status, "the answer does not say connected either")
	require.Equal(t, types.ConnectionStatusFailed, h.state("c1").Readiness)
	require.Equal(t, "FAILED", h.lastEvent().Status, "no CONNECTED is announced")
	require.Equal(t, healthRetryFirst, h.timers.live()[0].d)

	h.healthy()
	h.timers.fire(t)
	h.requireReads("c1", types.ConnectionStatusConnected)
	require.Equal(t, "CONNECTED", h.lastEvent().Status)
}

func TestHealthAWindowCheckDuringAProbeDoesNotStartASecondProbe(t *testing.T) {
	h := newHealthHarness(t)
	var inner sync.WaitGroup
	release := make(chan struct{})
	var concurrent, peak int32
	var cmu sync.Mutex
	h.mu.Lock()
	h.answer = func(context.Context) (types.ConnectionStatus, error) {
		cmu.Lock()
		concurrent++
		peak = max(peak, concurrent)
		cmu.Unlock()
		<-release
		cmu.Lock()
		concurrent--
		cmu.Unlock()
		return types.ConnectionStatus{Status: types.ConnectionStatusError}, nil
	}
	h.mu.Unlock()
	live := h.timers.live()
	live[0].cancelled = true
	inner.Add(1)
	go func() { defer inner.Done(); live[0].f() }()
	require.Eventually(t, func() bool { cmu.Lock(); defer cmu.Unlock(); return concurrent == 1 }, time.Second, time.Millisecond)
	h.healthObserveSample()
	require.Len(t, h.timers.live(), 1, "the window's sample leaves the timing to the probe in flight: what waits is that probe's word that nothing answers")
	close(release)
	inner.Wait()
	require.Len(t, h.timers.live(), 1)
	require.EqualValues(t, 1, peak)
}

func TestHealthCostIsOneCheckEvery30SecondsForEachStartedConnectionWhateverTheNumberOfWindows(t *testing.T) {
	h := newHealthHarness(t)
	for range 5 {
		h.state("c1") // a window reads the list
	}
	require.Len(t, h.timers.live(), 1)
	h.timers.fire(t)
	require.Equal(t, 1, h.checks)
}

func (h *healthHarness) healthObserveSample() {
	h.ctrl.healthObserveCheck(failurePlugin, "c1", h.ctrl.healthEntryOf(failurePlugin, "c1"), types.ConnectionStatus{Status: types.ConnectionStatusError}, nil)
}

func TestHealthAnAuthorizationFailureKeepsItsClass(t *testing.T) {
	h := newHealthHarness(t)
	h.mu.Lock()
	h.answer = func(context.Context) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{}, resource.NewError("FORBIDDEN", "no")
	}
	h.mu.Unlock()
	h.timers.fire(t)
	h.timers.fire(t)
	require.Equal(t, 403, h.state("c1").ReadinessError.Status)
}

func TestHealthASampleFromAnOlderEntryIsIgnored(t *testing.T) {
	h := newHealthHarness(t)
	old := h.ctrl.healthEntryOf(failurePlugin, "c1")
	require.NoError(t, h.stopErr("c1"))
	require.NoError(t, h.startErr("c1"))
	for range 3 {
		h.ctrl.healthObserveCheck(failurePlugin, "c1", old, types.ConnectionStatus{Status: types.ConnectionStatusError}, nil)
	}
	h.requireReads("c1", types.ConnectionStatusConnected)
}

// What a check answers says the class of a loss. Only no answer and a refused connection, which a plugin says by TIMEOUT and UNAVAILABLE, are a silent server;
// a server that answers with an error is a failing one, and a certificate that no longer verifies is said at once, without the wait a silent server gets.
// A window's own check of a started connection says the same of a lookup that failed: "not found" would take the rows it has read away.
func TestHealthAWindowsCheckOfAStartedConnectionDoesNotSayThatItIsNotFound(t *testing.T) {
	h := newHealthHarness(t)
	h.answers(types.ConnectionStatusNotFound, nil)

	status, err := h.ctrl.CheckConnection(newWindow().Context(t.Context()), failurePlugin, "c1")

	require.NoError(t, err)
	require.Equal(t, types.ConnectionStatusUnavailable, status.Status)
}

func TestHealthALossKeepsTheClassOfItsFault(t *testing.T) {
	for name, tc := range map[string]struct {
		status types.ConnectionStatusCode
		err    error
		code   string
		checks int
	}{
		"no answer":                    {status: types.ConnectionStatusTimeout, code: "UNAVAILABLE", checks: 3},
		"refused":                      {status: types.ConnectionStatusUnavailable, code: "UNAVAILABLE", checks: 3},
		"the server answered an error": {status: types.ConnectionStatusError, code: "PROVIDER_ERROR", checks: 3},
		// A check is asked only of a connection that was started, so its server was found: what says "not found" then is a lookup that failed, as with Wi-Fi or a VPN off
		// (a plugin from before 0.37 answers it so). A server that answers with an error of its own is an error.
		"the host is not found":         {status: types.ConnectionStatusNotFound, code: "UNAVAILABLE", checks: 3},
		"a certificate is not verified": {err: resource.NewError("CERTIFICATE_ERROR", ""), code: "CERTIFICATE_ERROR", checks: 2},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHealthHarness(t)
			h.answers(tc.status, tc.err)

			for range tc.checks {
				h.timers.fire(t)
			}

			state := h.state("c1")
			require.Equal(t, types.ConnectionStatusFailed, state.Readiness)
			require.Equal(t, tc.code, state.ReadinessError.Code)
			require.Equal(t, tc.code, h.lastEvent().Error.Code)
		})
	}
}

// What a window holds of a resource while its server does not answer is what it last read: nothing acts on it, whoever asks.
func TestHealthNothingActsOnAResourceWhileItsSourceIsUnavailable(t *testing.T) {
	h := newHealthHarness(t)
	target := invocation.Target{Provider: failurePlugin, Connection: "c1", ResourceType: "widgets", Object: "one", Action: "restart", Scope: nil}
	admit := func(operation string, of invocation.Target) error {
		_, err := actionHost{h.ctrl}.Admit(testInvocationContext(), operation, of)
		return err
	}
	acting := []string{"resource.Action", "resource.StreamAction", "resource.Mutate"}
	require.NoError(t, admit("resource.Action", target))

	h.refused()
	h.timers.fire(t)
	h.timers.fire(t) // The second failure in a row: the sources are told that nothing answers.
	for _, operation := range acting {
		var problem *apperror.AppError
		require.ErrorAs(t, admit(operation, target), &problem, operation)
		require.Equal(t, apperror.ClassOffline, problem.Class, operation)
	}
	require.NoError(t, admit("resource.GetActions", target), "what an object offers is still listed")
	require.NoError(t, admit("resource.ActionPreview", target), "a preview changes nothing")
	connection := target
	connection.Object = ""
	require.NoError(t, admit("resource.Action", connection), "an action of the connection itself may be what brings it back")

	h.healthy()
	h.timers.fire(t)
	require.Error(t, admit("resource.Action", target), "one answer between silences says little: the rows are not yet told as current")
	h.timers.fire(t)
	for _, operation := range acting {
		require.NoError(t, admit(operation, target), operation)
	}
}
