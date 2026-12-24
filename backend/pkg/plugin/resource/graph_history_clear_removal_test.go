package resource

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap/zapcore"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the host does when a person removes a connection that records: it tells the record the name the person saw, before the removal takes the connection
// out of the list, its sources end without a warning for each type they followed, which the removal is the reason of, and one line says that it stopped
// following the connection once the removal succeeded.

func TestTheSourcesOfAConnectionThatIsBeingRemovedEndWithNoWarningForEachTypeAndOneLineSaysTheRemovalWhenItSucceeded(t *testing.T) {
	rig := ingestDetailsRig(t)
	backend := newRecordingBackend()
	rig.ingest.log = logging.New(logging.Config{Name: "omniview", Backend: backend, Level: logging.NewLevelController(logging.LevelDebug)})
	key := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}
	held := rig.ingest.newConnection(key)
	rig.ingest.mu.Lock()
	rig.ingest.connections[key] = held
	rig.ingest.mu.Unlock()
	ends := func() {
		for _, typ := range []string{"nodes", "pods"} {
			newIngestSource(held, ingestType{typ: typ}, "env-1", "r1", nil).finish(errSourceReadDenied)
		}
	}
	warned := func() int { return backend.logs.FilterLevelExact(zapcore.WarnLevel).Len() }
	said := func() int { return backend.logs.FilterLevelExact(zapcore.InfoLevel).Len() }

	ends()
	require.Equal(t, 2, warned(), "the control: a connection that loses its access is told of for each type")

	rig.ingest.connectionRemoving("p1", "conn-1")
	ends()
	assert.Equal(t, 2, warned(), "but the sources of a connection that a person is removing end without a warning")
	assert.Zero(t, said(), "and nothing is said of the removal before it is known to have succeeded")

	rig.ingest.connectionKept("p1", "conn-1")
	ends()
	assert.Equal(t, 4, warned(), "a removal that failed leaves the connection as it was, and the warning with it")
	assert.Zero(t, said())

	rig.ingest.connectionRemoving("p1", "conn-1")
	rig.ingest.connectionRemoved("p1", "conn-1", "East cluster")
	infos := backend.logs.FilterLevelExact(zapcore.InfoLevel)
	require.Equal(t, 1, infos.Len(), "one line says that the ingest stopped following it, at the level of a person's choice, once the removal succeeded")
	assert.Equal(t, "graph history stopped following a connection that was removed", infos.All()[0].Message)
}

func TestASourceThatParksOnAChangeOfTheCatalogWhileItsConnectionIsBeingRemovedStillWakesTheConnectionForARemovalThatFails(t *testing.T) {
	rig := ingestDetailsRig(t)
	key := ingestConnectionKey{pluginID: "p1", connection: "conn-1"}
	held := rig.ingest.newConnection(key)
	rig.ingest.mu.Lock()
	rig.ingest.connections[key] = held
	rig.ingest.mu.Unlock()
	rig.ingest.connectionRemoving("p1", "conn-1")

	newIngestSource(held, ingestType{typ: "pods"}, "env-1", "r1", nil).finish(errIngestCatalogChanged)
	rig.ingest.connectionKept("p1", "conn-1")

	select {
	case <-held.poke:
	default:
		t.Fatal("the connection was not woken to plan again, and nothing else wakes a connection whose source parked on a change of the catalog")
	}
}

func TestRemovingAConnectionTellsTheRecordTheNameAPersonSawBeforeItTakesTheConnectionOutOfTheList(t *testing.T) {
	h := newFailureHarness(t, listedConnection("c1", "kind-dev", "https://one"))
	ctx := testInvocationContext()
	require.NoError(t, h.ctrl.RenameConnection(ctx, failurePlugin, "c1", "North"))
	listAll(t, h.ctrl, failurePlugin)
	details := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	recordsInto(details, failurePlugin, "c1", "env-1", GraphHistoryDetailsRecorded, "pods")
	ingest := newGraphIngest(h.ctrl, newIngestSink(), &ingestSettings{}, logging.NewNop(), &ingestFakeClock{})
	ingest.details = details
	h.ctrl.graphIngest.Store(ingest)

	require.NoError(t, h.ctrl.RemoveConnection(ctx, failurePlugin, "c1"))

	removed := details.clearOf(failurePlugin, "c1")
	assert.True(t, removed.Gone)
	assert.Equal(t, "North", removed.Name, "the name the person gave it, which the removal takes away with the connection")
	assert.True(t, removed.Clearable, "and its history, which a person who did not choose to clear it with the connection may still clear")
}

func TestARemovalThatFailsLeavesTheConnectionAsItWasWithNothingKeptOfItAndNothingSaidOfIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := connectionOverlayTestProvider()
	registerMockPlugin(ctrl, "plugin", provider)
	ctx := testInvocationContext()
	_, err := ctrl.SaveConnectionProfile(ctx, "plugin", profileTestConnection("route", "endpoint"), nil)
	require.NoError(t, err)
	details := NewGraphHistoryDetailsRecord(nil, logging.NewNop())
	recordsInto(details, "plugin", "route", "env-1", GraphHistoryDetailsRecorded, "pods")
	backend := newRecordingBackend()
	ingest := newGraphIngest(ctrl, newIngestSink(), &ingestSettings{}, logging.New(logging.Config{Name: "omniview", Backend: backend, Level: logging.NewLevelController(logging.LevelDebug)}), &ingestFakeClock{})
	ingest.details = details
	ctrl.graphIngest.Store(ingest)
	key := ingestConnectionKey{pluginID: "plugin", connection: "route"}
	held := ingest.newConnection(key)
	ingest.mu.Lock()
	ingest.connections[key] = held
	ingest.mu.Unlock()
	removingDuring := false
	provider.ApplyConnectionOverlayFunc = func(context.Context, resourcev2.ConnectionOverlay) error {
		removingDuring = held.removing.Load()
		return errors.New("the plugin refused the change")
	}

	require.Error(t, ctrl.RemoveConnection(ctx, "plugin", "route"))

	assert.True(t, removingDuring, "while the removal is under way what ends the sources of the connection is no warning")
	assert.False(t, held.removing.Load(), "and when it failed the connection is as it was: what ends its sources is warned of again")
	assert.False(t, details.clearOf("plugin", "route").Gone, "nothing is kept of a removal that did not happen")
	assert.Zero(t, backend.logs.FilterLevelExact(zapcore.InfoLevel).Len(), "and nothing is said of it")
	ingest.mu.Lock()
	_, followed := ingest.connections[key]
	ingest.mu.Unlock()
	assert.True(t, followed, "the ingest goes on following the connection")
}

// environmentGate holds the decision of a connection where it names its environment to the history, and lets it go when the test says: the decision is
// past the plan it made from the catalog and before it tells the record what it decided.
type environmentGate struct {
	*ingestSink
	entered chan struct{}
	release chan struct{}
}

func (g *environmentGate) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	<-g.release
	return g.ingestSink.EnsureEnvironment(ctx, spec)
}

func TestADecisionThatIsUnderWayWhenAConnectionIsRemovedDoesNotPutBackWhatTheRemovalForgot(t *testing.T) {
	rig := ingestDetailsRig(t)
	gate := &environmentGate{ingestSink: rig.sink, entered: make(chan struct{}, 1), release: make(chan struct{})}
	rig.ingest.sink = gate
	details := rig.ingest.details
	recordsInto(details, "p1", "conn-1", "env-1", GraphHistoryDetailsRecorded, "pods")
	rig.ingest.connectionReady("p1", "conn-1")
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the connection did not decide")
	}

	rig.ingest.connectionRemoved("p1", "conn-1", "East cluster")
	close(gate.release)
	require.Eventually(t, func() bool {
		rig.ingest.mu.Lock()
		defer rig.ingest.mu.Unlock()
		return len(rig.ingest.ending) == 0
	}, 10*time.Second, time.Millisecond, "the decision that was under way ends with the connection")

	removed := details.clearOf("p1", "conn-1")
	assert.True(t, removed.Gone, "the connection is still one that was removed: the decision did not take it back")
	assert.Equal(t, "East cluster", removed.Name)
	_, noted := detailsEntryOf(details, "p1", "conn-1", "pods")
	assert.False(t, noted, "and did not tell the record how it records the types of a connection that is gone")
}
