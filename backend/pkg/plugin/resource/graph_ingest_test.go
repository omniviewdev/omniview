package resource

import (
	"context"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/log/logtest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The ingest is driven with the host's own source sessions, fed by a scripted provider, and a sink that writes down what
// it is told. Nothing waits on a clock: the time the ingest waits on is stepped by the test.

// ingestFrame is one call the ingest made to the sink.
type ingestFrame struct {
	kind       string
	population graphhistory.Population
	upserts    []graphhistory.Upsert
	removes    []graphhistory.Remove
	complete   bool
	reason     graphhistory.ResetReason
}

// breaks says what a frame does against the bounds of the history, by the checks of the seam: an implementation refuses a
// frame that breaks one, and the ingest answers a refusal by listing the type again.
func (f ingestFrame) breaks() []string {
	var found []string
	if err := f.population.Validate(); err != nil {
		found = append(found, f.kind+": "+err.Error())
	}
	for _, upsert := range f.upserts {
		if err := upsert.Validate(); err != nil {
			found = append(found, f.kind+" "+upsert.Name+": "+err.Error())
		}
		if !f.population.Covers(graphhistory.Ref{Environment: f.population.Environment, Type: f.population.Type, Scope: upsert.Scope, Name: upsert.Name}) {
			found = append(found, f.kind+" "+upsert.Name+": the population does not hold the scope of the resource")
		}
	}
	for _, remove := range f.removes {
		if err := remove.Validate(); err != nil {
			found = append(found, f.kind+" "+remove.Name+": "+err.Error())
		}
		if !f.population.Covers(graphhistory.Ref{Environment: f.population.Environment, Type: f.population.Type, Scope: remove.Scope, Name: remove.Name}) {
			found = append(found, f.kind+" "+remove.Name+": the population does not hold the scope of the removal")
		}
	}
	return found
}

// ingestSink is a sink that records every frame, and answers errors it was told to.
type ingestSink struct {
	mu             sync.Mutex
	frames         []ingestFrame
	ensured        []graphhistory.EnvironmentSpec
	handler        func(graphhistory.Event)
	failing        map[string][]error
	broken         []string
	stamp          graphhistory.Instant
	levels         []graphhistory.Promptness
	caps           []graphhistory.CapRequest
	capped         map[graphhistory.Environment]int64
	capErr         error
	paceErr        error
	infoErr        error
	edgeAttributes bool

	actionRows   []graphhistory.ActionRun
	actionWrites int
	beforeAction func(context.Context, graphhistory.ActionRun) error

	// live is what the sink says the history holds as the live version of each resource it was given, and opened how many
	// versions it opened for it: the history opens one when the content it is given differs from the live version's, as
	// [graphhistory.Upsert] says.
	live   map[string]string
	opened map[string]int

	// ruleSets are the sets of rules that join keys that the ingest gave the history, in order.
	ruleSets [][]graphhistory.KeyLinkRule
	// holdRules, when set, keeps a set of rules from being taken until it is closed, and refuseRules refuses each set.
	holdRules   chan struct{}
	refuseRules error

	// during runs inside the call that gives a frame, before the sink answers it, with no lock held.
	during func(ingestFrame)
}

func newIngestSink() *ingestSink {
	return &ingestSink{failing: make(map[string][]error), live: make(map[string]string), opened: make(map[string]int), edgeAttributes: true}
}

func (s *ingestSink) record(frame ingestFrame) error {
	s.mu.Lock()
	during := s.during
	s.mu.Unlock()
	if during != nil {
		during(frame)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, frame)
	s.broken = append(s.broken, frame.breaks()...)
	if queue := s.failing[frame.kind]; len(queue) > 0 {
		s.failing[frame.kind] = queue[1:]
		return queue[0]
	}
	for _, upsert := range frame.upserts {
		key := frame.population.Type + "/" + upsert.Scope + "/" + upsert.Name
		if content := ingestContent(upsert); s.live[key] != content {
			s.live[key] = content
			s.opened[key]++
		}
	}
	for _, remove := range frame.removes {
		delete(s.live, frame.population.Type+"/"+remove.Scope+"/"+remove.Name)
	}
	return nil
}

// ingestContent is what a version of a resource is made of, as the history holds it: the incarnation, the labels, the keys
// of the withheld labels and the attributes, which the history holds in a canonical form.
func ingestContent(upsert graphhistory.Upsert) string {
	var attributes any
	if len(upsert.Attributes) > 0 {
		_ = json.Unmarshal(upsert.Attributes, &attributes)
	}
	encoded, _ := json.Marshal([]any{upsert.Incarnation, upsert.Labels, slices.Sorted(slices.Values(upsert.WithheldLabels)), attributes})
	return string(encoded)
}

// versions is how many versions the history opened for an unscoped resource of a type.
func (s *ingestSink) versions(typ, name string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.opened[typ+"//"+name]
}

// emit tells the ingest what a sink tells it.
func (s *ingestSink) emit(event graphhistory.Event) {
	s.mu.Lock()
	handler := s.handler
	s.mu.Unlock()
	handler(event)
}

func (s *ingestSink) Info(context.Context) (graphhistory.Info, error) {
	return graphhistory.Info{Available: true, EdgeAttributes: s.edgeAttributes}, s.infoErr
}

// Find reads nothing: what a run of the host left in the host environment is not what the tests of the ingest are about.
func (s *ingestSink) Find(context.Context, graphhistory.FindQuery) (graphhistory.FindResult, error) {
	return graphhistory.FindResult{}, nil
}

// SetCap notes the cap the ingest gave an environment, and keeps it unless the test made the history refuse it (see refuseCaps).
func (s *ingestSink) SetCap(_ context.Context, request graphhistory.CapRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.caps = append(s.caps, request)
	if s.capErr != nil {
		return s.capErr
	}
	if s.capped == nil {
		s.capped = make(map[graphhistory.Environment]int64)
	}
	s.capped[request.Environment] = request.Bytes
	return nil
}

// refuseCaps makes the history answer err to every cap it is given, until it is told nil.
func (s *ingestSink) refuseCaps(err error) {
	s.mu.Lock()
	s.capErr = err
	s.mu.Unlock()
}

// capsGiven lists every cap the ingest gave the history, in the order it gave them, those the history refused included.
func (s *ingestSink) capsGiven() []graphhistory.CapRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]graphhistory.CapRequest(nil), s.caps...)
}

// capHeld is the cap the history holds for an environment: the last that it took, and zero when it took none.
func (s *ingestSink) capHeld(environment graphhistory.Environment) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.capped[environment]
}

// failNext makes the next frame of the kind answer err.
func (s *ingestSink) failNext(kind string, err error) {
	s.mu.Lock()
	s.failing[kind] = append(s.failing[kind], err)
	s.mu.Unlock()
}

func (s *ingestSink) all() []ingestFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ingestFrame(nil), s.frames...)
}

// violations lists what the frames and environments the sink was given did against the bounds of the history.
func (s *ingestSink) violations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.broken...)
}

// of returns the frames of a kind for a type, in order.
func (s *ingestSink) of(kind, typ string) []ingestFrame {
	var found []ingestFrame
	for _, frame := range s.all() {
		if frame.kind == kind && frame.population.Type == typ {
			found = append(found, frame)
		}
	}
	return found
}

func (s *ingestSink) EnsureEnvironment(_ context.Context, spec graphhistory.EnvironmentSpec) (graphhistory.Environment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensured = append(s.ensured, spec)
	if err := spec.Validate(); err != nil {
		s.broken = append(s.broken, "environment: "+err.Error())
	}
	return "env-1", nil
}

func (s *ingestSink) SetKeyLinkRules(_ context.Context, rules []graphhistory.KeyLinkRule) error {
	if err := graphhistory.ValidateKeyLinkRules(rules); err != nil {
		s.mu.Lock()
		s.broken = append(s.broken, "rules: "+err.Error())
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	hold, refuse := s.holdRules, s.refuseRules
	s.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if refuse != nil {
		return refuse
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ruleSets = append(s.ruleSets, slices.Clone(rules))
	return nil
}

// ruleCalls lists the sets of rules that the ingest gave the history, in order.
func (s *ingestSink) ruleCalls() [][]graphhistory.KeyLinkRule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.ruleSets)
}

func (s *ingestSink) RecordActionRun(ctx context.Context, run graphhistory.ActionRun) error {
	s.mu.Lock()
	s.actionWrites++
	before := s.beforeAction
	s.mu.Unlock()
	if before != nil {
		if err := before(ctx, run); err != nil {
			return err
		}
	}
	// The sink stamps the run with the instant it commits it, and keeps it within the bounds of the history with the stamp: the longest an instant can be, which is the most
	// bytes it adds. A run that is within the bounds without the stamp and over them with it is refused, as the sink refuses it.
	stamped := run
	stamped.Recorded = "9223372036854775807"
	if err := stamped.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.actionRows = append(s.actionRows, run)
	return nil
}

func (s *ingestSink) actions() ([]graphhistory.ActionRun, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.actionRows), s.actionWrites
}

func (s *ingestSink) BeginSnapshot(population graphhistory.Population) error {
	return s.record(ingestFrame{kind: "begin", population: population})
}

func (s *ingestSink) SnapshotPart(population graphhistory.Population, upserts []graphhistory.Upsert) error {
	return s.record(ingestFrame{kind: "part", population: population, upserts: upserts})
}

func (s *ingestSink) EndSnapshot(population graphhistory.Population, complete bool) error {
	return s.record(ingestFrame{kind: "end", population: population, complete: complete})
}

func (s *ingestSink) Update(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	return s.record(ingestFrame{kind: "update", population: population, upserts: upserts, removes: removes})
}

func (s *ingestSink) Reset(population graphhistory.Population, reason graphhistory.ResetReason) error {
	return s.record(ingestFrame{kind: "reset", population: population, reason: reason})
}

func (s *ingestSink) Flush(context.Context) error  { return nil }
func (s *ingestSink) Resume(context.Context) error { return nil }
func (s *ingestSink) Close(context.Context) error  { return nil }

// Clock is what the test says the clock of the sink reads: nothing until it says, as a sink that cannot say.
func (s *ingestSink) Clock() graphhistory.Instant {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stamp
}

func (s *ingestSink) setClock(instant graphhistory.Instant) {
	s.mu.Lock()
	s.stamp = instant
	s.mu.Unlock()
}

func (s *ingestSink) SetEventHandler(handler func(graphhistory.Event)) {
	s.mu.Lock()
	s.handler = handler
	s.mu.Unlock()
}

// SetPromptness records the level the ingest gave the history, and answers the error the test set.
func (s *ingestSink) SetPromptness(level graphhistory.Promptness) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.levels = append(s.levels, level)
	return s.paceErr
}

// promptnesses lists the levels the history was given, in order.
func (s *ingestSink) promptnesses() []graphhistory.Promptness {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.levels)
}

// ingestSettings turns recording on and off for every connection, and for one connection when the test says so (see silence).
type ingestSettings struct {
	enabled  atomic.Bool
	inactive atomic.Bool
	level    atomic.Value
	maxSize  atomic.Int64
	silenced sync.Map
}

func (s *ingestSettings) Active() bool { return !s.inactive.Load() }
func (s *ingestSettings) Enabled(plugin, connection string) bool {
	_, silenced := s.silenced.Load(plugin + "/" + connection)
	return s.Active() && s.enabled.Load() && !silenced
}
func (s *ingestSettings) NeighbourhoodDepth() int { return 2 }
func (s *ingestSettings) RetentionDays() int      { return 30 }

// silence turns recording off for one connection, and on again, as the person's own choice for a connection does. The ingest decides again when it is told that the settings changed.
func (s *ingestSettings) silence(plugin, connection string, off bool) {
	if off {
		s.silenced.Store(plugin+"/"+connection, struct{}{})
		return
	}
	s.silenced.Delete(plugin + "/" + connection)
}

// MaxSizeBytes is the limit the test chose, a gibibyte until it chooses.
func (s *ingestSettings) MaxSizeBytes() int64 {
	if limit := s.maxSize.Load(); limit > 0 {
		return limit
	}
	return 1 << 30
}

func (s *ingestSettings) Recording() func(string, string) bool { return s.Enabled }

// Promptness is the level the test chose, live until it chooses.
func (s *ingestSettings) Promptness() graphhistory.Promptness {
	if level, chosen := s.level.Load().(graphhistory.Promptness); chosen {
		return level
	}
	return graphhistory.PromptnessLive
}

// ingestFakeClock is the time the ingest reads and waits on: a wait ends when the test says so, and the time is the one the test
// set, a day of a past year, until it moves it.
type ingestFakeClock struct {
	mu      sync.Mutex
	waiters []chan time.Time
	delays  []time.Duration
	moved   time.Duration
}

// Now is the time the test says it is.
func (c *ingestFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC).Add(c.moved)
}

// move sets the time forward.
func (c *ingestFakeClock) move(by time.Duration) {
	c.mu.Lock()
	c.moved += by
	c.mu.Unlock()
}

func (c *ingestFakeClock) After(delay time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	waiter := make(chan time.Time, 1)
	c.waiters = append(c.waiters, waiter)
	c.delays = append(c.delays, delay)
	return waiter
}

// fire ends every wait there is.
func (c *ingestFakeClock) fire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, waiter := range c.waiters {
		waiter <- time.Time{}
	}
	c.waiters = nil
}

func (c *ingestFakeClock) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

// ingestProvider is a provider that declares relationships and opens source sessions its test feeds.
type ingestProvider struct {
	*scriptedSourceProvider
	mu           sync.Mutex
	revision     string
	declarations map[string][]resourcev2.RelationshipDescriptor
	// facts and history are what the plugin declares of the details of each type: a type with no entry declares the fact
	// "phase" and no tracking for it, as a plugin built on an SDK that predates the declarations does.
	facts   map[string][]resourcev2.FactField
	history map[string]*resourcev2.HistoryPolicy
	// links are the relations the plugin declares for the derived links of each type: none for a type with no entry.
	links map[string][]string
	// connectionKeys are the keys the plugin declares for what its connections reach: none until a test sets some.
	connectionKeys []link.ConnectionKey
	// refuse, when set, is asked before a session is opened: an error it returns is what the plugin answers the host, as it
	// does for a credential that cannot read what a session lists.
	refuse func(resourcev2.SourceOpenRequest) error
	// keys are the keys the plugin declares for each type, keyKinds the kinds it adds, and polled the types it adds that have no source of updates and opt in to being recorded from their lists.
	keys     map[string][]link.KeyField
	keyKinds []link.KindSpec
	polled   []string
}

func (p *ingestProvider) OpenSourceStream(ctx context.Context, request resourcev2.SourceOpenRequest) (resourcev2.SourceStream, error) {
	p.mu.Lock()
	refuse := p.refuse
	p.mu.Unlock()
	if refuse != nil {
		if err := refuse(request); err != nil {
			return nil, err
		}
	}
	return p.scriptedSourceProvider.OpenSourceStream(ctx, request)
}

// refusing makes the plugin refuse every session the function says it refuses.
func (p *ingestProvider) refusing(refuse func(resourcev2.SourceOpenRequest) error) {
	p.mu.Lock()
	p.refuse = refuse
	p.mu.Unlock()
}

func (p *ingestProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeatureConnections, resourcev2.FeatureSourceSessions, resourcev2.FeatureRelationships}}, nil
}

// declareKeys sets what the plugin declares of keys: the keys of each type, the kinds it adds and the keys of its connections. The catalog is another revision, so that a connection that is connected
// plans again.
func (p *ingestProvider) declareKeys(revision string, keys map[string][]link.KeyField, kinds []link.KindSpec, connection []link.ConnectionKey) {
	p.mu.Lock()
	p.revision, p.keys, p.keyKinds, p.connectionKeys = revision, keys, kinds, connection
	p.mu.Unlock()
}

func (p *ingestProvider) set(revision string, declarations map[string][]resourcev2.RelationshipDescriptor) {
	p.mu.Lock()
	p.revision, p.declarations = revision, declarations
	p.mu.Unlock()
}

// declare sets what the plugin declares of the details of a type: its facts, and its history policy or none.
func (p *ingestProvider) declare(typ string, facts []resourcev2.FactField, history *resourcev2.HistoryPolicy) {
	p.mu.Lock()
	p.facts[typ], p.history[typ] = facts, history
	p.mu.Unlock()
}

// declareLinks sets the relations the plugin declares for the derived links of a type.
func (p *ingestProvider) declareLinks(typ string, relations ...string) {
	p.mu.Lock()
	p.links[typ] = relations
	p.mu.Unlock()
}

// ingestRig is an ingest over a controller whose plugin lists pods and nodes: a pod runs on a node.
type ingestRig struct {
	ctrl     *controller
	provider *ingestProvider
	sink     *ingestSink
	settings *ingestSettings
	clock    *ingestFakeClock
	ingest   *GraphIngest
	opens    map[string]scriptedSourceOpen
	// logs is what the ingest logged.
	logs *logtest.RecordingSink
}

func newIngestRig(t testing.TB, scope resourcev2.QueryScope, dimensions ...string) *ingestRig {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	// What the ingest does when a session is released and read again is the subject here, not what is kept idle: a released session is gone.
	ctrl.sources.maxIdle = 0
	rig := &ingestRig{ctrl: ctrl, sink: newIngestSink(), settings: &ingestSettings{}, clock: &ingestFakeClock{}, opens: make(map[string]scriptedSourceOpen)}
	base := &mockProvider{}
	base.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		rig.provider.mu.Lock()
		defer rig.provider.mu.Unlock()
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Revision = rig.provider.revision
		catalog.ConnectionKeys = rig.provider.connectionKeys
		pods, nodes := catalog.Types[0], catalog.Types[0]
		nodes.Type, nodes.DisplayName = "nodes", "nodes"
		for _, descriptor := range []*resourcev2.ResourceType{&pods, &nodes} {
			descriptor.DefaultRepresentation = "native"
			descriptor.Environment = ingestTestEnvironment("uid-1")
			descriptor.Facts, descriptor.History = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: ""}}, nil
			if facts, declared := rig.provider.facts[descriptor.Type]; declared {
				descriptor.Facts, descriptor.History = facts, rig.provider.history[descriptor.Type]
			}
			descriptor.Links = rig.provider.links[descriptor.Type]
			descriptor.Capabilities = append(slicesClone(descriptor.Capabilities), resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
		}
		pods.IdentityDimensions, pods.QueryDimensions = ingestDimensions(dimensions), ingestDimensions(dimensions)
		for i := range pods.Capabilities {
			pods.Capabilities[i].Scope = resourcev2.QueryScope{}
			for _, name := range dimensions {
				pods.Capabilities[i].Scope = append(pods.Capabilities[i].Scope, resourcev2.ScopeConstraint{Dimension: name, Match: resourcev2.ScopeAny, Values: nil})
			}
		}
		pods.Capabilities[len(pods.Capabilities)-1].Scope = scope
		pods.Keys, nodes.Keys = rig.provider.keys["pods"], rig.provider.keys["nodes"]
		catalog.Types = []resourcev2.ResourceType{pods, nodes}
		for _, typ := range rig.provider.polled {
			// A polled type has no source of updates: its capabilities are the canonical ones, which list it, and it opts in to being recorded from its lists.
			listed := canonicalTestCatalog("p1", typ).Types[0]
			listed.DefaultRepresentation, listed.Environment = "native", ingestTestEnvironment("uid-1")
			listed.Facts = []resourcev2.FactField{{Name: "phase", Kind: resourcev2.FactKindString, Description: ""}}
			listed.History, listed.Keys = &resourcev2.HistoryPolicy{RecordListings: true}, rig.provider.keys[typ]
			if declared, found := rig.provider.history[typ]; found {
				listed.History = declared
			}
			catalog.Types = append(catalog.Types, listed)
		}
		catalog.KeyKinds = rig.provider.keyKinds
		return catalog, nil
	})
	base.GetRelationshipsFunc = func(_ context.Context, _ resourcev2.AccessRoute, resourceType string) ([]resourcev2.RelationshipDescriptor, error) {
		rig.provider.mu.Lock()
		defer rig.provider.mu.Unlock()
		return rig.provider.declarations[resourceType], nil
	}
	rig.provider = &ingestProvider{
		scriptedSourceProvider: &scriptedSourceProvider{mockProvider: base, opens: make(chan scriptedSourceOpen, 16)}, mu: sync.Mutex{}, revision: "", declarations: nil,
		facts: make(map[string][]resourcev2.FactField), history: make(map[string]*resourcev2.HistoryPolicy), links: make(map[string][]string),
	}
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	registerMockPlugin(ctrl, "p1", rig.provider)
	// Derived facts are kept on members only while the host has its derived store.
	engine := derived.NewEngine(derived.Options{})
	engine.Start()
	ctrl.SetDerived(engine)
	t.Cleanup(func() {
		ctrl.visualDemand.stop()
		engine.Stop()
	})
	rig.settings.enabled.Store(true)
	var logger logging.Logger
	rig.logs, logger = recordingLogger()
	rig.ingest = newGraphIngest(ctrl, rig.sink, rig.settings, logger, rig.clock)
	ctrl.graphIngest.Store(rig.ingest)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, rig.ingest.Shutdown(ctx))
		assert.Empty(t, rig.sink.violations(), "every frame the ingest sent is within the bounds of the history")
	})
	return rig
}

func slicesClone[T any](values []T) []T { return append([]T(nil), values...) }

func ingestDimensions(names []string) []resourcev2.Dimension {
	dimensions := make([]resourcev2.Dimension, 0, len(names))
	for _, name := range names {
		dimensions = append(dimensions, resourcev2.Dimension{Name: name, AllowEmpty: false})
	}
	return dimensions
}

// open waits for the session of a type to be opened, and returns it.
func (r *ingestRig) open(t testing.TB, typ string) scriptedSourceOpen {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		if open, found := r.opens[typ]; found {
			delete(r.opens, typ)
			return open
		}
		select {
		case open := <-r.provider.opens:
			r.opens[open.request.Target.Type] = open
		case <-deadline:
			t.Fatalf("no session of %q was opened", typ)
		}
	}
}

// snapshot sends the listing of a type, exhaustive or not, with the records it names.
func ingestSnapshot(open scriptedSourceOpen, enumeration string, observations ...resourcev2.SourceObservation) {
	sourceSend(open.stream, resourcev2.SourceFrame{Begin: &resourcev2.SourceBegin{Mode: open.request.Mode}})
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	sourceSend(open.stream, sourceBoundary(enumeration))
}

// ingestObservation is a record of a type with a body, an incarnation and labels, whose phase is running.
func ingestObservation(open scriptedSourceOpen, id, incarnation string, body map[string]resourcev2.Value, labels map[string]string) resourcev2.SourceObservation {
	return ingestObservationFacts(open, id, incarnation, body, labels, map[string]resourcev2.FactValue{"phase": resourcev2.StringFact("Running")})
}

// ingestObservationFacts is a record of a type with a body, an incarnation, labels and the derived facts a test names.
func ingestObservationFacts(open scriptedSourceOpen, id, incarnation string, body map[string]resourcev2.Value, labels map[string]string, facts map[string]resourcev2.FactValue) resourcev2.SourceObservation {
	record := sourceTestRecord(open.request.Target, id, incarnation)
	record.Body = resourcev2.Value{Kind: "map", Map: body}
	return resourcev2.SourceObservation{
		Record: resourcev2.CompactSourceRecord(record), Metadata: &resourcev2.ResourceMetadata{Labels: labels},
		Derived: &resourcev2.DerivedFacts{Facts: facts},
	}
}

func ingestNodeName(name string) map[string]resourcev2.Value {
	return map[string]resourcev2.Value{"spec": {Kind: "map", Map: map[string]resourcev2.Value{"nodeName": {Kind: "string", String: name}}}}
}

// waitFrames waits until the sink holds a frame the condition accepts.
func (r *ingestRig) waitFrames(t *testing.T, what string, condition func(sink *ingestSink) bool) {
	t.Helper()
	require.Eventually(t, func() bool { return condition(r.sink) }, 10*time.Second, time.Millisecond, what)
}

func ingestBaselineOfBoth(t *testing.T, rig *ingestRig) (scriptedSourceOpen, scriptedSourceOpen) {
	t.Helper()
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "uid-1", ingestNodeName("node-1"), map[string]string{"app": "web"}))
	// The sink sees end before the source publishes its observation.
	_, _, sources := rig.ingest.connection("p1", "conn-1").decided()
	rig.waitFrames(t, "both types following", func(_ *ingestSink) bool {
		return sources["nodes"].following() && sources["pods"].following()
	})
	return nodes, pods
}

func TestIngestListsATypeThenFollowsItsChanges(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})

	_, pods := ingestBaselineOfBoth(t, rig)

	require.Len(t, rig.sink.ensured, 1, "the environment is named once for the connection, by the fingerprints its types declare")
	assert.Equal(t, []graphhistory.Fingerprint{{Scheme: "p1:cluster", Value: "uid-1", Strong: true, Exclusive: false}}, rig.sink.ensured[0].Fingerprints)
	population := graphhistory.Population{Environment: "env-1", Type: "pods", Scope: ""}
	require.Len(t, rig.sink.of("begin", "pods"), 1)
	assert.Equal(t, population, rig.sink.of("begin", "pods")[0].population)
	assert.True(t, rig.sink.of("end", "pods")[0].complete, "an exhaustive listing of every scope is complete")
	part := rig.sink.of("part", "pods")
	require.Len(t, part, 1)
	require.Len(t, part[0].upserts, 1)
	pod := part[0].upserts[0]
	assert.Equal(t, "pod-1", pod.Name)
	assert.Equal(t, "uid-1", pod.Incarnation)
	assert.Equal(t, map[string]string{"app": "web"}, pod.Labels)
	assert.JSONEq(t, `{"phase":"Running"}`, string(pod.Attributes))
	require.Len(t, pod.Edges, 1)
	assert.Equal(t, graphhistory.Edge{
		Relationship: "runs_on", Sense: graphhistory.SenseForward, Label: "label of runs_on", Origin: pod.EdgeOrigins[0],
		Target: graphhistory.Ref{Environment: "env-1", Type: "nodes", Scope: "", Name: "node-1"},
	}, pod.Edges[0])

	// A change of the session reaches the history as an update, and a removal names the incarnation that was recorded.
	second := ingestObservation(pods, "pod-2", "uid-2", ingestNodeName("node-1"), nil)
	gone := sourceTestRecord(pods.request.Target, "pod-1", "").Reference
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{
		{Kind: resourcev2.SourceChangeUpsert, Observation: &second},
		{Kind: resourcev2.SourceChangeRemove, Reference: &gone},
	}}})
	rig.waitFrames(t, "the update", func(sink *ingestSink) bool { return len(sink.of("update", "pods")) == 1 })
	update := rig.sink.of("update", "pods")[0]
	require.Len(t, update.upserts, 1)
	assert.Equal(t, "pod-2", update.upserts[0].Name)
	assert.Equal(t, []graphhistory.Remove{{Scope: "", Name: "pod-1", Incarnation: "uid-1", EventTime: ""}}, update.removes)
}

func TestIngestNeverCompletesAListingThatWasNotExhaustive(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")

	ingestSnapshot(nodes, resourcev2.EnumerationPartial, ingestObservation(nodes, "node-1", "", map[string]resourcev2.Value{}, nil))
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.waitFrames(t, "both types listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "nodes")) == 1 && len(sink.of("end", "pods")) == 1
	})

	assert.False(t, rig.sink.of("end", "nodes")[0].complete, "a listing that was partial closes nothing")
	assert.True(t, rig.sink.of("end", "pods")[0].complete)
}

func TestIngestWritesEachScopeOfAFiniteListAsItsOwnPopulation(t *testing.T) {
	names := []string{"a", "b"}
	rig := newIngestRig(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &names}}, "namespace")
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	namespaced := ingestObservation(pods, "pod-1", "", ingestNodeName("node-1"), nil)
	namespaced.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "a"}}

	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, namespaced)
	rig.waitFrames(t, "both scopes listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

	begins := rig.sink.of("begin", "pods")
	require.Len(t, begins, 2)
	assert.Equal(t, "namespace=a", begins[0].population.Scope)
	assert.Equal(t, "namespace=b", begins[1].population.Scope, "a scope of the list with no resource is a complete listing of nothing")
	for _, end := range rig.sink.of("end", "pods") {
		assert.True(t, end.complete)
	}
	part := rig.sink.of("part", "pods")
	require.Len(t, part, 1)
	assert.Equal(t, "namespace=a", part[0].population.Scope)
	assert.Equal(t, "namespace=a", part[0].upserts[0].Scope, "every resource names its own scope")
}

// A scope that the members of a listing name first is written by that listing and is in none the source held before: a request of the history for it lists the type again.
func TestIngestListsAgainAScopeTheHistoryRefusesWhileItIsFirstWritten(t *testing.T) {
	names := []string{"a", "b"}
	rig := newIngestRig(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &names}, {Dimension: "zone", Match: resourcev2.ScopeAny}}, "namespace", "zone")
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	podIn := func(namespace, name string) resourcev2.SourceObservation {
		observation := ingestObservation(pods, name, "", ingestNodeName("node-1"), nil)
		observation.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: namespace}, {Dimension: "zone", Value: "z"}}
		return observation
	}
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, podIn("a", "pod-a"))
	require.Eventually(t, func() bool {
		held := rig.ingest.connection("p1", "conn-1")
		_, _, sources := held.decided()
		return sources["pods"] != nil && sources["pods"].following()
	}, 10*time.Second, time.Millisecond, "the first listing is observed")
	inB := graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "b"}, {Dimension: "zone", Value: "z"}})
	ends := func(sink *ingestSink) int {
		count := 0
		for _, frame := range sink.of("end", "pods") {
			if frame.population.Scope == inB {
				count++
			}
		}
		return count
	}

	var once sync.Once
	rig.sink.mu.Lock()
	rig.sink.during = func(frame ingestFrame) {
		if frame.kind == "end" && frame.population.Scope == inB {
			once.Do(func() {
				rig.sink.emit(graphhistory.Event{Kind: graphhistory.EventRelist, Population: frame.population, Relist: graphhistory.RelistStale, Err: nil})
			})
		}
	}
	rig.sink.mu.Unlock()
	added := podIn("b", "pod-b")
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &added}}}})

	rig.waitFrames(t, "the new scope is listed again", func(sink *ingestSink) bool { return ends(sink) >= 2 })
}

func TestIngestHoldsNoInterestWhileRecordingIsOffAndFollowsTheSetting(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	rig.settings.enabled.Store(false)

	rig.ingest.connectionReady("p1", "conn-1")

	select {
	case open := <-rig.provider.opens:
		t.Fatalf("a session of %q was opened while recording is off", open.request.Target.Type)
	case <-time.After(100 * time.Millisecond):
	}
	assert.Empty(t, rig.sink.all(), "nothing is written, and no environment is named")

	rig.settings.enabled.Store(true)
	rig.ingest.SettingsChanged()
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.waitFrames(t, "listed", func(sink *ingestSink) bool {
		return len(sink.of("end", "pods")) == 1 && len(sink.of("end", "nodes")) == 1
	})

	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()
	rig.waitFrames(t, "both types reset", func(sink *ingestSink) bool {
		return len(sink.of("reset", "pods")) == 1 && len(sink.of("reset", "nodes")) == 1
	})
	assert.Equal(t, graphhistory.ResetStopped, rig.sink.of("reset", "pods")[0].reason)
	select {
	case <-pods.stream.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the session was not released when recording was turned off")
	}
}

// slowPlugin keeps a decision waiting: while hold is set, what asks the plugin for the relationships of a type waits for answer.
type slowPlugin struct {
	hold   atomic.Bool
	asked  chan struct{}
	answer func()
}

// slowsDown makes the plugin of the rig one that can be kept waiting. It is called before a connection is ready.
func (r *ingestRig) slowsDown(t *testing.T) *slowPlugin {
	t.Helper()
	answered := make(chan struct{})
	slow := &slowPlugin{asked: make(chan struct{}, 1), answer: sync.OnceFunc(func() { close(answered) })}
	t.Cleanup(slow.answer)
	relationships := r.provider.GetRelationshipsFunc
	r.provider.GetRelationshipsFunc = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]resourcev2.RelationshipDescriptor, error) {
		if slow.hold.Load() {
			select {
			case slow.asked <- struct{}{}:
			default:
			}
			<-answered
		}
		return relationships(ctx, route, typ)
	}
	return slow
}

// waiting returns when a decision waits for the plugin.
func (s *slowPlugin) waiting(t *testing.T) {
	t.Helper()
	select {
	case <-s.asked:
	case <-time.After(10 * time.Second):
		t.Fatal("no decision asked the plugin")
	}
}

// A decision waits for the plugin for as long as the plugin takes. Leaving the connection out does not wait for it.
func TestTurningRecordingOffEndsTheSourcesWhileADecisionWaitsForThePlugin(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	plugin := rig.slowsDown(t)
	ingestBaselineOfBoth(t, rig)
	plugin.hold.Store(true)
	rig.ingest.decideAgain()
	plugin.waiting(t)

	rig.settings.silence("p1", "conn-1", true)
	rig.ingest.SettingsChanged()

	// A source that has reset what it wrote has ended: it writes nothing more.
	rig.waitFrames(t, "both types reset while the plugin has not answered", func(sink *ingestSink) bool {
		return len(sink.of("reset", "pods")) == 1 && len(sink.of("reset", "nodes")) == 1
	})
	assert.Equal(t, graphhistory.ResetStopped, rig.sink.of("reset", "pods")[0].reason)
}

// ingestEnded returns when every one of the sources has ended.
func ingestEnded(t *testing.T, sources []*ingestSource) {
	t.Helper()
	for _, source := range sources {
		select {
		case <-source.done:
		case <-time.After(10 * time.Second):
			t.Fatal("a source did not end")
		}
	}
}

// The sources that the switch ended are not ones the plugin refused: on again, their types start, and wait for the plugin as before.
func TestRecordingTurnedOffAndOnWhileADecisionWaitsSaysStartingAndNotStopped(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	plugin := rig.slowsDown(t)
	ingestBaselineOfBoth(t, rig)
	plugin.hold.Store(true)
	rig.ingest.decideAgain()
	plugin.waiting(t)
	ended := rig.ingest.connection("p1", "conn-1").running()
	require.Len(t, ended, 2)
	rig.settings.enabled.Store(false)
	rig.ingest.SettingsChanged()
	ingestEnded(t, ended)

	rig.settings.enabled.Store(true)
	rig.ingest.SettingsChanged()

	recording := rig.ingest.recording("p1", "conn-1")
	require.NotEmpty(t, recording.Types)
	for _, recorded := range recording.Types {
		assert.Equal(t, GraphHistoryTypeStarting, recorded.State, recorded.Type)
	}
}

// frameGate keeps the first frame of the pods of one kind, "begin" or "update", until the test lets it through.
type frameGate struct {
	*ingestSink
	kind    string
	once    sync.Once
	entered chan struct{}
	release chan struct{}
}

func (s *frameGate) wait(kind string, population graphhistory.Population) {
	if kind == s.kind && population.Type == "pods" {
		s.once.Do(func() {
			close(s.entered)
			<-s.release
		})
	}
}

func (s *frameGate) BeginSnapshot(population graphhistory.Population) error {
	s.wait("begin", population)
	return s.ingestSink.BeginSnapshot(population)
}

func (s *frameGate) Update(population graphhistory.Population, upserts []graphhistory.Upsert, removes []graphhistory.Remove) error {
	s.wait("update", population)
	return s.ingestSink.Update(population, upserts, removes)
}

// A type written scope by scope takes a frame and more for each. Only the one that is being written when the recording is turned off follows.
func TestNoFrameButTheOneUnderWayFollowsTheRecordingTurnedOff(t *testing.T) {
	for kind, during := range map[string]string{"begin": "a listing", "update": "the changes of a pass"} {
		t.Run(during, func(t *testing.T) {
			names := []string{"a", "b", "c"}
			rig := newIngestRig(t, resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &names}}, "namespace")
			sink := &frameGate{ingestSink: rig.sink, kind: kind, once: sync.Once{}, entered: make(chan struct{}), release: make(chan struct{})}
			release := sync.OnceFunc(func() { close(sink.release) })
			t.Cleanup(release)
			rig.ingest = newGraphIngest(rig.ctrl, sink, rig.settings, logging.NewNop(), rig.clock)
			rig.ctrl.graphIngest.Store(rig.ingest)
			rig.ingest.connectionReady("p1", "conn-1")
			nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
			inEach := make([]resourcev2.SourceObservation, 0, len(names))
			for _, name := range names {
				pod := ingestObservation(pods, "pod-"+name, "", ingestNodeName("node-1"), nil)
				pod.Record.Reference.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "namespace", Value: name}}
				inEach = append(inEach, pod)
			}
			ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
			ingestSnapshot(pods, resourcev2.EnumerationExhausted, inEach...)
			if kind == "update" {
				rig.waitFrames(t, "listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == len(names) })
				for i := range inEach {
					inEach[i].Metadata = &resourcev2.ResourceMetadata{Labels: map[string]string{"changed": "yes"}}
				}
				ingestChanged(pods, inEach...)
			}
			select {
			case <-sink.entered:
			case <-time.After(10 * time.Second):
				t.Fatal("no frame of the pods was written")
			}
			before := len(rig.sink.all())
			sources := rig.ingest.connection("p1", "conn-1").running()

			rig.settings.enabled.Store(false)
			rig.ingest.SettingsChanged()
			release()

			ingestEnded(t, sources)
			followed := slices.DeleteFunc(rig.sink.all()[before:], func(frame ingestFrame) bool { return frame.population.Type != "pods" || frame.kind == "reset" })
			require.Len(t, followed, 1)
			assert.Equal(t, kind, followed[0].kind)
		})
	}
}

func TestIngestResetsWhatItWroteWhenTheConnectionStopsOrTheHostShutsDown(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	ingestBaselineOfBoth(t, rig)

	rig.ingest.connectionStopped("p1", "conn-1")
	rig.waitFrames(t, "reset", func(sink *ingestSink) bool {
		return len(sink.of("reset", "pods")) == 1 && len(sink.of("reset", "nodes")) == 1
	})
	assert.Equal(t, graphhistory.ResetStopped, rig.sink.of("reset", "pods")[0].reason, "the connection stopped on purpose")

	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted)
	rig.waitFrames(t, "listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, rig.ingest.Shutdown(ctx))
	assert.Len(t, rig.sink.of("reset", "pods"), 2, "the host shutting down resets every unit that is written")
	assert.Equal(t, graphhistory.ResetStopped, rig.sink.of("reset", "pods")[1].reason)
}

func TestIngestListsAgainAfterTheHistoryAsksAndTheWaitIsOver(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	_, pods := ingestBaselineOfBoth(t, rig)
	rig.sink.failNext("update", graphhistory.ErrRelist)

	next := ingestObservation(pods, "pod-2", "", ingestNodeName("node-1"), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})

	rig.waitFrames(t, "the reset the refusal asked for", func(sink *ingestSink) bool { return len(sink.of("reset", "pods")) == 1 })
	assert.Equal(t, graphhistory.ResetOverflow, rig.sink.of("reset", "pods")[0].reason)
	require.Eventually(t, func() bool { return rig.clock.waiting() > 0 }, 10*time.Second, time.Millisecond, "the source waits before it lists again")
	assert.Len(t, rig.sink.of("begin", "pods"), 1, "nothing is listed again until the wait is over")
	rig.clock.fire()
	rig.waitFrames(t, "the listing again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })
	part := rig.sink.of("part", "pods")
	require.Len(t, part, 2)
	assert.Len(t, part[1].upserts, 2, "the listing again names what the session holds now")
}

func TestIngestListsAgainWhenTheSessionCannotNameTheChanges(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	_, pods := ingestBaselineOfBoth(t, rig)
	// The interest was last acknowledged at another place than the one the source remembers: the session cannot say what changed.
	ingestLosePlace(t, rig, "pods")

	next := ingestObservation(pods, "pod-2", "", ingestNodeName("node-1"), nil)
	sourceSend(pods.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &next}}}})

	rig.waitFrames(t, "a new listing", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })
	assert.Equal(t, graphhistory.ResetOverflow, rig.sink.of("reset", "pods")[0].reason, "the source lost its place, and the history is told")
	assert.Empty(t, rig.sink.of("update", "pods"), "the changes are not guessed at: the type is listed whole")
}

func TestIngestClosesTheEdgesOfADeclarationThatWasDropped(t *testing.T) {
	rig := newIngestRig(t, resourcev2.QueryScope{})
	configs := ingestDeclared(resourcev2.RelUses, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.config"))
	rig.provider.set("r1", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName")), configs},
	})
	rig.ingest.connectionReady("p1", "conn-1")
	nodes, pods := rig.open(t, "nodes"), rig.open(t, "pods")
	ingestSnapshot(nodes, resourcev2.EnumerationExhausted)
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", ingestNodeName("node-1"), nil))
	rig.waitFrames(t, "listed", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 1 })
	first := rig.sink.of("part", "pods")[0].upserts[0]
	require.Len(t, first.EdgeOrigins, 2)

	// The plugin stops declaring "uses": the origin goes, and the edges of exactly that origin close.
	rig.provider.set("r2", map[string][]resourcev2.RelationshipDescriptor{
		"pods": {ingestDeclared(resourcev2.RelRunsOn, "nodes", resourcev2.EdgeOutgoing, ingestFieldPath("spec.nodeName"))},
	})
	for _, held := range rig.ingest.held() {
		held.wake()
	}
	pods = rig.open(t, "pods")
	ingestSnapshot(pods, resourcev2.EnumerationExhausted, ingestObservation(pods, "pod-1", "", ingestNodeName("node-1"), nil))
	rig.waitFrames(t, "listed again", func(sink *ingestSink) bool { return len(sink.of("end", "pods")) == 2 })

	again := rig.sink.of("part", "pods")[1].upserts[0]
	assert.ElementsMatch(t, first.EdgeOrigins, again.EdgeOrigins, "the origin of the dropped declaration is still named, so that its edges close")
	require.Len(t, again.Edges, 1)
	assert.Equal(t, "runs_on", again.Edges[0].Relationship)
	assert.Equal(t, graphhistory.ResetBindingChanged, rig.sink.of("reset", "pods")[0].reason, "the plan changed under the source")
}
