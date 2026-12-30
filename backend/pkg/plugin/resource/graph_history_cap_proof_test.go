package resource

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory/graphhistorytest"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The proof of the cap path: the host's ingest gives the person's size limit to a history as the cap of each environment it names, the history keeps each environment
// to it by itself, and what the history says of its environments is what the hub tells a window of a connection. It is written over any provider of the seam
// ([proveTheCapPath]), so that the provider that a build links runs the same proof as the in-memory reference that this package runs it over.

// capPathGuard is how long a step of the proof may take before it is taken for a hang: a guard, not a bound that is tested. A step that writes to a history on disk takes
// a fraction of a second, and many times that on a loaded disk, where the build that links a provider runs this proof.
const capPathGuard = 2 * time.Minute

// capPathHistory is a history that the proof runs over: the provider, and the way to move the time that it stamps what it records with.
type capPathHistory struct {
	graphhistory.Backend
	advance func(time.Duration)
}

// capPathSink is the history as the ingest of the proof sees it: it notes the environments it was asked to name, and what was recorded into each, after the history took it.
type capPathSink struct {
	graphhistory.Backend
	mu           sync.Mutex
	environments map[string]graphhistory.Environment
	updates      map[graphhistory.Environment]int
	listings     map[graphhistory.Environment]int
	refused      []error
}

func (s *capPathSink) EndSnapshot(population graphhistory.Population, complete bool) error {
	err := s.Backend.EndSnapshot(population, complete)
	s.mu.Lock()
	if err == nil {
		s.listings[population.Environment]++
	} else {
		s.refused = append(s.refused, err)
	}
	s.mu.Unlock()
	return err
}

// listed is how many listings of the types of an environment the history took.
func (s *capPathSink) listed(environment graphhistory.Environment) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listings[environment]
}

func (s *capPathSink) EnsureEnvironment(ctx context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	environment, err := s.Backend.EnsureEnvironment(ctx, spec)
	if err == nil {
		s.mu.Lock()
		s.environments[spec.DisplayName] = environment
		s.mu.Unlock()
	}
	return environment, err
}

func (s *capPathSink) Update(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	err := s.Backend.Update(population, upserts, removes)
	s.mu.Lock()
	if err == nil {
		s.updates[population.Environment]++
	} else {
		s.refused = append(s.refused, err)
	}
	s.mu.Unlock()
	return err
}

// named is the handle the history gave the environment of a connection.
func (s *capPathSink) named(connection string) graphhistory.Environment {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.environments[connection]
}

// recorded is how many changes the history took into an environment.
func (s *capPathSink) recorded(environment graphhistory.Environment) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updates[environment]
}

// capPathRig is a plugin with two connections, each of which reads an environment of its own and lists one node and one pod that runs on it (the ingest follows the types of a
// recorded relationship), and the ingest that records them into the history.
type capPathRig struct {
	sink     *capPathSink
	provider *ingestProvider
	settings *ingestSettings
	ingest   *GraphIngest
	sessions map[string]scriptedSourceOpen
}

func newCapPathRig(t testing.TB, history graphhistory.Backend) *capPathRig {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	rig := &capPathRig{
		sink: &capPathSink{
			Backend: history, environments: make(map[string]graphhistory.Environment), updates: make(map[graphhistory.Environment]int), listings: make(map[graphhistory.Environment]int),
		},
		settings: &ingestSettings{}, sessions: make(map[string]scriptedSourceOpen),
	}
	base := &mockProvider{}
	base.setCatalog(func(_ context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "pods")
		rig.provider.mu.Lock()
		defer rig.provider.mu.Unlock()
		catalog.Revision = rig.provider.revision
		pods, nodes := catalog.Types[0], catalog.Types[0]
		nodes.Type, nodes.DisplayName = "nodes", "nodes"
		for _, descriptor := range []*resourcev2.ResourceType{&pods, &nodes} {
			descriptor.DefaultRepresentation = "native"
			descriptor.Environment = ingestTestEnvironment("uid-" + request.Route.Connection)
			descriptor.Facts, descriptor.History = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: ""}}, rig.provider.history[descriptor.Type]
			descriptor.Capabilities = append(slicesClone(descriptor.Capabilities), resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
			descriptor.IdentityDimensions, descriptor.QueryDimensions = ingestDimensions(nil), ingestDimensions(nil)
			for i := range descriptor.Capabilities {
				descriptor.Capabilities[i].Scope = resourcev2.QueryScope{}
			}
		}
		catalog.Types = []resourcev2.ResourceType{pods, nodes}
		return catalog, nil
	})
	base.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, resourceType string) ([]resourcev2.RelationshipDescriptor, error) {
		rig.provider.mu.Lock()
		defer rig.provider.mu.Unlock()
		return rig.provider.declarations[resourceType], nil
	}
	rig.provider = &ingestProvider{
		scriptedSourceProvider: &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 16)}, mu: sync.Mutex{}, revision: "", declarations: nil,
		facts: make(map[string][]resourcev2.FactField), history: make(map[string]*resourcev2.HistoryPolicy),
	}
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	registerMockPlugin(ctrl, "p1", rig.provider)
	engine := derived.NewEngine(derived.Options{})
	engine.Start()
	ctrl.SetDerived(engine)
	t.Cleanup(func() {
		ctrl.visualDemand.stop()
		engine.Stop()
	})
	rig.settings.enabled.Store(true)
	rig.ingest = newGraphIngest(ctrl, rig.sink, rig.settings, logging.NewNop(), &ingestFakeClock{})
	ctrl.graphIngest.Store(rig.ingest)
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), capPathGuard)
		defer cancel()
		assert.NoError(t, rig.ingest.Shutdown(shutdown))
	})
	return rig
}

// session waits for the host to open the session of a type of a connection, and returns it.
func (r *capPathRig) session(t testing.TB, connection, typ string) scriptedSourceOpen {
	t.Helper()
	deadline := time.After(capPathGuard)
	for {
		if open, found := r.sessions[connection+"/"+typ]; found {
			return open
		}
		select {
		case open := <-r.provider.opens:
			r.sessions[open.request.Target.Route.Connection+"/"+open.request.Target.Type] = open
		case <-deadline:
			t.Fatalf("no session of the type %q of the connection %q was opened", typ, connection)
		}
	}
}

// pod is the observation of the one pod of a connection, whose labels the proof changes to give the history one version for each change.
func (r *capPathRig) pod(connection string, revision string) resourcev2.SourceObservation {
	return ingestObservation(r.sessions[connection+"/pods"], "pod-"+connection, "uid-"+connection, ingestNodeName("node-1"), map[string]string{"revision": revision})
}

// capPathUsage is what the history says it holds of an environment, and where its history starts.
func capPathUsage(t *testing.T, history graphhistory.Backend, environment graphhistory.Environment) (graphhistory.EnvironmentUsage, graphhistory.Instant) {
	t.Helper()
	info, err := history.Info(context.Background())
	require.NoError(t, err)
	var start graphhistory.Instant
	for _, horizon := range info.Horizons {
		if horizon.Environment == environment {
			start = horizon.HistoryStart
		}
	}
	for _, usage := range info.Environments {
		if usage.Environment == environment {
			return usage, start
		}
	}
	t.Fatalf("the history does not list the environment %q", environment)
	return graphhistory.EnvironmentUsage{}, ""
}

// proveTheCapPath records two connections into the history that open returns, each into an environment of its own, and has the person lower the size limit to half of what one
// of them holds. The history must then hold that environment to the new cap, by expiring the oldest of it, and leave the other as it was, though it too has the new cap; and the hub must tell
// a window of each connection what the history says of the environment the connection reads. The history is the provider of a build or the in-memory reference: the proof names no one of them.
func proveTheCapPath(t *testing.T, open func(t *testing.T) capPathHistory) {
	t.Helper()
	ctx := context.Background()
	history := open(t)
	rig := newCapPathRig(t, history)
	const generous = int64(1) << 30
	rig.settings.maxSize.Store(generous)

	for _, connection := range []string{"busy", "quiet"} {
		rig.ingest.connectionReady("p1", connection)
	}
	for _, connection := range []string{"busy", "quiet"} {
		nodes, pods := rig.session(t, connection, "nodes"), rig.session(t, connection, "pods")
		ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
		ingestSnapshot(pods, resourcev2.EnumerationExhausted, rig.pod(connection, "0"))
	}
	busy, quiet := rig.sink.named("busy"), rig.sink.named("quiet")
	require.NotEmpty(t, busy)
	require.NotEmpty(t, quiet)
	require.NotEqual(t, busy, quiet, "the two connections read two environments")
	for _, environment := range []graphhistory.Environment{busy, quiet} {
		require.Eventually(t, func() bool { return rig.sink.listed(environment) >= 2 }, capPathGuard, time.Millisecond, "the history takes the listings of the nodes and of the pods (it refused %v)", rig.sink.refused)
	}

	// The busy connection changes its pod again and again: each change is a version, and all but the last are history that the cap may expire.
	const changes = 40
	for revision := 1; revision <= changes; revision++ {
		history.advance(time.Minute)
		next := rig.pod("busy", string(rune('a'+revision%26))+string(rune('a'+revision/26)))
		sourceSend(rig.sessions["busy/pods"].stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})
		require.Eventually(t, func() bool { return rig.sink.recorded(busy) >= revision }, capPathGuard, time.Millisecond, "the history takes change %d of the busy connection (it refused %v)", revision, rig.sink.refused)
	}
	require.NoError(t, rig.sink.Flush(ctx))

	// Each environment has the cap that the person's limit is, from the moment a connection named it, and neither is over it.
	busyBefore, busyStart := capPathUsage(t, history, busy)
	quietBefore, quietStart := capPathUsage(t, history, quiet)
	assert.Equal(t, generous, busyBefore.CapBytes)
	assert.Equal(t, generous, quietBefore.CapBytes)
	assert.False(t, busyBefore.OverCap)
	require.Greater(t, busyBefore.UsedBytes, quietBefore.UsedBytes, "the busy connection holds the history of its changes, and the quiet one does not")

	// The person lowers the limit to half of what the busy connection holds: more than the quiet one holds, and more than the live state of either.
	lowered := busyBefore.UsedBytes / 2
	require.Greater(t, lowered, quietBefore.UsedBytes)
	rig.settings.maxSize.Store(lowered)
	rig.ingest.SettingsChanged()

	require.Eventually(t, func() bool {
		usage, _ := capPathUsage(t, history, busy)
		return usage.UsedBytes <= lowered
	}, capPathGuard, time.Millisecond, "the history holds the busy environment to the new cap by expiring its oldest history")
	busyAfter, busyStartAfter := capPathUsage(t, history, busy)
	assert.Equal(t, lowered, busyAfter.CapBytes)
	assert.False(t, busyAfter.OverCap, "what is left of the busy environment is live state, and it is within the cap")
	assert.Greater(t, busyStartAfter, busyStart, "the history of the busy environment starts later: the oldest of it expired")

	quietAfter, quietStartAfter := capPathUsage(t, history, quiet)
	assert.Equal(t, lowered, quietAfter.CapBytes, "the quiet environment has the new cap too")
	assert.Equal(t, quietBefore.UsedBytes, quietAfter.UsedBytes, "and loses nothing: a cap touches the environment that it is for, and no other")
	assert.Equal(t, quietStart, quietStartAfter)

	// The hub tells an authenticated host window what the history holds of the environments the connection reads.
	windows, openWindow := newActionTestWindows(ctx, t, nil)
	transport := openWindow(1)
	_, scope, windowErr := windows.AdmitCaller(transport)
	require.NoError(t, windowErr)
	admission := NewGraphHistoryAdmission(
		func(context.Context, string, resourcev2.AccessRoute, resourcev2.ResourceReference) error { return nil },
		windows.WindowRealm, invocation.NewBoundary(nil), rig.settings, rig.ingest, logging.NewNop(),
	)
	hub := NewGraphHub(history, admission, access.New(rig.ingest, access.WithWindows(windows), access.WithHostWindows(windows)), nil)
	for connection, want := range map[string]graphhistory.EnvironmentUsage{"busy": busyAfter, "quiet": quietAfter} {
		admitted, err := invocation.NewBoundary(nil).Admit(scope.Context(transport), graphquery.OperationInfo, invocation.Target{Provider: "p1", Connection: connection})
		require.NoError(t, err)
		info, err := hub.Info(admitted, scope.Principal(), graphquery.InfoRequest{PluginID: "p1", Route: resourcev2.AccessRoute{Connection: connection}}, graphquery.WithSize())
		require.NoError(t, err)
		assert.Equal(t, graphquery.Size{UsedBytes: want.UsedBytes, CapBytes: lowered, OverCap: false}, info.Size, connection)
	}
}

func TestTheCapPathOverTheReferenceHistory(t *testing.T) {
	proveTheCapPath(t, func(t *testing.T) capPathHistory {
		reference := graphhistorytest.NewReference()
		t.Cleanup(func() {
			closing, cancel := context.WithTimeout(context.Background(), capPathGuard)
			defer cancel()
			assert.NoError(t, reference.Close(closing))
		})
		return capPathHistory{Backend: reference, advance: reference.Advance}
	})
}
