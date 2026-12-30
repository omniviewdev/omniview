package resource

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/access/accesstest"
	"github.com/omniviewdev/omniview/backend/pkg/graphextract"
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
	// snapshots counts how many times the switches were read once for a caller that asks about many connections, and asked how many times a switch was asked of the settings
	// by itself, which reads them each time.
	snapshots, asked int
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
	s.asked++
	return s.recorded[pluginID+"/"+connection]
}

// Recording reads the switches once: what it returns answers from that reading and asks the settings nothing.
func (s *hostSettings) Recording() func(string, string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshots++
	taken := maps.Clone(s.recorded)
	return func(pluginID, connection string) bool { return taken[pluginID+"/"+connection] }
}

// reads says how many readings of the switches were taken, and how many switches were asked of the settings one by one.
func (s *hostSettings) reads() (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshots, s.asked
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
	// ruleSets are the sets of rules that join keys that the ingest gave the history, in order.
	ruleSets [][]graphhistory.KeyLinkRule
	// written is every member that a listing gave the history, in order.
	written []graphhistory.Upsert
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

func (s *hostSink) SnapshotPart(population graphhistory.Population, upserts []graphhistory.Upsert) error {
	s.mu.Lock()
	s.written = append(s.written, upserts...)
	s.mu.Unlock()
	return s.Reference.SnapshotPart(population, upserts)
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

// slowFacts is a credential store that answers only after the person has turned something off.
type slowFacts struct{ meanwhile func() }

func (s slowFacts) CredentialFacts(context.Context) CredentialFacts {
	s.meanwhile()
	return CredentialFacts{Known: true}
}

func (slowFacts) OnCredentialChange(func()) {}

// The host's own writers read the switches and then may wait for the credential store. What was turned off meanwhile is not listed to them.
func TestTheHostListsNothingThatWasTurnedOffWhileTheCredentialStoreWasAsked(t *testing.T) {
	for name, c := range map[string]struct {
		active      bool
		recorded    []string
		connections []string
	}{
		"one connection left out":   {active: true, recorded: []string{"p1/kept"}, connections: []string{"kept"}},
		"the whole history off":     {active: false},
		"nothing changes meanwhile": {active: true, recorded: []string{"p1/kept", "p1/left"}, connections: []string{"kept", "left"}},
	} {
		t.Run(name, func(t *testing.T) {
			rig := buildHostRig(t, true)
			rig.settings.set(true, "p1/kept", "p1/left")
			rig.connections("p1", types.Connection{ID: "kept"}, types.Connection{ID: "left"})
			rig.ingest.connectionsListed("p1")
			rig.ingest.SetCredentialFacts(slowFacts{meanwhile: func() { rig.settings.set(c.active, c.recorded...) }})

			listed := rig.ingest.hostConnections("p1", 10)

			var connections []string
			total := 0
			for _, plugin := range listed {
				total += plugin.Total
				for _, connection := range plugin.Connections {
					connections = append(connections, connection.ID)
				}
			}
			assert.Equal(t, c.connections, connections)
			assert.Equal(t, len(c.connections), total)

			rig.ingest.credentialsChanged()
			assert.Equal(t, c.active, rig.ingest.readHostCredentials(context.Background()).Known, "the credentials are listed only while the history is on")
		})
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

// buildHostRig is an ingest over the reference history whose writers are not started, over a controller that runs the plugins p1 and p2.
func buildHostRig(t *testing.T, active bool) *hostRig {
	t.Helper()
	return buildHostRigOver(t, newHostSink(), true, active, "p1", "p2")
}

// buildHostRigOver is an ingest over a history, over a controller that runs the plugins it is given. A history that an earlier run recorded into is the one an ingest of a later
// run is given, and it is closed by whoever opened it: the rig closes it when it is the one that did.
func buildHostRigOver(t *testing.T, sink *hostSink, closes, active bool, plugins ...string) *hostRig {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	for _, plugin := range plugins {
		registerMockPlugin(ctrl, plugin, &mockProvider{})
	}
	rig := &hostRig{
		ctrl: ctrl, sink: sink, settings: &hostSettings{active: active},
		clock: &announcingClock{ingestFakeClock: &ingestFakeClock{}, retries: make(chan struct{}, 16)},
	}
	rig.ingest = newGraphIngest(ctrl, rig.sink, rig.settings, logging.NewNop(), rig.clock)
	ctrl.graphIngest.Store(rig.ingest)
	// The sink is closed after the ingest has ended: it belongs to whoever opened it.
	if closes {
		t.Cleanup(func() { assert.NoError(t, rig.sink.Close(context.Background())) })
	}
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

// waitEvents waits for the next n frames of the writers that end a listing or an observation.
func (r *hostRig) waitEvents(t *testing.T, n int) []hostFrame {
	t.Helper()
	frames := make([]hostFrame, n)
	for i := range frames {
		frames[i] = r.sink.next(t)
	}
	return frames
}

// environment is the environment the history named for the host.
func (r *hostRig) environment(t *testing.T) graphhistory.Environment {
	t.Helper()
	environment := r.ingest.host.Load().Environment()
	require.NotEmpty(t, environment)
	return environment
}

// find reads the connections of the host that are in the history, straight from it, with the options the query gives.
func (r *hostRig) find(t *testing.T, query graphhistory.FindQuery) []graphhistory.Match {
	t.Helper()
	environment := r.environment(t)
	query.Environment, query.Type = environment, hostgraph.ConnectionType
	query.Allow = []graphhistory.Population{{Environment: environment, Type: hostgraph.ConnectionType, Scope: ""}}
	result, err := r.sink.Find(context.Background(), query)
	require.NoError(t, err)
	return result.Matches
}

// nodes lists the connections of the host that are live in the history now, by name.
func (r *hostRig) nodes(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, match := range r.find(t, graphhistory.FindQuery{}) {
		names = append(names, match.Ref.Name)
	}
	return names
}

// closed lists the connections of the host whose nodes the history says were closed, by name.
func (r *hostRig) closed(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, match := range r.find(t, graphhistory.FindQuery{IncludeRemoved: true}) {
		if match.Removed {
			names = append(names, match.Ref.Name)
		}
	}
	return names
}

// readableBy lists, by name, the connections of the host that a call of the caller reads now, the closed ones and the history of every one included.
func (r *hostRig) readableBy(t *testing.T, policy *access.Policy, caller invocation.Principal) []string {
	t.Helper()
	reach, err := policy.Reach(context.Background(), caller, hostTarget())
	require.NoError(t, err)
	if len(reach.Allow()) == 0 {
		return nil
	}
	result, err := r.sink.Find(context.Background(), graphhistory.FindQuery{Environment: r.environment(t), Type: hostgraph.ConnectionType, IncludeRemoved: true, Allow: reach.Allow()})
	require.NoError(t, err)
	var names []string
	for _, match := range result.Matches {
		names = append(names, match.Ref.Name)
	}
	return names
}

func hostTarget() []invocation.Target {
	return []invocation.Target{{Provider: access.HostPlugin, Connection: access.HostConnection, ResourceType: "", Object: "", Action: "", Scope: nil}}
}

// hostReference names the node of a connection of the host in the host's terms.
func hostReference(plugin, connection string) resourcev2.ResourceReference {
	address := resourcev2.ResourceAddress{
		Provider: access.HostPlugin, Authority: access.HostAuthority, Type: hostgraph.ConnectionType,
		Scope: []resourcev2.ScopeEntry{{Dimension: hostgraph.ScopeConnection, Value: connection}, {Dimension: hostgraph.ScopePlugin, Value: plugin}}, ID: plugin + "/" + connection,
	}
	return resourcev2.ResourceReference{Address: address, Incarnation: nil}
}

// hostWindow returns the realm that created a window of the host, the context of a call from that window and its principal.
func hostWindow(t *testing.T) (invocation.AuthenticatedWindows, context.Context, invocation.Principal) {
	t.Helper()
	windows, open := newActionTestWindows(t.Context(), t, nil)
	transport := open(1)
	_, scope, err := windows.AdmitCaller(transport)
	require.NoError(t, err)
	return windows, transport, scope.Principal()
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
	assert.Equal(t, "end", rig.waitEvents(t, 1)[0].kind)
	rig.settle()

	ensured, caps := rig.sink.told()
	require.Len(t, ensured, 1)
	assert.Equal(t, hostgraph.EnvironmentSpec(), ensured[0], "the host environment is named by its one fingerprint")
	assert.Equal(t, []graphhistory.CapRequest{{Environment: rig.environment(t), Bytes: rig.settings.MaxSizeBytes()}}, caps,
		"and given the size the person allows, before anything is written into it")
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t))

	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha again"})
	rig.ingest.SettingsChanged()
	assert.Equal(t, "end", rig.waitEvents(t, 1)[0].kind, "the writers list again whenever the switches are decided again, and write what changed")
	rig.settle()
	ensured, caps = rig.sink.told()
	assert.Len(t, ensured, 1, "a change of the settings does not name the environment again")
	assert.Len(t, caps, 2, "it gives it the size the person allows now, as it gives every environment")

	rig.settings.set(false, "p1/a")
	rig.ingest.SettingsChanged()
	stopped := rig.waitEvents(t, 1)[0]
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
	require.Equal(t, "end", rig.waitEvents(t, 1)[0].kind)
	rig.settle()
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t), "a connection that the person does not record leaves no trace, and a plugin whose list is not known is not listed")

	rig.settings.set(true, "p1/a", "p1/b")
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{"p1/a", "p1/b"}, rig.nodes(t), "recording a connection records it, and what did not change is not written again")

	rig.connections("p1", types.Connection{ID: "b", Name: "Beta again"})
	rig.ctrl.emitConnectionSync("p1")
	rig.waitEvents(t, 3)
	rig.settle()
	assert.Equal(t, []string{"p1/b"}, rig.nodes(t), "a connection that the plugin no longer lists is no longer live")
	assert.Equal(t, []string{"p1/a"}, rig.closed(t), "and the history says its node was closed")
	assert.Len(t, rig.find(t, graphhistory.FindQuery{Labels: map[string]string{"name": "Beta again"}}), 1, "the name a person sees is the one the host lists")

	rig.ingest.pluginStopped("p1")
	stopped := rig.waitEvents(t, 1)[0]
	assert.Equal(t, "reset", stopped.kind)
	assert.Equal(t, graphhistory.ResetStopped, stopped.reason, "a plugin that stops is no longer observed")
	rig.settle()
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
	rig.waitEvents(t, 2)
	rig.settle()

	holders := rig.find(t, graphhistory.FindQuery{Key: cluster})
	require.Len(t, holders, 1)
	assert.Equal(t, "p1/a", holders[0].Ref.Name, "a connection holds the keys that identify what it reaches: the connection that is connected, and no other")

	rig.ingest.connectionStopped("p1", "a")
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Empty(t, rig.find(t, graphhistory.FindQuery{Key: cluster}), "a connection that is no longer connected has no plan, and so holds no key")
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

	keys, withheld, err := connectionKeysOf("p1", catalog, nil, nil)

	require.NoError(t, err)
	assert.Zero(t, withheld)
	assert.Equal(t, []graphhistory.Key{
		{Kind: link.KindK8sCluster, Value: "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10", Relationship: ""},
		{Kind: "p1.serial", Value: "abc-1", Relationship: ""},
	}, keys, "each value is written as its kind writes it, so that two spellings of one value are one key")

	none, _, err := connectionKeysOf("p1", resourcev2.Catalog{}, nil, nil)
	require.NoError(t, err)
	assert.Empty(t, none, "a plugin that declares none declares none")

	for name, bad := range map[string]resourcev2.Catalog{
		"a kind nobody declared":       {ConnectionKeys: []link.ConnectionKey{{Kind: "p2.serial", Value: "x"}}},
		"a value its kind refuses":     {ConnectionKeys: []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "not a uuid"}}},
		"a kind the host reserves":     {ConnectionKeys: []link.ConnectionKey{{Kind: "@uses/aws.arn", Value: "x"}}},
		"the same key twice":           {ConnectionKeys: []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"}, {Kind: link.KindK8sCluster, Value: "7D1E1A54-8BB3-4B1A-9F4A-0B6F5C2D3E10"}}},
		"a kind added by another name": {KeyKinds: []link.KindSpec{{Name: "p2.serial", Form: link.FormLower, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong}}, ConnectionKeys: []link.ConnectionKey{{Kind: "p2.serial", Value: "x"}}},
	} {
		keys, _, err = connectionKeysOf("p1", bad, nil, nil)
		require.ErrorIs(t, err, link.ErrInvalid, name)
		assert.Empty(t, keys, name)
	}
}

// A value of a sensitive kind is stored as the keyed hash that the installation's hasher makes of it, the one that the keys of resources are stored with: the node of a connection holds the
// hash, and the plain value goes nowhere. With no key to hash with the keys are left out and counted for the status to show, and no node holds one.
func TestConnectionKeysOfASensitiveKindAreStoredAsTheHashAndLeftOutAndCountedWhenNoKeyHashesThem(t *testing.T) {
	sensitive, err := link.NewSensitiveKind("host", link.KindSpec{Name: "host.serial", Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong})
	require.NoError(t, err)
	table, err := link.Core().With(sensitive)
	require.NoError(t, err)
	const plain = "S3CRET-SERIAL-VALUE"
	cluster := "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"
	declared := []link.ConnectionKey{{Kind: "host.serial", Value: plain}, {Kind: link.KindK8sCluster, Value: cluster}, {Kind: "host.serial", Value: plain + "-2"}}
	hashOf := func(value string) string {
		hashed, _ := (&fakeKeyHasher{ready: true}).Hash("host.serial", value)
		return hashed
	}

	holding := func(hasher graphextract.KeyHasher) func() graphextract.KeyHasher {
		return func() graphextract.KeyHasher { return hasher }
	}
	hashedKeys, hashedWithheld := connectionKeysIn(table, declared, nil, holding(&fakeKeyHasher{ready: true}))
	assert.Zero(t, hashedWithheld)
	assert.Equal(t, []graphhistory.Key{
		{Kind: "host.serial", Value: hashOf(plain), Relationship: ""}, {Kind: link.KindK8sCluster, Value: cluster, Relationship: ""}, {Kind: "host.serial", Value: hashOf(plain + "-2"), Relationship: ""},
	}, hashedKeys, "a key of a sensitive kind is the hash of the value as its kind writes it")
	for name, prepare := range map[string]func() graphextract.KeyHasher{
		"no way to prepare": nil, "no hasher": func() graphextract.KeyHasher { return nil }, "no key": holding(&fakeKeyHasher{ready: false}),
	} {
		keys, withheld := connectionKeysIn(table, declared, nil, prepare)
		assert.Equal(t, 2, withheld, "%s: the keys of a sensitive kind are left out, each counted", name)
		assert.Equal(t, []graphhistory.Key{{Kind: link.KindK8sCluster, Value: cluster, Relationship: ""}}, keys, name)
		encoded, marshalErr := json.Marshal(keys)
		require.NoError(t, marshalErr)
		assert.NotContains(t, string(encoded), plain, "the plain value goes to no key")
	}
	encoded, err := json.Marshal(hashedKeys)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), plain, "the plain value goes to no key")

	// What the plan of a connection holds reaches the host environment: a node holds the hash, and none holds the plain value.
	record := func(keys []graphhistory.Key, withheld int) *hostRig {
		rig := newHostRig(t)
		rig.settings.set(true, "p1/a")
		rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
		connected := rig.ingest.newConnection(ingestConnectionKey{pluginID: "p1", connection: "a"})
		connected.plan.connectionKeys, connected.plan.keysWithheld = keys, withheld
		rig.ingest.mu.Lock()
		rig.ingest.connections[connected.key] = connected
		rig.ingest.mu.Unlock()
		t.Cleanup(connected.cancel)
		rig.ctrl.emitConnectionSync("p1")
		rig.waitEvents(t, 1)
		rig.settle()
		return rig
	}
	hashedRig := record(hashedKeys, hashedWithheld)
	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 0, Invalid: 0}, hashedRig.ingest.HostMarks())
	assert.Len(t, hashedRig.find(t, graphhistory.FindQuery{Key: graphhistory.Key{Kind: "host.serial", Value: hashOf(plain), Relationship: ""}}), 1, "the node of the connection holds the hash")
	assert.Empty(t, hashedRig.find(t, graphhistory.FindQuery{Key: graphhistory.Key{Kind: "host.serial", Value: plain, Relationship: ""}}), "no node holds the plain value")

	leftKeys, leftWithheld := connectionKeysIn(table, declared, nil, nil)
	leftOutRig := record(leftKeys, leftWithheld)
	assert.Equal(t, hostgraph.Marks{OverCap: 0, Withheld: 2, Invalid: 0}, leftOutRig.ingest.HostMarks())
	assert.Len(t, leftOutRig.find(t, graphhistory.FindQuery{Key: graphhistory.Key{Kind: link.KindK8sCluster, Value: cluster, Relationship: ""}}), 1)
	assert.Empty(t, leftOutRig.find(t, graphhistory.FindQuery{Key: graphhistory.Key{Kind: "host.serial", Value: hashOf(plain), Relationship: ""}}), "no node holds a key of the sensitive kind")
}

// Whether a key of a connection is sensitive is the policy's to say, as it is for the keys of resources: the table of kinds says so, or the list of the host does. The hasher is asked for once, for the first value that
// needs it, and not at all for a connection that holds no such value.
func TestConnectionKeysInStoreAKindThatTheHostListsAsTheHashAndAskForTheHasherOnlyForIt(t *testing.T) {
	listedKind, err := link.NewKind("host", link.KindSpec{Name: "host.listed", Form: link.FormExact, Prefix: "", Cardinality: link.Exclusive, Strength: link.Strong})
	require.NoError(t, err)
	table, err := link.Core().With(listedKind)
	require.NoError(t, err)
	policy := NewGraphKeyPolicy(nil, func(kind string) bool { return kind == "host.listed" })
	cluster := "7d1e1a54-8bb3-4b1a-9f4a-0b6f5c2d3e10"
	hashOf := func(value string) string {
		hashed, _ := (&fakeKeyHasher{ready: true}).Hash("host.listed", value)
		return hashed
	}
	asked := 0
	prepare := func() graphextract.KeyHasher {
		asked++
		return &fakeKeyHasher{ready: true}
	}

	keys, withheld := connectionKeysIn(table, []link.ConnectionKey{{Kind: link.KindK8sCluster, Value: cluster}}, policy, prepare)
	assert.Zero(t, asked, "a connection that holds no value of a sensitive kind does not touch the key custody")
	assert.Zero(t, withheld)
	assert.Equal(t, []graphhistory.Key{{Kind: link.KindK8sCluster, Value: cluster, Relationship: ""}}, keys)

	declared := []link.ConnectionKey{{Kind: "host.listed", Value: "one"}, {Kind: link.KindK8sCluster, Value: cluster}, {Kind: "host.listed", Value: "two"}}
	keys, withheld = connectionKeysIn(table, declared, policy, prepare)
	assert.Equal(t, 1, asked, "and one that holds several asks once")
	assert.Zero(t, withheld)
	assert.Equal(t, []graphhistory.Key{
		{Kind: "host.listed", Value: hashOf("one"), Relationship: ""}, {Kind: link.KindK8sCluster, Value: cluster, Relationship: ""}, {Kind: "host.listed", Value: hashOf("two"), Relationship: ""},
	}, keys, "a kind that the host lists is stored as the hash, as the keys of resources of the kind are")

	keys, _ = connectionKeysIn(table, declared, nil, prepare)
	assert.Equal(t, 1, asked, "a host that lists no kind finds none sensitive in a table that marks none")
	assert.Equal(t, "one", keys[0].Value, "and stores the value as it is written")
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
	keys, withheld := rig.ingest.identityOf("p1", "conn-1")
	assert.Equal(t, plan.connectionKeys, keys, "and the host environment records them with the connection")
	assert.Zero(t, withheld)
	none, _ := rig.ingest.identityOf("p1", "conn-2")
	assert.Empty(t, none, "a connection that is not connected has none")
}

func TestHostConnectionsAreTheFirstByIdentifierThePersonRecordsWhateverOrderThePluginListsThemInAndTheCountOfThemAll(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/c", "p1/d", "p1/e")
	var listed []types.Connection
	for _, id := range []string{"e", "d", "c", "b", "a"} {
		listed = append(listed, types.Connection{ID: id, Name: "Connection " + id})
	}
	rig.connections("p1", listed...)
	rig.ingest.connectionsListed("p1")
	rig.waitEvents(t, 4)
	rig.settle()
	snapshots, asked := rig.settings.reads()

	plugins := rig.ingest.hostConnections("", 2)

	require.Len(t, plugins, 1)
	assert.Equal(t, 4, plugins[0].Total, "all the connections the person records are counted")
	require.Len(t, plugins[0].Connections, 2, "and no more than the limit of them are built")
	assert.Equal(t, []string{"a", "c"}, []string{plugins[0].Connections[0].ID, plugins[0].Connections[1].ID},
		"the first by identifier, so that which connections are inside a bound never depends on the order a plugin lists them in")
	assert.Equal(t, "Connection a", plugins[0].Connections[0].Name)
	readings, asking := rig.settings.reads()
	assert.Equal(t, snapshots+2, readings, "the switches of the person are read before the waits of the call and after them, and not once for each connection of the plugin")
	assert.Equal(t, asked, asking, "and no switch is asked of the settings by itself")
	assert.Empty(t, rig.ingest.hostConnections("p2", 2), "a topic names one plugin, and a plugin whose list is not known is not among them")
	assert.Len(t, rig.ingest.hostConnections("p1", 2), 1)
}

func TestHostObservationReadsTheSwitchesOnceForAllTheConnectionsItObserves(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/b", "p2/c")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.connections("p2", types.Connection{ID: "c", Name: "Gamma"})
	rig.ingest.connectionsListed("p1")
	rig.ingest.connectionsListed("p2")
	rig.waitEvents(t, 3)
	rig.settle()
	snapshots, asked := rig.settings.reads()

	observation, err := rig.ingest.ObserveHost(context.Background())

	require.NoError(t, err)
	require.Len(t, observation.Types, 1)
	assert.Len(t, observation.Types[0].Scopes, 3, "the three connections are read")
	readings, asking := rig.settings.reads()
	assert.Equal(t, snapshots+1, readings, "the switches are read once for a call, and not once for each population the host observes")
	assert.Equal(t, asked, asking)
}

// A plugin that is installed again and lists before the writer asked is told gone for good first, and listed after: what it held before is closed, and what it lists now is new.
func TestHostConnectionsKeepTheRemovalOfAPluginThatComesBackBeforeTheWriterAsks(t *testing.T) {
	rig := buildHostRig(t, true)
	rig.settings.set(true, "p1/a", "p1/b", "p1/c")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.ingest.connectionsListed("p1")
	rig.ingest.connectionsRemoved("p1")
	rig.connections("p1", types.Connection{ID: "b", Name: "Beta"}, types.Connection{ID: "c", Name: "Gamma"})
	rig.ingest.connectionsListed("p1")

	plugins := rig.ingest.hostConnections("p1", 10)

	require.Len(t, plugins, 2)
	assert.Equal(t, hostgraph.PluginConnections{Plugin: "p1", Total: 0, Connections: nil, Removed: true}, plugins[0], "the plugin is told gone, though it listed again meanwhile")
	assert.False(t, plugins[1].Removed)
	assert.Equal(t, 2, plugins[1].Total, "and then listed as it is now")
	again := rig.ingest.hostConnections("p1", 10)
	require.Len(t, again, 1, "it is told once: from then on the host owes the history the closing")
	assert.False(t, again[0].Removed)
}

// The history keeps live state for good, and a run of the host forgets what it recorded: the next run reads back what the history holds through the history's own read and closes
// what no plugin that is installed lists any more, a plugin that was uninstalled while the host was not running included.
func TestHostEnvironmentClosesWhatAnEarlierRunLeftThatNoInstalledPluginListsAnyMore(t *testing.T) {
	first := newHostRig(t)
	first.settings.set(true, "p1/a", "p1/b", "p2/c")
	first.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	first.connections("p2", types.Connection{ID: "c", Name: "Gamma"})
	first.ctrl.emitConnectionSync("p1")
	first.waitEvents(t, 2)
	first.ctrl.emitConnectionSync("p2")
	first.waitEvents(t, 1)
	first.settle()
	first.ingest.cancel()
	first.ingest.work.Wait()
	first.waitEvents(t, 3)
	require.Equal(t, []string{"p1/a", "p1/b", "p2/c"}, first.nodes(t), "the run ended and every node it recorded is live")

	// The next run: the connection b was deleted and the plugin p2 was uninstalled while the host was not running.
	second := buildHostRigOver(t, first.sink, false, true, "p1")
	second.settings.set(true, "p1/a")
	second.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	require.NoError(t, second.ingest.attachHost())
	second.ingest.PluginsInstalled([]string{"p1"})
	second.ingest.connectionsListed("p1")
	second.waitEvents(t, 5)
	second.settle()

	assert.Equal(t, []string{"p1/a"}, second.nodes(t), "only what an installed plugin lists is live")
	assert.ElementsMatch(t, []string{"p1/b", "p2/c"}, second.closed(t), "what the history held and no installed plugin lists any more is closed")
}

func TestHostEnvironmentClosesWhatAPluginHeldWhenItIsInstalledAgainBeforeTheWritersListAndRecordsWhatItListsNow(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ctrl.emitConnectionSync("p1")
	rig.waitEvents(t, 1)
	rig.settle()
	require.Equal(t, []string{"p1/a"}, rig.nodes(t))

	// The history refuses the next listing, so that the writers wait to try again while the plugin is uninstalled and installed again.
	rig.sink.mu.Lock()
	rig.sink.beginErr = graphhistory.ErrRelist
	rig.sink.mu.Unlock()
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha again"})
	rig.ingest.SettingsChanged()
	assert.Equal(t, "reset", rig.waitEvents(t, 1)[0].kind)
	receive(t, rig.clock.retries, "wait before it tries again")
	_ = rig.ctrl.OnPluginUninstalled("p1")
	rig.ctrl.emitConnectionSync("p1")

	rig.clock.fire()
	events := rig.waitEvents(t, 3)
	rig.settle()

	assert.Equal(t, []string{"end", "reset", "end"}, []string{events[0].kind, events[1].kind, events[2].kind}, "what the plugin held is closed, and then what it lists now is recorded")
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t))
}

func TestHostWriterStopsRecordingIntoAnEnvironmentThatIsBeingClearedAndRecordsAgainWhenItHasBeen(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ctrl.emitConnectionSync("p1")
	listed := rig.waitEvents(t, 1)[0]
	environment := listed.population.Environment

	// A clearing of the history begins: what records into the environment ends before the first step takes its cutoff.
	rig.ingest.stopRecordingIn(environment)
	stopped := rig.waitEvents(t, 1)[0]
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
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{"p1/a"}, rig.nodes(t), "the host records again")
	assert.Equal(t, environment, rig.environment(t), "in the environment it has")
}

func TestHostWriterListsAgainWhenTheHistoryAsksForItAndWhenItForgetsTheEnvironment(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.ctrl.emitConnectionSync("p1")
	listed := rig.waitEvents(t, 1)[0]

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventRelist, Population: listed.population, Relist: graphhistory.RelistOverflow})
	assert.Equal(t, hostFrame{kind: "end", population: listed.population, reason: ""}, rig.waitEvents(t, 1)[0], "a population the history asks for is listed again")

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventRelist, Population: listed.population, Relist: graphhistory.RelistUnknownEnvironment})
	assert.Equal(t, "end", rig.waitEvents(t, 1)[0].kind, "and so is every population when the history no longer knows the environment")
	rig.settle()
	ensured, caps := rig.sink.told()
	assert.Len(t, ensured, 2, "which is named again")
	assert.Len(t, caps, 2, "and given its cap again")

	rig.ingest.onSinkEvent(graphhistory.Event{Kind: graphhistory.EventResumed})
	assert.Equal(t, "end", rig.waitEvents(t, 1)[0].kind, "a history that went on after a stop for want of room is listed again")
}

func TestHostWriterTriesAgainWhenTheClockOfTheIngestEndsItsWaitAndEndsWithTheIngestWhenTheHistoryIsGone(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.sink.mu.Lock()
	rig.sink.beginErr = graphhistory.ErrRelist
	rig.sink.mu.Unlock()

	rig.ctrl.emitConnectionSync("p1")
	failed := rig.waitEvents(t, 1)[0]
	assert.Equal(t, "reset", failed.kind, "a listing that the history refused is an open listing: the host says it lost its place")
	assert.Equal(t, graphhistory.ResetContinuityLost, failed.reason)
	receive(t, rig.clock.retries, "wait before it tries again")
	assert.Empty(t, rig.sink.events, "and lists nothing meanwhile")

	rig.clock.fire()
	assert.Equal(t, "end", rig.waitEvents(t, 1)[0].kind, "it lists again when the wait of the ingest's clock ends")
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

// What the host records of itself is read by the host and by the windows it created itself, and by no other caller: not a plugin, an agent, or a page of a browser, which is a
// window too.
func TestHostWriterIsReadByTheHostAndTheHostsOwnWindowsAndByNoOtherCaller(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/b")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.ctrl.emitConnectionSync("p1")
	rig.waitEvents(t, 2)
	rig.settle()
	windows, _, created := hostWindow(t)
	// A connection of another plugin that the policy knows, so that what a caller that may not read the host reaches is not empty by default.
	policy := access.New(
		accesstest.NewSources(accesstest.Observing("p2", "z", "env-of-p2", "widgets")),
		access.WithHost(rig.ingest), access.WithAgents(allowEveryConnection{}), access.WithHostWindows(windows),
	)
	environment := rig.environment(t)

	for name, caller := range map[string]invocation.Principal{
		"host":                      invocation.NewScope(invocation.KindHost).Principal(),
		"a window the host created": created,
	} {
		reach, err := policy.Reach(context.Background(), caller, hostTarget())
		require.NoError(t, err, name)
		require.Equal(t, []graphhistory.Population{
			{Environment: environment, Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope("p1", "a")},
			{Environment: environment, Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope("p1", "b")},
		}, reach.Allow(), name)
		assert.Equal(t, []string{"p1/a", "p1/b"}, rig.readableBy(t, policy, caller), name)
		location, located := reach.Locate(graphhistory.Ref{Environment: environment, Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope("p1", "a"), Name: "p1/a"})
		require.True(t, located, name)
		assert.Equal(t, access.HostPlugin, location.PluginID, name)
		assert.Equal(t, access.HostConnection, location.Route.Connection, name)
		assert.Equal(t, hostReference("p1", "a").Address, location.Reference.Address, name)
		require.NoError(t, resourcev2.ValidateAddress(location.Reference.Address), "the host names what it records of itself with an address that every reader of an address accepts")
	}

	for name, caller := range map[string]invocation.Principal{
		"plugin-ui":                         invocation.ForPluginUI("p2", invocation.ForWindow(nil, "", nil).Principal()).Principal(),
		"plugin":                            invocation.ForPlugin("p2").Principal(),
		"agent":                             invocation.ForAgent("session-1").Principal(),
		"a page of a browser or an auditor": invocation.ForWindow(nil, "", nil).Principal(),
	} {
		own := []graphhistory.Population{{Environment: "env-of-p2", Type: "widgets", Scope: ""}}
		reach, err := policy.Reach(context.Background(), caller, append(hostTarget(), invocation.Target{Provider: "p2", Connection: "z"}))
		require.NoError(t, err, name)
		if caller.Kind() != invocation.KindWindow {
			assert.Equal(t, own, reach.Allow(), "%s: what it reads of its own is all it reads", name)
		}
		assert.Equal(t, access.NotPermitted, reach.Connections()[0].Reason, name)
		assert.Empty(t, rig.readableBy(t, policy, caller), "%s: and it reads no node of the host", name)
		expanded, err := policy.Reach(context.Background(), caller, nil)
		require.NoError(t, err, name)
		for _, population := range expanded.Allow() {
			assert.NotEqual(t, environment, population.Environment, "%s: a caller that may not read it reads none of it when it names no target either", name)
		}
		_, located := expanded.Locate(graphhistory.Ref{Environment: environment, Type: hostgraph.ConnectionType, Scope: hostgraph.ConnectionScope("p1", "a"), Name: "p1/a"})
		assert.False(t, located, "%s: and can name none of what the host records of itself", name)
	}
}

// A connection that the person stops recording is read by nobody from that moment: the host says at each call which nodes are readable, so it does not wait for the writers
// to list again, and what the history holds of the node afterwards (the closed node, its history, its keys) is read by nobody either. The history keeps what it recorded, as it
// does of the resources of a connection that is not recorded, until it ages out.
func TestHostEnvironmentRevokesTheNodeOfAConnectionTheMomentThePersonStopsRecordingIt(t *testing.T) {
	rig := newHostRig(t)
	windows, _, window := hostWindow(t)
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
	rig.waitEvents(t, 2)
	rig.settle()
	policy := access.New(rig.ingest, access.WithHost(rig.ingest), access.WithHostWindows(windows))
	assert.Equal(t, []string{"p1/a", "p1/b"}, rig.readableBy(t, policy, window))

	// The person turns the switch of a off. The writers have not listed again: the very next call reads no node of a.
	rig.settings.set(true, "p1/b")
	assert.Equal(t, []string{"p1/b"}, rig.readableBy(t, policy, window), "a node is read only while the person records its connection")
	reach, err := policy.Reach(context.Background(), window, hostTarget())
	require.NoError(t, err)
	_, why := reach.Ref(access.HostPlugin, resourcev2.AccessRoute{Connection: access.HostConnection}, hostReference("p1", "a"))
	assert.Equal(t, access.Unlisted, why, "nor the history of it, which a read of the node by its address would give")
	byKey, err := rig.sink.Find(context.Background(), graphhistory.FindQuery{Key: cluster, IncludeRemoved: true, Allow: reach.Allow()})
	require.NoError(t, err)
	assert.Empty(t, byKey.Matches, "nor the node that holds the keys of what it reaches")

	// The writers list again: the node is closed. The history holds it, and nobody reads it.
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 2)
	rig.settle()
	assert.Equal(t, []string{"p1/a"}, rig.closed(t), "the history says the node of a connection that is not recorded was closed, so that it ages out")
	assert.Equal(t, []string{"p1/b"}, rig.readableBy(t, policy, window), "and the closed node, with its history, is read by no call")

	// The person turns it on again: the connection is recorded again, and read again.
	rig.settings.set(true, "p1/a", "p1/b")
	rig.ingest.SettingsChanged()
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{"p1/a", "p1/b"}, rig.readableBy(t, policy, window))
}

// A plugin that is uninstalled has no connections any more: its nodes are closed, where those of a plugin that only stops stay as they were last seen.
func TestHostEnvironmentClosesTheNodesOfAPluginThatIsUninstalledAndKeepsThoseOfOneThatOnlyStops(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p2/c")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"})
	rig.connections("p2", types.Connection{ID: "c", Name: "Gamma"})
	rig.ctrl.emitConnectionSync("p1")
	rig.waitEvents(t, 1)
	rig.ctrl.emitConnectionSync("p2")
	rig.waitEvents(t, 1)
	rig.settle()

	rig.ingest.pluginStopped("p1")
	assert.Equal(t, "reset", rig.waitEvents(t, 1)[0].kind)
	rig.settle()
	assert.Equal(t, []string{"p1/a", "p2/c"}, rig.nodes(t), "a plugin that stops, as one that restarts does, leaves its nodes as they were last seen")
	assert.Empty(t, rig.closed(t))

	// The controller tells the ingest that the plugin is gone for good; what else it erases is not the question here.
	_ = rig.ctrl.OnPluginUninstalled("p1")
	events := rig.waitEvents(t, 2)
	rig.settle()
	assert.Equal(t, "end", events[0].kind, "a complete listing of nothing closes the nodes of the plugin")
	assert.Equal(t, "reset", events[1].kind)
	assert.Equal(t, []string{"p2/c"}, rig.nodes(t), "no node of the plugin that was uninstalled stays live, and the others are as they were")
	assert.Equal(t, []string{"p1/a"}, rig.closed(t))

	// A plugin that is installed again and lists its connections is recorded again.
	rig.ctrl.emitConnectionSync("p1")
	rig.waitEvents(t, 1)
	rig.settle()
	assert.Equal(t, []string{"p1/a", "p2/c"}, rig.nodes(t))
}

// allowEveryConnection is the policy of a relay that lets every session read every connection, the host's own source included.
type allowEveryConnection struct{}

func (allowEveryConnection) SessionCurrent(session string) bool { return session != "" }

func (allowEveryConnection) Reads(string, string, string) bool { return true }

// A window finds what the host records of itself through the service it reads the graph with, named as it names every resource: the history is asked for what the reach
// holds, every resource of the answer is admitted again, and nothing of a plugin's catalog is asked for one that no plugin serves. A page of a browser is refused.
func TestHostWriterIsFoundByAWindowThroughTheServiceThatReadsTheGraph(t *testing.T) {
	rig := newHostRig(t)
	rig.settings.set(true, "p1/a", "p1/b")
	rig.connections("p1", types.Connection{ID: "a", Name: "Alpha"}, types.Connection{ID: "b", Name: "Beta"})
	rig.ctrl.emitConnectionSync("p1")
	rig.waitEvents(t, 2)
	rig.settle()
	windows, transport, _ := hostWindow(t)
	boundary := invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	admission := NewGraphHistoryAdmission(rig.ingest.ValidateReference, windows.WindowRealm, boundary, rig.settings, rig.ingest, logging.NewNop())
	policy := access.New(rig.ingest, access.WithRecording(rig.settings.Enabled), access.WithWindows(windows), access.WithHost(rig.ingest), access.WithHostWindows(windows))
	service := NewGraphQueryService(admission, NewGraphHub(rig.sink, admission, policy, nil), policy, nil)
	target := graphquery.Target{PluginID: access.HostPlugin, Route: resourcev2.AccessRoute{Connection: access.HostConnection}, Reference: nil}

	found, err := service.Find(transport, graphquery.FindRequest{Target: target, Type: hostgraph.ConnectionType})

	require.NoError(t, err)
	require.Len(t, found.Matches, 2)
	first := found.Matches[0].Resource
	assert.Equal(t, access.HostPlugin, first.PluginID)
	assert.Equal(t, access.HostConnection, first.Route.Connection)
	require.NotNil(t, first.Reference)
	assert.Equal(t, hostReference("p1", "a").Address, first.Reference.Address)
	assert.NotEmpty(t, first.AddressKey)
	answer, err := json.Marshal(found)
	require.NoError(t, err)
	assert.NotContains(t, string(answer), string(rig.environment(t)), "no environment handle reaches a window")

	// A reference that names something the host does not record of itself is refused, and no plugin is asked about it.
	stranger := hostReference("p1", "a")
	stranger.Address.Type = "widgets"
	_, err = service.History(transport, graphquery.HistoryRequest{Target: graphquery.Target{PluginID: access.HostPlugin, Route: target.Route, Reference: &stranger}})
	require.Error(t, err)
	assert.Equal(t, "INVALID_REQUEST", codeOf(t, err))
	_, err = service.History(transport, graphquery.HistoryRequest{Target: graphquery.Target{PluginID: access.HostPlugin, Route: target.Route, Reference: first.Reference}})
	require.NoError(t, err, "the history of a connection of the host is read as the history of any resource")

	// The person stops recording a connection: the same window reads no history of its node.
	rig.settings.set(true, "p1/b")
	_, err = service.History(transport, graphquery.HistoryRequest{Target: graphquery.Target{PluginID: access.HostPlugin, Route: target.Route, Reference: first.Reference}})
	require.Error(t, err, "the history of a node of a connection that is not recorded is read by no call")
	again, err := service.Find(transport, graphquery.FindRequest{Target: target, Type: hostgraph.ConnectionType, IncludeRemoved: true})
	require.NoError(t, err)
	require.Len(t, again.Matches, 1)
	assert.Equal(t, "p1/b", again.Matches[0].Resource.Reference.Address.ID)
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
