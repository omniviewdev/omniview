package resource

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/hostgraph"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// hostGuard is how long a test waits for something the writers of the host environment do before it fails. It decides no outcome: every wait ends on a frame of the
// writers, and this ends a test that no frame will end.
const hostGuard = time.Minute

// hostSettings are the switches of the person that the writers of the host environment follow: the history as a whole, and each connection.
type hostSettings struct {
	mu       sync.Mutex
	active   bool
	recorded map[string]bool
}

func (s *hostSettings) set(active bool, recorded ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active, s.recorded = active, make(map[string]bool, len(recorded))
	for _, connection := range recorded {
		s.recorded[connection] = true
	}
}

func (s *hostSettings) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *hostSettings) Enabled(pluginID, connection string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recorded[pluginID+"/"+connection]
}

func (s *hostSettings) NeighbourhoodDepth() int { return 2 }
func (s *hostSettings) RetentionDays() int      { return 30 }
func (s *hostSettings) MaxSizeBytes() int64     { return 1 << 20 }
func (s *hostSettings) Promptness() graphhistory.Promptness {
	return graphhistory.PromptnessLive
}

// hostFrame is a frame of the writers of the host environment that ends a listing or an observation, once the history has taken it.
type hostFrame struct {
	kind       string
	population graphhistory.Population
	reason     graphhistory.ResetReason
}

// announcingClock is the fake clock of the ingest that says when the writers of the host environment start a wait before they try again. Nothing else the ingest waits on
// is told.
type announcingClock struct {
	*ingestFakeClock
	retries chan struct{}
}

func (c *announcingClock) After(delay time.Duration) <-chan time.Time {
	wait := c.ingestFakeClock.After(delay)
	if delay == hostgraph.RetryAfter {
		c.retries <- struct{}{}
	}
	return wait
}

// hostSink is the reference history that says what the host asked of it, and refuses what a test tells it to.
type hostSink struct {
	*graphhistorytest.Reference
	mu      sync.Mutex
	ensured []graphhistory.EnvironmentSpec
	caps    []graphhistory.CapRequest
	events  chan hostFrame
	// beginErr is what the next listing that begins is answered, once; ensureErr is what every request for an environment is answered.
	beginErr  error
	ensureErr error
}

func newHostSink() *hostSink {
	return &hostSink{Reference: graphhistorytest.NewReference(), events: make(chan hostFrame, 256)}
}

func (s *hostSink) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	s.mu.Lock()
	s.ensured = append(s.ensured, spec)
	refused := s.ensureErr
	s.mu.Unlock()
	if refused != nil {
		return "", refused
	}
	return s.Reference.EnsureEnvironment(ctx, spec)
}

func (s *hostSink) BeginSnapshot(population graphhistory.Population) error {
	s.mu.Lock()
	refused := s.beginErr
	s.beginErr = nil
	s.mu.Unlock()
	if refused != nil {
		return refused
	}
	return s.Reference.BeginSnapshot(population)
}

func (s *hostSink) SetCap(ctx context.Context, request graphhistory.CapRequest) error {
	s.mu.Lock()
	s.caps = append(s.caps, request)
	s.mu.Unlock()
	return s.Reference.SetCap(ctx, request)
}

func (s *hostSink) EndSnapshot(population graphhistory.Population, complete bool) error {
	defer func() { s.events <- hostFrame{kind: "end", population: population, reason: ""} }()
	return s.Reference.EndSnapshot(population, complete)
}

func (s *hostSink) Reset(population graphhistory.Population, reason graphhistory.ResetReason) error {
	defer func() { s.events <- hostFrame{kind: "reset", population: population, reason: reason} }()
	return s.Reference.Reset(population, reason)
}

func (s *hostSink) told() ([]graphhistory.EnvironmentSpec, []graphhistory.CapRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ensured), slices.Clone(s.caps)
}

// next waits for the next frame that ends a listing or an observation.
func (s *hostSink) next(t *testing.T) hostFrame {
	t.Helper()
	select {
	case frame := <-s.events:
		return frame
	case <-time.After(hostGuard):
		require.FailNow(t, "the writers of the host environment queued no frame that ends a listing or an observation")
		return hostFrame{}
	}
}

// hostRig is an ingest with the writers of the host environment over the reference history, and a controller whose connections the test sets.
type hostRig struct {
	ctrl     *controller
	sink     *hostSink
	settings *hostSettings
	clock    *announcingClock
	ingest   *GraphIngest
}

// newHostRig is the writers of the host environment while the history is on.
func newHostRig(t *testing.T) *hostRig {
	t.Helper()
	return startHostRig(t, true)
}

// buildHostRig is an ingest over the reference history whose writers are not started.
func buildHostRig(t *testing.T, active bool) *hostRig {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	rig := &hostRig{
		ctrl: ctrl, sink: newHostSink(), settings: &hostSettings{active: active},
		clock: &announcingClock{ingestFakeClock: &ingestFakeClock{}, retries: make(chan struct{}, 16)},
	}
	rig.ingest = newGraphIngest(ctrl, rig.sink, rig.settings, logging.NewNop(), rig.clock)
	ctrl.graphIngest.Store(rig.ingest)
	// The sink is closed after the ingest has ended: it belongs to whoever opened it.
	t.Cleanup(func() { assert.NoError(t, rig.sink.Close(context.Background())) })
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), hostGuard)
		defer cancel()
		assert.NoError(t, rig.ingest.Shutdown(ctx))
	})
	return rig
}

func startHostRig(t *testing.T, active bool) *hostRig {
	t.Helper()
	rig := buildHostRig(t, active)
	require.NoError(t, rig.ingest.attachHost(), "the writers of the host environment can be written together")
	// The writers list once when they begin: the test starts from the idle writers, and what it tells them is the only thing they list.
	rig.settle()
	return rig
}

// connections sets the list of connections the host holds for a plugin, as the plugin listed them.
func (r *hostRig) connections(pluginID string, listed ...types.Connection) {
	r.ctrl.connsMu.Lock()
	r.ctrl.connections[pluginID] = listed
	r.ctrl.connsMu.Unlock()
}

// settle returns when the writers are idle: they have ended the pass they were in. A request to stop what they wrote into an environment that is not theirs is served
// between two passes, and changes nothing.
func (r *hostRig) settle() {
	r.ingest.host.Load().Stop(context.Background(), "an environment that is not the host's")
}

// environment is the environment the history named for the host.
func (r *hostRig) environment(t *testing.T) graphhistory.Environment {
	t.Helper()
	environment := r.ingest.host.Load().Environment()
	require.NotEmpty(t, environment)
	return environment
}

// nodes lists the connections of the host that are live in the history, as "plugin name".
func (r *hostRig) nodes(t *testing.T) []string {
	t.Helper()
	environment := r.environment(t)
	result, err := r.sink.Find(context.Background(), graphhistory.FindQuery{
		Environment: environment, Type: hostgraph.ConnectionType, Allow: []graphhistory.Population{{Environment: environment, Type: hostgraph.ConnectionType, Scope: ""}},
	})
	require.NoError(t, err)
	names := make([]string, 0, len(result.Matches))
	for _, match := range result.Matches {
		names = append(names, match.Ref.Name)
	}
	return names
}

func TestHostEnvironmentIsRecordedUnderTheHistorySwitchOfTheIngestAndGivenItsCap(t *testing.T) {
	rig := startHostRig(t, false)
	rig.settings.set(false, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ctrl.emitConnectionSync("p1")
	rig.settle()

	ensured, _ := rig.sink.told()
	assert.Empty(t, ensured, "a history that is off is not asked for anything: no environment is named")

	rig.settings.set(true, "p1/a")
	rig.ingest.SettingsChanged()
	assert.Equal(t, "end", rig.sink.next(t).kind)
	rig.settle()

	ensured, caps := rig.sink.told()
	require.Len(t, ensured, 1)
	assert.Equal(t, hostgraph.EnvironmentSpec(), ensured[0], "the host environment is named by its one fingerprint")
	assert.Equal(t, []graphhistory.CapRequest{{Environment: rig.environment(t), Bytes: rig.settings.MaxSizeBytes()}}, caps,
		"and given the size the person allows, before anything is written into it")
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t))

	rig.settings.set(true, "p1/a")
	rig.ingest.SettingsChanged()
	assert.Equal(t, "end", rig.sink.next(t).kind, "the writers list again whenever the switches are decided again")
	rig.settle()
	ensured, caps = rig.sink.told()
	assert.Len(t, ensured, 1, "a change of the settings does not name the environment again")
	assert.Len(t, caps, 2, "it gives it the size the person allows now, as it gives every environment")

	rig.settings.set(false, "p1/a")
	rig.ingest.SettingsChanged()
	stopped := rig.sink.next(t)
	assert.Equal(t, "reset", stopped.kind)
	assert.Equal(t, graphhistory.ResetStopped, stopped.reason, "turning the history off ends what the host observes of itself")
	observation, err := rig.ingest.ObserveHost(context.Background())
	require.NoError(t, err)
	assert.Empty(t, observation.Types, "and the host reads nothing of it")
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t), "what it recorded stays as it was last seen")
}

func TestConnectionWriterRecordsTheConnectionsThePersonRecordsAndFollowsTheListsOfTheirPlugins(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.connections("p2", types.Connection{ID: "c", Name: "Gamma"})

	// A host that has just started, and a plugin that has not listed yet, are no claim that a connection is gone: nothing is recorded until a plugin's list is known.
	rig.ingest.hostChanged()
	rig.settle()
	ensured, _ := rig.sink.told()
	assert.Len(t, ensured, 1, "the environment is named, and no population is written")
	require.Empty(t, rig.sink.events, "no listing is written for a plugin whose list the host does not know")

	rig.ctrl.emitConnectionSync("p1")
	require.Equal(t, "end", rig.sink.next(t).kind)
	rig.settle()
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t), "a connection that the person does not record leaves no trace, and a plugin whose list is not known is not listed")

	rig.settings.set(true, "p1/a", "p1/b")
	rig.ingest.SettingsChanged()
	rig.sink.next(t)
	rig.settle()
	assert.Equal(t, []string{"p1/a", "p1/b"}, rig.nodes(t), "recording a connection records it")

	rig.connections("p1", types.Connection{ID: "b", Name: "Beta again"})
	rig.ctrl.emitConnectionSync("p1")
	rig.sink.next(t)
	rig.settle()
	assert.Equal(t, []string{"p1/b"}, rig.nodes(t), "a connection that the plugin no longer lists is no longer live")
	renamed, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{
		Environment: rig.environment(t), Type: hostgraph.ConnectionType, Labels: map[string]string{"name": "Beta again"},
		Allow: []graphhistory.Population{{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Scope: ""}},
	})
	require.NoError(t, err)
	assert.Len(t, renamed.Matches, 1, "and the name a person sees is the one the host lists")

	rig.ingest.pluginStopped("p1")
	stopped := rig.sink.next(t)
	assert.Equal(t, "reset", stopped.kind)
	assert.Equal(t, graphhistory.ResetStopped, stopped.reason, "a plugin that stops is no longer observed")
	assert.Equal(t, []string{"p1/b"}, rig.nodes(t), "and what was recorded of its connections stays as it was last seen")
}

func TestConnectionWriterRecordsTheKeysOfAConnectionFromItsPlanAndNoneOnceItIsNotConnected(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/b")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	cluster := graphhistory.Key{Kind: link.KindK8sCluster, Value: "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10", Relationship: ""}
	connected := rig.ingest.newConnection(ingestConnectionKey{pluginID: "p1", connection: "a"})
	connected.plan.connectionKeys = []graphhistory.Key{cluster}
	rig.ingest.mu.Lock()
	rig.ingest.connections[connected.key] = connected
	rig.ingest.mu.Unlock()
	t.Cleanup(connected.cancel)

	rig.ctrl.emitConnectionSync("p1")
	rig.sink.next(t)
	rig.settle()

	holders, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{
		Key: cluster, Allow: []graphhistory.Population{{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Scope: ""}},
	})
	require.NoError(t, err)
	require.Len(t, holders.Matches, 1)
	assert.Equal(t, "p1/a", holders.Matches[0].Ref.Name, "a connection holds the keys that identify what it reaches: the connection that is connected, and no other")

	rig.ingest.connectionStopped("p1", "a")
	rig.sink.next(t)
	rig.settle()
	gone, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{
		Key: cluster, Allow: []graphhistory.Population{{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Scope: ""}},
	})
	require.NoError(t, err)
	assert.Empty(t, gone.Matches, "a connection that is no longer connected has no plan, and so holds no key")
	assert.Equal(t, []string{"p1/a", "p1/b"}, rig.nodes(t), "but it is still a connection of the host")
}

func TestConnectionKeysOfACatalogAreTheKeysItsPluginDeclaresWrittenAsTheirKindsWriteThem(t *testing.T) {
	catalog := resourcev2.Catalog{
		KeyKinds: []link.KindSpec{{Name: "p1.serial", Form: link.FormLower, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}},
		ConnectionKeys: []link.ConnectionKey{
			{Kind: link.KindK8sCluster, Value: "7D1E1A54-8BB3-4B1A-9F4A-0B6F5C2D3E10"},
			{Kind: "p1.serial", Value: "  ABC-1  "},
		},
	}

	keys, err := connectionKeysOf("p1", catalog)

	require.NoError(t, err)
	assert.Equal(t, []graphhistory.Key{
		{Kind: link.KindK8sCluster, Value: "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10", Relationship: ""},
		{Kind: "p1.serial", Value: "abc-1", Relationship: ""},
	}, keys, "each value is written as its kind writes it, so that two spellings of one value are one key")

	none, err := connectionKeysOf("p1", resourcev2.Catalog{})
	require.NoError(t, err)
	assert.Empty(t, none, "a plugin that declares none declares none")

	for name, bad := range map[string]resourcev2.Catalog{
		"a kind nobody declared":       {ConnectionKeys: []link.ConnectionKey{{Kind: "p2.serial", Value: "x"}}},
		"a value its kind refuses":     {ConnectionKeys: []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "not a uuid"}}},
		"a kind the host reserves":     {ConnectionKeys: []link.ConnectionKey{{Kind: "@uses/aws.arn", Value: "x"}}},
		"the same key twice":           {ConnectionKeys: []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"}, {Kind: link.KindK8sCluster, Value: "7D1E1A54-8BB3-4B1A-9F4A-0B6F5C2D3E10"}}},
		"a kind added by another name": {KeyKinds: []link.KindSpec{{Name: "p2.serial", Form: link.FormLower, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}}, ConnectionKeys: []link.ConnectionKey{{Kind: "p2.serial", Value: "x"}}},
	} {
		keys, err = connectionKeysOf("p1", bad)
		require.ErrorIs(t, err, link.ErrInvalid, name)
		assert.Empty(t, keys, name)
	}
}

func TestIngestPlansTheKeysThatTheCatalogOfAConnectionDeclares(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.provider.connectionKeys = []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "7D1E1A54-8BB3-4B1A-9F4A-0B6F5C2D3E10"}}
	rig.ingest.connectionReady("p1", "conn-1")
	rig.open(t, "pods")

	held := rig.ingest.connection("p1", "conn-1")
	require.NotNil(t, held)
	plan, _, _ := held.decided()
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindK8sCluster, Value: "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10", Relationship: ""}}, plan.connectionKeys)
	assert.Equal(t, plan.connectionKeys, rig.ingest.identityOf("p1", "conn-1"), "and the host environment records them with the connection")
	assert.Empty(t, rig.ingest.identityOf("p1", "conn-2"), "a connection that is not connected has none")
}

func TestHostWriterStopsRecordingIntoAnEnvironmentThatIsBeingClearedAndRecordsAgainWhenItHasBeen(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ctrl.emitConnectionSync("p1")
	listed := rig.sink.next(t)
	environment := listed.population.Environment

	// A clearing of the history begins: what records into the environment ends before the first step takes its cutoff.
	rig.ingest.stopRecordingIn(environment)
	stopped := rig.sink.next(t)
	assert.Equal(t, hostFrame{kind: "reset", population: listed.population, reason: graphhistory.ResetStopped}, stopped)
	observation, err := rig.ingest.ObserveHost(context.Background())
	require.NoError(t, err)
	assert.Empty(t, observation.Types, "and what the host records of itself is not read")

	cleared, err := rig.sink.Clear(context.Background(), graphhistory.ClearRequest{Environment: environment, MaxRows: graphhistory.DefaultClearRows})
	require.NoError(t, err)
	for cleared.More {
		cleared, err = rig.sink.Clear(context.Background(), graphhistory.ClearRequest{Environment: environment, Before: cleared.Before, MaxRows: graphhistory.DefaultClearRows})
		require.NoError(t, err)
	}
	assert.Empty(t, rig.nodes(t), "the clearing removed what was recorded")

	// Every connection decides again when the clearing ends, and so do the writers of the host environment.
	rig.ingest.decideAgain()
	rig.sink.next(t)
	rig.settle()
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t), "the host records again")
	assert.Equal(t, environment, rig.environment(t), "in the environment it has")
}

func TestHostWriterListsAgainWhenTheHistoryAsksForItAndWhenItForgetsTheEnvironment(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ctrl.emitConnectionSync("p1")
	listed := rig.sink.next(t)

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventRelist, Population: listed.population, Relist: graphhistory.RelistOverflow})
	assert.Equal(t, hostFrame{kind: "end", population: listed.population, reason: ""}, rig.sink.next(t), "a population the history asks for is listed again")

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventRelist, Population: listed.population, Relist: graphhistory.RelistUnknownEnvironment})
	assert.Equal(t, "end", rig.sink.next(t).kind, "and so is every population when the history no longer knows the environment")
	rig.settle()
	ensured, caps := rig.sink.told()
	assert.Len(t, ensured, 2, "which is named again")
	assert.Len(t, caps, 2, "and given its cap again")

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventResumed})
	assert.Equal(t, "end", rig.sink.next(t).kind, "a history that went on after a stop for want of room is listed again")
}

func TestHostWriterTriesAgainWhenTheClockOfTheIngestEndsItsWaitAndEndsWithTheIngestWhenTheHistoryIsGone(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.sink.mu.Lock()
	rig.sink.beginErr = graphhistory.ErrRelist
	rig.sink.mu.Unlock()

	rig.ctrl.emitConnectionSync("p1")
	failed := rig.sink.next(t)
	assert.Equal(t, "reset", failed.kind, "a listing that the history refused is an open listing: the host says it lost its place")
	assert.Equal(t, graphhistory.ResetContinuityLost, failed.reason)
	receive(t, rig.clock.retries, "wait before it tries again")
	assert.Empty(t, rig.sink.events, "and lists nothing meanwhile")

	rig.clock.fire()
	assert.Equal(t, "end", rig.sink.next(t).kind, "it lists again when the wait of the ingest's clock ends")
	rig.settle()
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t))

	// A history that is gone ends the work of the ingest, as it ends the work of a connection, and nothing is tried again.
	gone := buildHostRig(t, true)
	gone.sink.mu.Lock()
	gone.sink.ensureErr = graphhistory.ErrUnavailable
	gone.sink.mu.Unlock()
	require.NoError(t, gone.ingest.attachHost())
	select {
	case <-gone.ingest.ctx.Done():
	case <-time.After(hostGuard):
		require.FailNow(t, "the ingest did not end when the history could not be used")
	}
	assert.Empty(t, gone.clock.retries, "a history that is gone is not tried again")
}

func receive(t *testing.T, events <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-events:
	case <-time.After(hostGuard):
		require.FailNow(t, "the writers did not "+what)
	}
}

func TestHostWriterIsReadByAWindowAndByNoOtherKindOfCaller(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/b")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.ctrl.emitConnectionSync("p1")
	rig.sink.next(t)
	rig.settle()
	// A connection of another plugin that the policy knows, so that what a caller that may not read the host reaches is not empty by default.
	policy := access.New(
		accesstest.NewSources(accesstest.Observing("p2", "z", "env-of-p2", "widgets")), access.WithHost(rig.ingest), access.WithAgents(allowEveryConnection{}),
	)
	named := invocation.Target{Provider: access.HostPlugin, Connection: access.HostConnection}

	for name, caller := range map[string]invocation.Principal{
		"host":   invocation.NewScope(invocation.KindHost).Principal(),
		"window": invocation.ForWindow(nil, "", nil).Principal(),
	} {
		reach, err := policy.Reach(context.Background(), caller, []invocation.Target{named})
		require.NoError(t, err, name)
		require.Equal(t, []graphhistory.Population{{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Scope: hostScope("p1")}}, reach.Allow(), name)
		found, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Allow: reach.Allow()})
		require.NoError(t, err, name)
		require.Len(t, found.Matches, 2, name)
		location, located := reach.Locate(found.Matches[0].Ref)
		require.True(t, located, name)
		assert.Equal(t, access.HostPlugin, location.PluginID, name)
		assert.Equal(t, access.HostConnection, location.Route.Connection, name)
		assert.Equal(t, hostgraph.ConnectionType, location.Reference.Address.Type, name)
		assert.Equal(t, "p1/a", location.Reference.Address.ID, name)
		require.NoError(t, resourcev2.ValidateAddress(location.Reference.Address), "the host names what it records of itself with an address that every reader of an address accepts")
	}

	for name, caller := range map[string]invocation.Principal{
		"plugin-ui": invocation.ForPluginUI("p2", invocation.ForWindow(nil, "", nil).Principal()).Principal(),
		"plugin":    invocation.ForPlugin("p2").Principal(),
		"agent":     invocation.ForAgent("session-1").Principal(),
	} {
		own := []graphhistory.Population{{Environment: "env-of-p2", Type: "widgets", Scope: ""}}
		reach, err := policy.Reach(context.Background(), caller, []invocation.Target{named, {Provider: "p2", Connection: "z"}})
		require.NoError(t, err, name)
		assert.Equal(t, own, reach.Allow(), "%s: what it reads of its own is all it reads", name)
		assert.Equal(t, access.NotPermitted, reach.Connections()[0].Reason, name)
		expanded, err := policy.Reach(context.Background(), caller, nil)
		require.NoError(t, err, name)
		assert.Equal(t, own, expanded.Allow(), "%s: a caller that may not read it reads none of it when it names no target either", name)
		_, located := expanded.Locate(graphhistory.Ref{Environment: rig.environment(t), Type: hostgraph.ConnectionType, Scope: hostScope("p1"), Name: "p1/a"})
		assert.False(t, located, "%s: and can name none of what the host records of itself", name)
	}
}

func hostScope(plugin string) string {
	return graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: hostgraph.ScopePlugin, Value: plugin}})
}

// allowEveryConnection is the policy of a relay that lets an agent read every connection.
type allowEveryConnection struct{}

func (allowEveryConnection) Reads(string, string) bool { return true }

// A window finds what the host records of itself through the service it reads the graph with, named as it names every resource: the history is asked for what the reach
// holds, every resource of the answer is admitted again, and nothing of a plugin's catalog is asked for one that no plugin serves.
func TestHostWriterIsFoundByAWindowThroughTheServiceThatReadsTheGraph(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/b")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.ctrl.emitConnectionSync("p1")
	rig.sink.next(t)
	rig.settle()
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	admission := NewGraphHistoryAdmission(rig.ingest.ValidateReference, invocation.NewScope(invocation.KindWindow), boundary, rig.settings, rig.ingest, logging.NewNop())
	policy := access.New(rig.ingest, access.WithRecording(rig.settings.Enabled), access.WithHost(rig.ingest))
	service := NewGraphQueryService(admission, NewGraphHub(rig.sink, admission, policy), policy)
	hostTarget := graphquery.Target{PluginID: access.HostPlugin, Route: resourcev2.AccessRoute{Connection: access.HostConnection}, Reference: nil}

	found, err := service.Find(context.Background(), graphquery.FindRequest{Target: hostTarget, Type: hostgraph.ConnectionType})

	require.NoError(t, err)
	require.Len(t, found.Matches, 2)
	first := found.Matches[0].Resource
	assert.Equal(t, access.HostPlugin, first.PluginID)
	assert.Equal(t, access.HostConnection, first.Route.Connection)
	require.NotNil(t, first.Reference)
	assert.Equal(t, resourcev2.ResourceAddress{
		Provider: access.HostPlugin, Authority: access.HostAuthority, Type: hostgraph.ConnectionType,
		Scope: []resourcev2.ScopeEntry{{Dimension: hostgraph.ScopePlugin, Value: "p1"}}, ID: "p1/a",
	}, first.Reference.Address)
	assert.NotEmpty(t, first.AddressKey)
	answer, err := json.Marshal(found)
	require.NoError(t, err)
	assert.NotContains(t, string(answer), string(rig.environment(t)), "no environment handle reaches a window")

	// A reference that names something the host does not record of itself is refused, and no plugin is asked about it.
	stranger := resourcev2.ResourceReference{Address: first.Reference.Address, Incarnation: nil}
	stranger.Address.Type = "widgets"
	_, err = service.History(context.Background(), graphquery.HistoryRequest{Target: graphquery.Target{PluginID: access.HostPlugin, Route: hostTarget.Route, Reference: &stranger}})
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
	_, err = service.History(context.Background(), graphquery.HistoryRequest{Target: graphquery.Target{PluginID: access.HostPlugin, Route: hostTarget.Route, Reference: first.Reference}})
	require.NoError(t, err, "the history of a connection of the host is read as the history of any resource")
}

func TestHostWritersOfTheIngestHoldTheirOwnRulesTogether(t *testing.T) {
	rig := newHostRig(t)

	assert.NotNil(t, rig.ingest.host.Load())
	observation, err := rig.ingest.ObserveHost(context.Background())
	require.NoError(t, err)
	assert.Equal(t, access.HostPlugin, observation.Provider)
	assert.Empty(t, observation.Types, "nothing is listed before a plugin's list is known")

	var none *GraphIngest
	_, err = none.ObserveHost(context.Background())
	require.ErrorIs(t, err, access.ErrNotConnected, "an ingest that does not exist records nothing of the host")
	_, err = new(GraphIngest).ObserveHost(context.Background())
	require.ErrorIs(t, err, access.ErrNotConnected, "and an ingest with no writers records none")
}
