package resource

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// The tests of what the checks read of a connection (check_host.go). Every connection is started and stopped through the
// controller, so that what a test sees is what the application does.

// catalogGate is a plugin whose catalog a test can hold, which then ignores cancellation, or have fail.
type catalogGate struct {
	mu   sync.Mutex
	held chan struct{}
	fail error
	// failOpen is how many of the next calls that open a follow fail.
	failOpen atomic.Int32
	// openError is what failOpen answers, when it is not that the plugin is unavailable.
	openError error
	// partialOpen answers the next call that opens a follow with part of the catalog.
	partialOpen atomic.Bool
	// ownReads holds and fails the reads of the checks alone, and late answers what was so before the hold.
	ownReads, late bool
	// entered is told of a call that is held.
	entered chan struct{}
	calls   atomic.Int32
}

func gateCatalog(provider *ingestProvider) *catalogGate {
	gate := &catalogGate{entered: make(chan struct{}, 64)}
	inner := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		gate.calls.Add(1)
		gate.mu.Lock()
		held, fail, late := gate.held, gate.fail, gate.late
		if gate.ownReads && !readingForChecks() {
			held, fail = nil, nil
		}
		gate.mu.Unlock()
		if opening() && gate.failOpen.Load() > 0 && gate.failOpen.Add(-1) >= 0 {
			fail = resourcev2.NewError("UNAVAILABLE", "not now")
			if gate.openError != nil {
				fail = gate.openError
			}
		}
		var answer resourcev2.Catalog
		var err error
		if late {
			answer, err = inner(ctx, request)
		}
		if held != nil {
			gate.entered <- struct{}{}
			<-held
		}
		if fail != nil {
			return resourcev2.Catalog{}, fail
		}
		if late {
			return answer, err
		}
		answer, err = inner(ctx, request)
		if opening() && gate.partialOpen.CompareAndSwap(true, false) {
			answer.Coverage = resourcev2.Coverage{Kind: "partial", Paths: []string{"/types"}, Reason: "some types could not be listed"}
		}
		return answer, err
	})
	return gate
}

// opening says the caller is the open of a follow.
func opening() bool { return calledBy(".followSource") }

// readingForChecks says the caller is the checks' own read of a catalog.
func readingForChecks() bool { return calledBy("(*checkConnection).re") }

func calledBy(function string) bool {
	var callers [64]uintptr
	frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers[:])])
	for {
		frame, more := frames.Next()
		if strings.Contains(frame.Function, function) {
			return true
		}
		if !more {
			return false
		}
	}
}

// hold holds every catalog call from now on, until release.
func (g *catalogGate) hold() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.held = make(chan struct{})
}

func (g *catalogGate) release() {
	g.mu.Lock()
	held := g.held
	g.held = nil
	g.mu.Unlock()
	if held != nil {
		close(held)
	}
}

// holdNext holds the calls from now on apart from the ones that are held, which the returned channel releases.
func (g *catalogGate) holdNext() chan struct{} {
	g.mu.Lock()
	defer g.mu.Unlock()
	held := g.held
	g.held = make(chan struct{})
	return held
}

func (g *catalogGate) refuse(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.fail = err
}

// start starts a connection as a window does.
func (r *checkRig) start(t *testing.T, plugin, connection string) {
	t.Helper()
	_, err := r.ctrl.StartConnection(testInvocationContext(), plugin, connection)
	require.NoError(t, err)
	synctest.Wait()
}

// again starts a connection with another client while the checks still hold it, as a replacement of its credentials does. A
// start that joins the client that runs is nothing to the checks.
func (r *checkRig) again(t *testing.T, plugin, connection string) {
	t.Helper()
	r.ctrl.forgetRunningClient(plugin, connection)
	r.start(t, plugin, connection)
}

// started makes the rig's plugin able to start and stop its connections.
func started(provider *ingestProvider) {
	connected := func(id string) *types.Connection { return &types.Connection{ID: id, Name: id} }
	provider.StartConnectionFunc = func(_ context.Context, id string) (types.ConnectionStatus, error) {
		return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: connected(id)}, nil
	}
	provider.StopConnectionFunc = func(_ context.Context, id string) (types.Connection, error) {
		return *connected(id), nil
	}
}

// changed tells the host of another revision of the catalog, as a source session that read it does.
func (r *checkRig) changed(revision string) {
	r.provider.mu.Lock()
	declarations := r.provider.declarations
	r.provider.mu.Unlock()
	r.provider.set(revision, declarations)
	r.host.catalogObserved("p1", checkRigConnection, revision)
	r.judge()
}

func loadEvidenceCheck(t *testing.T, engine *checks.Engine, target string) {
	t.Helper()
	pack := check.Pack{Schema: check.PackSchema, Checks: []check.Check{{
		ID: "p1/phase", Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
		Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: target},
		When: `self.facts.phase == "Running"`, Evidence: map[string]string{"phase": "self.facts.phase"},
		Message: "Resource is {evidence.phase}",
	}}}
	require.Empty(t, engine.LoadPacks("p1", []check.Pack{pack}))
}

func twoChecks(t *testing.T, engine *checks.Engine, targets ...string) {
	t.Helper()
	pack := check.Pack{Schema: check.PackSchema, Checks: nil}
	for i, target := range targets {
		pack.Checks = append(pack.Checks, check.Check{
			ID: "p1/check-" + string(rune('a'+i)), Version: "1.0.0", Title: "Running resource", Category: check.CategoryReliability,
			Severity: severity.Warning, Maturity: check.MaturityStable, Target: check.Target{Provider: "p1", Type: target},
			When: `self.facts.phase == "Running"`, Message: "Resource is running",
		})
	}
	require.Empty(t, engine.LoadPacks("p1", []check.Pack{pack}))
}

func (r *checkRig) read() bool {
	r.ctrl.sources.mu.Lock()
	defer r.ctrl.sources.mu.Unlock()
	return len(r.ctrl.sources.interests) != 0
}

func secretPods(provider *ingestProvider) {
	provider.declare("pods", []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString}}, &resourcev2.HistoryPolicy{Sensitive: true})
}

func TestAStartedConnectionIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())

		_, err := rig.ctrl.StopConnection(testInvocationContext(), "p1", checkRigConnection)
		require.NoError(t, err)
		rig.judge()

		require.False(t, rig.host.Connected("p1", checkRigConnection))
		require.Zero(t, rig.findings().Len())
		require.False(t, rig.read())
	})
}

func TestAnExactCheckOpensAndItsRemovalClosesASensitiveType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		secretPods(rig.provider)
		twoChecks(t, rig.host.Engine(), "*")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "nodes", resourcev2.EnumerationExhausted)
		require.Empty(t, rig.provider.opens, "a wildcard never reads a sensitive type")

		twoChecks(t, rig.host.Engine(), "*", "pods")
		rig.judge()
		require.Len(t, rig.provider.opens, 1, "a check that names the type reads it")
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		twoChecks(t, rig.host.Engine(), "*")
		rig.judge()

		rig.ctrl.sources.mu.Lock()
		defer rig.ctrl.sources.mu.Unlock()
		require.Len(t, rig.ctrl.sources.interests, 1, "only the nodes are read")
		for finding := range rig.host.engine.Findings(checks.Query{}).All() {
			require.NotEqual(t, "pods", finding.Type, "nothing of the sensitive type is left")
		}
	})
}

// holdingEmitter holds the first event that says a connection is connected.
type holdingEmitter struct {
	EventEmitter
	once            sync.Once
	entered, resume chan struct{}
}

func (e *holdingEmitter) Emit(key string, data ...any) {
	if told, isStatus := data[0].(ConnectionStatusPayload); isStatus && told.Status == string(types.ConnectionStatusConnected) {
		e.once.Do(func() {
			close(e.entered)
			<-e.resume
		})
	}
	e.EventEmitter.Emit(key, data...)
}

func TestAStartHeldPastThePluginStopLeavesNothingConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		emitter := &holdingEmitter{EventEmitter: rig.ctrl.emitter, entered: make(chan struct{}), resume: make(chan struct{})}
		rig.ctrl.emitter = emitter
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = rig.ctrl.StartConnection(testInvocationContext(), "p1", checkRigConnection)
		}()
		<-emitter.entered

		require.NoError(t, rig.ctrl.OnPluginStop("p1", defaultMeta()))
		// The plugin is running again before the start of its predecessor is done.
		registerMockPlugin(rig.ctrl, "p1", rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		close(emitter.resume)
		<-done
		synctest.Wait()

		require.False(t, rig.host.Connected("p1", checkRigConnection))
		require.False(t, rig.read(), "nothing is read of a connection that nobody started")
		require.Equal(t, CheckCoverageUnavailable, rig.host.Coverage("p1", checkRigConnection).Unread)
	})
}

func TestALateRemovalLeavesTheReplacementConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newBindingHarness(t)
		host, _ := newTestCheckHost(t, h.ctrl, nil)
		manualConnection(t, h, "route", "one")
		h.start = func(_ context.Context, id string) (types.ConnectionStatus, error) {
			connection := h.connection(id)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}, nil
		}
		h.mu.Lock()
		h.readiness = types.ConnectionStatusConnected
		h.mu.Unlock()
		require.NoError(t, h.startErr("route"))
		// The removal is held after it was made: what it writes once the profile lock is let go waits.
		entered, release := make(chan struct{}), make(chan struct{})
		h.ctrl.OnConnectionRemoved(func(string, string) func() error {
			return func() error {
				close(entered)
				<-release
				return nil
			}
		})
		removed := make(chan error, 1)
		go func() { removed <- h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "route") }()
		<-entered

		manualConnection(t, h, "route", "another")
		require.NoError(t, h.startErr("route"))
		close(release)
		require.NoError(t, <-removed)
		synctest.Wait()

		require.True(t, host.Connected(failurePlugin, "route"), "the replacement is another connection")
	})
}

func TestAResetThatLeavesNoConnectionErasesItsCheckSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newBindingHarness(t)
		host, _ := newTestCheckHost(t, h.ctrl, nil)
		manualConnection(t, h, "route", "one")
		require.NoError(t, host.store.SetOff(failurePlugin, "route", true))

		_, err := h.ctrl.ResetConnectionProfile(testInvocationContext(), failurePlugin, "route")
		require.NoError(t, err)

		require.False(t, host.store.For(failurePlugin, "route").Off)
	})
}

func TestTurningOffStopsReadsWhileTheCatalogIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.hold()
		defer gate.release()
		rig.changed("r2")
		<-gate.entered

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		synctest.Wait()
		time.Sleep(time.Hour)

		require.False(t, rig.read(), "off stops what is read")
		require.Zero(t, rig.findings().Len())
	})
}

func TestAPackReloadedDuringAHeldCatalogReadFindsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())
		// Connected again, the catalog is read again, and the plugin does not answer the checks yet.
		gate.ownReads = true
		gate.hold()
		rig.again(t, "p1", checkRigConnection)
		<-gate.entered

		require.Empty(t, rig.host.engine.LoadPacks("p1", nil))
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		gate.release()
		rig.judge()
		rig.answerAll(t)

		require.Equal(t, 1, rig.findings().Len())
		require.Empty(t, rig.coverage())
	})
}

func TestAFirstOpenThatFailsIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		gate.failOpen.Store(1)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		require.Zero(t, gate.failOpen.Load(), "the open was made, and failed")
		require.Empty(t, rig.provider.opens)

		time.Sleep(24 * time.Hour)
		synctest.Wait()

		require.Len(t, rig.provider.opens, 1)
	})
}

func TestAConnectionThatWasOffAtFirstIsReadOnceItIsOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		require.False(t, rig.read())

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		synctest.Wait()

		require.True(t, rig.read())
	})
}

func TestCloseReturnsWhileThePluginDoesNotAnswer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		gate.hold()
		defer gate.release()
		rig.changed("r2")
		<-gate.entered

		closed := make(chan struct{})
		go func() {
			defer close(closed)
			_ = rig.host.Close()
		}()
		synctest.Wait()

		select {
		case <-closed:
		default:
			t.Error("Close waits for the plugin")
		}
		gate.release()
		<-closed
	})
}

// heldSink records what it hears, and holds the first transition.
type heldSink struct {
	mu     sync.Mutex
	kinds  []checks.TransitionKind
	once   sync.Once
	resume chan struct{}
}

func (s *heldSink) Transition(_ context.Context, transition checks.Transition) {
	s.once.Do(func() { <-s.resume })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kinds = append(s.kinds, transition.Kind)
}
func (*heldSink) Quarantined(context.Context, checks.Quarantine) {}
func (*heldSink) Released(context.Context, checks.Release)       {}

func TestShutdownTellsTheSinksWhatItWithdrew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sink := &heldSink{resume: make(chan struct{})}
		rig := newCheckRigWith(t, nil, sink)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", nil, nil))
		synctest.Wait()

		closed := make(chan struct{})
		go func() {
			defer close(closed)
			_ = rig.host.Close()
		}()
		synctest.Wait()
		close(sink.resume)
		<-closed

		require.Contains(t, sink.kinds, checks.TransitionWithdrawn)
	})
}

func TestAKnownTypeThatCannotBeReadIsNotCovered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		gate.refuse(resourcev2.NewError("UNAVAILABLE", "not now"))
		rig.changed("r2")

		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageUnavailable}}, rig.coverage())
	})
}

func TestADeniedCatalogIsNotReadAgainAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.refuse(resourcev2.NewError("FORBIDDEN", "no"))
		before := gate.calls.Load()

		rig.changed("r2")

		require.Zero(t, rig.findings().Len(), "a denied connection contributes nothing")
		require.EqualValues(t, 1, gate.calls.Load()-before)
	})
}

func TestAPluginStopDoesNotWaitForTheBadgeWake(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var hold atomic.Bool
		resume := make(chan struct{})
		rig := newCheckRigWith(t, func(string, string) {
			if hold.Load() {
				<-resume
			}
		})
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		hold.Store(true)

		stopped := make(chan struct{})
		go func() {
			defer close(stopped)
			_ = rig.ctrl.OnPluginStop("p1", defaultMeta())
		}()
		synctest.Wait()

		select {
		case <-stopped:
		default:
			t.Error("the stop waits for what shows badges")
		}
		close(resume)
		<-stopped
	})
}

// A refusal of a read for want of room is a moment's: what was read stands, the session is kept, and it is read again after a while.
func TestAReadRefusedForAMomentLosesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationExhausted)
		views := &rig.ctrl.sources.backgroundReads.views
		held := views.Swap(maxSourceReadViews)
		ingestChanged(open, ingestObservation(open, "two", "uid-2", nil, nil))
		rig.judge()
		require.Equal(t, 1, rig.findings().Len())
		require.Empty(t, rig.coverage())
		views.Store(held)

		time.Sleep(time.Minute)
		rig.judge()

		require.Equal(t, 2, rig.findings().Len())
		require.Empty(t, rig.provider.opens, "the session is the one that was read")
		require.Empty(t, rig.coverage())
	})
}

// A host that stays busy says so: after a few refused reads the type is over the limit and what was found of it is not
// confirmed, until a read is admitted again. The session is kept through it.
func TestAHostThatStaysBusySaysThatTheTypeIsNotCurrent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationExhausted)
		views := &rig.ctrl.sources.backgroundReads.views
		held := views.Swap(maxSourceReadViews)
		ingestChanged(open, ingestObservation(open, "two", "uid-2", nil, nil))
		rig.judge()
		require.Empty(t, rig.coverage(), "one refusal says nothing")

		time.Sleep(time.Minute)
		rig.judge()

		require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageOverLimit}}, rig.coverage())
		require.Equal(t, 1, rig.findings().Len())
		require.True(t, rig.findings().At(0).IsStale())

		views.Store(held)
		time.Sleep(time.Minute)
		rig.judge()

		require.Empty(t, rig.coverage())
		require.Equal(t, 2, rig.findings().Len())
		for finding := range rig.findings().All() {
			require.False(t, finding.IsStale())
		}
		require.Empty(t, rig.provider.opens, "the session is the one that was read")
	})
}

// Changes that arrive while the host is busy are not refusals of their own: the wait for room stays as short as it was,
// and the type is not told as out of date by a burst of them.
func TestChangesWhileTheHostIsBusyDoNotDelayTheNextRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationExhausted)
		views := &rig.ctrl.sources.backgroundReads.views
		held := views.Swap(maxSourceReadViews)
		for i := range 10 {
			ingestChanged(open, ingestObservation(open, fmt.Sprintf("new-%d", i), fmt.Sprintf("uid-new-%d", i), nil, nil))
			rig.judge()
		}
		require.Empty(t, rig.coverage())
		views.Store(held)

		time.Sleep(graphIngestBackoffFloor)
		rig.judge()

		require.Equal(t, 11, rig.findings().Len())
		require.Empty(t, rig.coverage())
	})
}

// A badge read between a new version of a subject and its verdict says there is none, so what shows badges is told when a
// subject that had one is published again, also when its finding only holds.
func TestAPublishedChangeOfABadgedSubjectWakes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var woken atomic.Int32
		rig := newCheckRigWith(t, func(string, string) { woken.Add(1) })
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationExhausted)

		ingestChanged(open, ingestObservation(open, "one", "uid-1", nil, map[string]string{"app": "api"}))
		rig.judge()
		// The first change took what the opening of the finding left to tell: the second is told on its own.
		before := woken.Load()
		ingestChanged(open, ingestObservation(open, "one", "uid-1", nil, map[string]string{"app": "db"}))
		rig.judge()

		require.Equal(t, 1, rig.findings().Len())
		require.Greater(t, woken.Load(), before)
	})
}

func TestACoverageReasonSaysWhatRefused(t *testing.T) {
	for code, reason := range map[string]CheckCoverageReason{
		"UNSUPPORTED":    CheckCoverageUnsupported,
		"NOT_FOUND":      CheckCoverageUnavailable,
		"FORBIDDEN":      CheckCoverageDenied,
		"UNAUTHORIZED":   CheckCoverageDenied,
		"RESOURCE_LIMIT": CheckCoverageOverLimit,
		"TIMEOUT":        CheckCoverageUnavailable,
	} {
		assert.Equal(t, reason, checkCoverageOf(resourcev2.NewError(code, "no")), code)
	}
	assert.Equal(t, CheckCoverageUnavailable, checkCoverageOf(errSourceReadResetRequired), "only a partial listing is incomplete")
}

func TestATypeThatTurnsSensitiveUnderAWildcardKeepsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadEvidenceCheck(t, rig.host.Engine(), "*")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 1, rig.findings().Len())

		secretPods(rig.provider)
		rig.changed("r2")

		for finding := range rig.host.engine.Findings(checks.Query{}).All() {
			require.NotEqual(t, "pods", finding.Type)
		}
	})
}

func TestASensitiveFindingKeepsNoValue(t *testing.T) {
	for sensitive, kept := range map[bool]bool{false: true, true: false} {
		synctest.Test(t, func(t *testing.T) {
			rig := newCheckRig(t)
			if sensitive {
				secretPods(rig.provider)
			}
			loadEvidenceCheck(t, rig.host.Engine(), "pods")
			rig.start(t, "p1", checkRigConnection)
			rig.list(t, "pods", resourcev2.EnumerationExhausted)

			require.Equal(t, 1, rig.findings().Len())
			finding := rig.findings().At(0)
			evidence, err := json.Marshal(finding.Evidence)
			require.NoError(t, err)
			require.Equal(t, kept, strings.Contains(string(evidence), "Running"), string(evidence))
			require.Equal(t, kept, strings.Contains(finding.Message, "Running"), finding.Message)
		})
	}
}

// A change of the catalog that declares a type as before leaves what follows it, and what it found.
func TestAnotherRevisionThatDeclaresTheSameKeepsTheFollower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		rig.changed("r2")

		require.Empty(t, rig.provider.opens, "the type is not opened again")
		require.False(t, rig.findings().At(0).IsStale())
	})
}

func TestAPluginIsStoppedInOneDirectionOfTheSameProviderAndRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		registerMockPlugin(rig.ctrl, "p2", rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		rig.start(t, "p2", checkRigConnection)
		require.Equal(t, 1, rig.findings().Len(), "a check of a plugin runs on its own connections only")

		loadIngestCheck(t, rig.host.Engine(), "p2", "p1", "pods")
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		require.Equal(t, 2, rig.findings().Len())

		require.NoError(t, rig.ctrl.OnPluginStop("p1", defaultMeta()))
		rig.judge()

		require.Equal(t, 1, rig.findings().Len())
		require.Equal(t, "p2", rig.findings().At(0).Plugin)
	})
}

func TestOnlyWhatAChecksSeesIsJudgedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.list(t, "pods", resourcev2.EnumerationExhausted)
		judged := rig.host.engine.Evaluations()
		labels := map[string]string{"app": "web"}

		ingestChanged(open, ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{"other": {Kind: "string", String: "x"}}, labels))
		rig.judge()
		require.Equal(t, judged, rig.host.engine.Evaluations(), "a body that no check reads changed")

		ingestChanged(open, ingestObservation(open, "one", "uid-1", nil, map[string]string{"app": "api"}))
		rig.judge()
		require.Greater(t, rig.host.engine.Evaluations(), judged)

		gone := sourceTestRecord(open.request.Target, "one", "uid-1").Reference
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &gone}}}})
		rig.judge()
		require.Zero(t, rig.findings().Len(), "a member that left resolves what was found on it")
	})
}

func TestADeclaredFactThatReturnsConfirmsItsFindingAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		phase := resourcev2.FactField{Name: "phase", Kind: resourcev2.FactKindString}
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		rig.provider.declare("pods", []resourcev2.FactField{}, nil)
		rig.changed("r2")
		require.True(t, rig.findings().At(0).IsStale())
		rig.provider.declare("pods", []resourcev2.FactField{phase}, nil)
		rig.changed("r3")
		rig.answerAll(t)

		require.False(t, rig.findings().At(0).IsStale())
		require.NoError(t, rig.host.Close())
		rig.host.feed.mu.RLock()
		defer rig.host.feed.mu.RUnlock()
		require.Empty(t, rig.host.feed.declared)
	})
}

func TestAChangeReadsWhatChangedAndNotTheType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", nil, nil),
			ingestObservation(open, "two", "uid-2", nil, nil), ingestObservation(open, "three", "uid-3", nil, nil))
		rig.judge()
		f, _ := rig.host.follower(checkRigKey(), "pods")
		f.mu.Lock()
		session := f.interest.session
		f.mu.Unlock()
		// A member that did not change cannot be told any more: a read of the whole type would find that out.
		session.mu.Lock()
		for _, member := range session.members {
			if member.header.reference.Address.ID == "two" {
				member.header.memberRevision = ""
			}
		}
		session.mu.Unlock()

		ingestChanged(open, ingestObservation(open, "one", "uid-1", nil, map[string]string{"app": "api"}))
		rig.judge()

		require.Empty(t, rig.coverage(), "only what changed was read")
		require.Equal(t, 3, rig.findings().Len())
	})
}

func TestARemovedConnectionIsNotConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newBindingHarness(t)
		host, _ := newTestCheckHost(t, h.ctrl, nil)
		manualConnection(t, h, "route", "one")
		h.start = func(_ context.Context, id string) (types.ConnectionStatus, error) {
			connection := h.connection(id)
			return types.ConnectionStatus{Status: types.ConnectionStatusConnected, Connection: &connection}, nil
		}
		h.mu.Lock()
		h.readiness = types.ConnectionStatusConnected
		h.mu.Unlock()
		require.NoError(t, h.startErr("route"))
		require.True(t, host.Connected(failurePlugin, "route"))
		require.NoError(t, host.store.SetOff(failurePlugin, "route", true))

		require.NoError(t, h.ctrl.RemoveConnection(testInvocationContext(), failurePlugin, "route"))
		synctest.Wait()

		require.False(t, host.Connected(failurePlugin, "route"))
		require.False(t, host.store.Off(failurePlugin, "route"), "what was set for it went with it")
	})
}

func TestARevisionThatASourceObservesIsRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		before := gate.calls.Load()
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Revision = "r2"

		require.NoError(t, rig.ctrl.sources.observeConnectionPolicies(testInvocationContext(), "p1",
			resourcev2.AccessRoute{Connection: checkRigConnection}, catalog, catalogAdmission{}))
		rig.judge()

		require.EqualValues(t, 1, gate.calls.Load()-before)
	})
}

// A follower whose open is answered after it was ended holds nothing.
func TestAFollowerEndedDuringItsOpenHoldsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		entered, resume := make(chan struct{}), make(chan struct{})
		var once sync.Once
		rig.ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
			if operation == viewdata.OperationOpen && target.ResourceType == "pods" {
				once.Do(func() {
					close(entered)
					<-resume
				})
			}
			return nil
		}))
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		<-entered

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		close(resume)
		synctest.Wait()

		require.False(t, rig.read())
		require.Zero(t, rig.findings().Len())
	})
}

func TestACatalogThatCannotBeReadIsNamedAndReadAgain(t *testing.T) {
	for name, row := range map[string]struct {
		partial bool
		reason  CheckCoverageReason
	}{"no answer": {reason: CheckCoverageUnavailable}, "part of it": {partial: true, reason: CheckCoverageIncomplete}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newCheckRig(t)
				var broken atomic.Bool
				broken.Store(true)
				inner := rig.provider.currentCatalog()
				rig.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					catalog, err := inner(ctx, request)
					// The start reads the catalog too, and is answered.
					if !broken.Load() || !readingForChecks() {
						return catalog, err
					}
					if row.partial {
						catalog.Coverage = resourcev2.Coverage{Kind: "partial", Reason: "Not exhausted."}
						return catalog, nil
					}
					return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "not now")
				})
				require.Equal(t, CheckCoverageUnavailable, rig.host.Coverage("p1", checkRigConnection).Unread, "a connection that is not connected is not covered")
				loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
				require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: CheckCoverageUnavailable}}, rig.coverage())
				rig.start(t, "p1", checkRigConnection)

				require.Equal(t, row.reason, rig.host.Coverage("p1", checkRigConnection).Unread)
				require.Equal(t, []CheckTypeCoverage{{Type: "pods", Reason: row.reason}}, rig.coverage(), "what the packs want is named before any catalog was read")
				require.Empty(t, rig.provider.opens)

				broken.Store(false)
				time.Sleep(checkCatalogRetry)
				synctest.Wait()

				require.Empty(t, rig.host.Coverage("p1", checkRigConnection).Unread)
				require.Len(t, rig.provider.opens, 1)
			})
		})
	}
}

func TestAWithheldLabelReachesNoCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		open := rig.open(t, "pods")
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", nil, map[string]string{"team-secret": "hunter2"}))
		rig.judge()

		found := rig.findings().At(0)
		subject, held := rig.host.feed.lookup(checkConnectionOf(ingestConnectionKey{pluginID: "p1", connection: checkRigConnection}, "p1"), "pods", found.Key)
		require.True(t, held)
		facts, isFacts := subject.Facts.(derived.CheckFacts)
		require.True(t, isFacts)
		require.Equal(t, resourcecatalog.Withheld, facts.Labels["team-secret"])
	})
}

// An event that narrows has ended what is read when it returns, before anything of the connection runs.
func TestTurningAConnectionOffEndsItsFollowersAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		follower, _ := rig.host.follower(ingestConnectionKey{pluginID: "p1", connection: checkRigConnection}, "pods")
		require.NotNil(t, follower)

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))

		require.Error(t, follower.ctx.Err())
	})
}

func TestWhatWasFoundIsStaleWhileNothingIsReadAgainYet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		gate.hold()
		defer gate.release()

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		rig.judge()

		for finding := range rig.host.engine.Findings(checks.Query{}).All() {
			require.True(t, finding.IsStale())
		}
		require.Equal(t, CheckCoverageWaiting, rig.host.Coverage("p1", checkRigConnection).Unread)
	})
}

// A catalog that was asked for before the connection narrowed is of what was, and nothing is followed from it.
func TestACatalogAskedBeforeTheConnectionNarrowedIsNotUsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		gate := gateCatalog(rig.provider)
		gate.ownReads, gate.late = true, true
		gate.hold()
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "*")
		rig.start(t, "p1", checkRigConnection)
		<-gate.entered

		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, true))
		synctest.Wait()
		secretPods(rig.provider)
		prior := gate.holdNext()
		require.NoError(t, rig.host.store.SetOff("p1", checkRigConnection, false))
		synctest.Wait()
		// The old read is answered, and the one that was asked since is not yet.
		close(prior)
		synctest.Wait()

		require.Empty(t, rig.provider.opens, "nothing is followed from what was read before")
		require.False(t, rig.read())
		gate.release()
		synctest.Wait()
		for len(rig.provider.opens) != 0 {
			require.NotEqual(t, "pods", (<-rig.provider.opens).request.Target.Type, "the type turned sensitive before this was followed")
		}
	})
}

// A pack that is loaded once the history already reads a type joins that read: the plugin is not asked for another.
func TestALatePackJoinsTheStreamThatTheHistoryReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.settings.enabled.Store(true)
		rig.start(t, "p1", checkRigConnection)
		nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "one", "uid-1", nil, nil))
		synctest.Wait()

		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.judge()

		require.Equal(t, 1, rig.findings().Len())
		require.Empty(t, rig.provider.opens, "one stream for the history and the checks")
	})
}

func TestWhatNarrowedAConnectionVoidsTheTableBeingComputed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		key := ingestConnectionKey{pluginID: "p1", connection: checkRigConnection}
		rig.host.mu.Lock()
		c := rig.host.connections[key]
		catalog, asked := c.state.catalog, c.epoch
		c.narrowLocked()
		rig.host.mu.Unlock()

		c.apply(asked, catalog)

		follower, _ := rig.host.follower(key, "pods")
		require.Nil(t, follower)
	})
}

// A badge is of the member that the session holds, at its own address, while checks read the connection.
func TestABadgeIsOnlyOfWhatIsReadNow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)
		reference := rig.findings().At(0).Reference
		address, err := resourcev2.AddressKey(reference.Address)
		require.NoError(t, err)
		resource := graphquery.Resource{
			PluginID: "p1", AddressKey: address,
			Subject: resourcev2.Subject{Route: resourcev2.AccessRoute{Connection: checkRigConnection}, Reference: &reference},
		}
		require.Equal(t, 1, rig.host.badge(resource).Count)

		scoped := reference
		scoped.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "zone", Value: "other"}}
		elsewhere := resource
		elsewhere.Reference = &scoped
		require.Zero(t, rig.host.badge(elsewhere).Count, "another scope is another resource")

		follower, _ := rig.host.follower(ingestConnectionKey{pluginID: "p1", connection: checkRigConnection}, "pods")
		follower.mu.Lock()
		row := follower.rows[address]
		superseded := row
		superseded.receipt = "superseded"
		follower.rows[address] = superseded
		follower.mu.Unlock()
		require.Zero(t, rig.host.badge(resource).Count, "the session holds a newer row than the one judged")
		follower.mu.Lock()
		follower.rows[address] = row
		follower.mu.Unlock()

		// Ended while the badge was being read, when the table had already answered it.
		follower.cancel()
		require.Zero(t, rig.host.badge(resource).Count, "an ended follower serves nothing")

		// The switch is off before the host is told of it.
		rig.background.Store(false)
		require.Zero(t, rig.host.badge(resource).Count)
	})
}

func TestAStopHasBegunOnceTheGenerationIsCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		rig.start(t, "p1", checkRigConnection)

		rig.ctrl.plugins["p1"].cancel()

		require.False(t, rig.host.Connected("p1", checkRigConnection))
	})
}

// answerAll lists every session that is open and waiting, as list does.
func (r *checkRig) answerAll(t *testing.T) {
	t.Helper()
	for len(r.provider.opens) != 0 {
		open := <-r.provider.opens
		ingestSnapshot(open, resourcev2.EnumerationExhausted, ingestObservation(open, "one", "uid-1", map[string]resourcev2.Value{}, map[string]string{"app": "web"}))
		r.judge()
	}
}

func TestUninstallingAndShuttingDownThroughTheControllerEndTheChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newCheckRig(t)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "pods")
		rig.start(t, "p1", checkRigConnection)
		rig.list(t, "pods", resourcev2.EnumerationExhausted)

		require.NoError(t, rig.ctrl.ServiceShutdown())

		require.False(t, rig.host.Connected("p1", checkRigConnection))
		require.ErrorIs(t, rig.host.engine.Observe(checks.Connection{ID: "x", Provider: "p1"}), checks.ErrClosed)
	})
}

// A type that only a check of another plugin names is never followed, and takes none of the places of those that are.
func TestATypeThatIsNotFollowedTakesNoPlaceOfTheLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var names []string
		for i := range maxCheckTypes {
			names = append(names, fmt.Sprintf("a%02d", i))
		}
		rig, _ := newLendingRig(t, names...)
		get := rig.provider.CatalogFunc
		rig.provider.setCatalog(func(ctx context.Context, r resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := get(ctx, r)
			for _, name := range append(slices.Clone(names), "own.io/things") {
				typ := catalog.Types[1]
				typ.Type, typ.DisplayName = name, name
				catalog.Types = append(catalog.Types, typ)
			}
			return catalog, err
		})
		var lent []check.Check
		for _, name := range names {
			lent = append(lent, acmeCheck("c"+name, name, webLabel, nil))
		}
		loadAcme(t, rig, lent...)
		loadIngestCheck(t, rig.host.Engine(), "p1", "p1", "own.io/*")

		rig.start(t, "p1", checkRigConnection)
		rig.judge()

		require.Len(t, rig.provider.opens, 1, "the one type of the plugin's own check is followed")
	})
}

// Each type that is followed is a standing session: a pack that selects more types than the host follows is told which are left out.
func TestAPatternThatSelectsTooManyTypesIsLimited(t *testing.T) {
	const others = 3
	var catalog resourcev2.Catalog
	for i := range maxCheckTypes + others {
		catalog.Types = append(catalog.Types, ingestTestType(fmt.Sprintf("t%03d", i)))
	}
	last := catalog.Types[len(catalog.Types)-1].Type

	want := checkTable(catalog, []string{"*", last}, nil)
	limitCheckTypes(want, []string{"*", last})

	require.Empty(t, want[last].reason, "a type that a check names comes first")
	var over []string
	for typ, w := range want {
		if w.reason != "" {
			require.Equal(t, CheckCoverageOverLimit, w.reason)
			over = append(over, typ)
		}
	}
	require.ElementsMatch(t, []string{"t047", "t048", "t049"}, over)
}
