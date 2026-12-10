package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/registry"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	visualPodType     = "native::Pod"
	visualOwnerType   = "native::Deployment"
	visualReleaseType = "native::Release"
)

// visualCatalog declares a "tier" fact and controller links on the fixture's
// pods, a type that controls them and a release type, each readable as a source.
func visualCatalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog := canonicalTestCatalog("p1", visualPodType)
	pod := catalog.Types[0]
	pod.DefaultRepresentation = pod.Representations[0].ID
	pod.Capabilities = append(pod.Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
	owner, release := pod, pod
	pod.Facts = []resourcev2.FactField{{Name: "tier", Kind: resourcev2.FactKindString}}
	pod.Links = []string{resourcev2.LinkRelationController}
	owner.Type, owner.DisplayName = visualOwnerType, visualOwnerType
	release.Type, release.DisplayName = visualReleaseType, visualReleaseType
	release.Links = []string{resourcev2.LinkRelationMember}
	catalog.Types = []resourcev2.ResourceType{pod, owner, release}
	return catalog, nil
}

// visualLog records the derived store's binding changes.
type visualLog struct {
	mu      sync.Mutex
	changes []derived.Change
}

func (l *visualLog) Changed(change derived.Change) {
	l.mu.Lock()
	l.changes = append(l.changes, change)
	l.mu.Unlock()
}

func (l *visualLog) cleared(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	count := 0
	for _, change := range l.changes {
		if change.Key == key && change.Style == nil {
			count++
		}
	}
	return count
}

func visualFixture(t *testing.T) (*controller, *recordingEmitter, *scriptedSourceProvider, ResolvedTarget, *derived.Engine, *visualLog) {
	t.Helper()
	return visualFixtureWith(t, visualCatalog)
}

func visualFixtureWith(t *testing.T, catalog func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error)) (
	*controller, *recordingEmitter, *scriptedSourceProvider, ResolvedTarget, *derived.Engine, *visualLog,
) {
	t.Helper()
	ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) { p.CatalogFunc = catalog })
	engine := derived.NewEngine(derived.Options{})
	log := &visualLog{}
	engine.SetSink(log)
	engine.Start()
	ctrl.SetDerived(engine)
	t.Cleanup(func() {
		ctrl.visualDemand.stop()
		engine.Stop()
	})
	rule := `{"id":"user/gold","target":{"provider":%q,"type":%q},"when":[{"field":"tier","op":"eq","value":"gold"}],"style":{"tone":"red","identity":"gold"}}`
	engine.ApplySettings(`{"version":2,"revision":1,"rules":[`+fmt.Sprintf(rule, target.Target.Provider, visualPodType)+`]}`, false)
	return ctrl, events, provider, target, engine, log
}

func tiered(target resourcev2.ReadTarget, id, tier string, extra map[string]resourcev2.FactValue, links ...resourcev2.DerivedLink) resourcev2.SourceObservation {
	facts := map[string]resourcev2.FactValue{"tier": resourcev2.StringFact(tier)}
	for name, value := range extra {
		facts[name] = value
	}
	record := sourceTestRecord(target, id, "")
	return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record), Derived: &resourcev2.DerivedFacts{Facts: facts, Links: links}}
}

func upsert(observation resourcev2.SourceObservation) resourcev2.SourceFrame {
	return resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeUpsert, Observation: &observation}}}}
}

func recordsByID(records []HostRecord) map[string]HostRecord {
	out := make(map[string]HostRecord, len(records))
	for _, record := range records {
		out[record.Record.Reference.Address.ID] = record
	}
	return out
}

// nextOpenOf is the next source the provider opens for typ; opens of other
// types (the visual demand's) are skipped.
func nextOpenOf(t *testing.T, provider *scriptedSourceProvider, typ string) scriptedSourceOpen {
	t.Helper()
	for {
		if open := sourceNextOpen(t, provider); open.request.Target.Type == typ {
			return open
		}
	}
}

func TestSourceRecordsCarryVisualsAndDropUndeclaredFacts(t *testing.T) {
	ctrl, events, provider, target, engine, log := visualFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	open := sourceNextOpen(t, provider)
	hostile := tiered(target.Target, "hostile", "gold", map[string]resourcev2.FactValue{"secret": resourcev2.StringFact("x")})
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "gold", "gold", nil), hostile,
	}}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	snapshot := waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshot" && len(e.Records) == 2 })
	records := recordsByID(snapshot.Records)
	gold := records["gold"]
	require.NotNil(t, gold.Visuals)
	require.NotNil(t, gold.Visuals.Self)
	require.Equal(t, derived.ToneRed, gold.Visuals.Self.Tone)
	require.Equal(t, "gold", gold.Visuals.Self.Identity)
	require.Nil(t, records["hostile"].Visuals, "facts the type does not declare are dropped, so no rule reads them")
	facts, ok := engine.Facts(records["hostile"].AddressKey)
	require.True(t, ok, "the member is kept without its facts")
	encoded, err := json.Marshal(facts.Facts)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "secret")
	require.NotContains(t, string(encoded), "tier")

	// A change that no longer matches clears the record's visuals; matching again restores them.
	sourceSend(open.stream, upsert(tiered(target.Target, "gold", "silver", nil)))
	change := waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
	require.Nil(t, change.Upserts[0].Visuals)
	sourceSend(open.stream, upsert(tiered(target.Target, "gold", "gold", nil)))
	change = waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
		return e.Kind == "changes" && len(e.Upserts) == 1 && e.Upserts[0].Visuals != nil
	})
	require.Equal(t, "gold", change.Upserts[0].Visuals.Self.Identity)

	// A refresh re-reads the source; a member the new snapshot keeps is never retracted in between.
	key := derived.ResourceKeyPrefix + gold.AddressKey
	before := log.cleared(key)
	require.NoError(t, ctrl.RefreshSourceView(testInvocationContext(), "p1", view.ViewID))
	again := nextOpenOf(t, provider, visualPodType)
	sourceSend(again.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{tiered(target.Target, "gold", "gold", nil)}}})
	sourceSend(again.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	refreshed := waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
		return e.Kind == "snapshot" && e.ViewGeneration != snapshot.ViewGeneration && len(e.Records) == 1
	})
	require.NotNil(t, refreshed.Records[0].Visuals)
	require.Equal(t, before, log.cleared(key), "the refresh retracted a member it kept")
	require.NoError(t, ctrl.CloseSourceView(testInvocationContext(), "p1", view.ViewID))
}

func TestSourceViewWithdrawsAddressSidecarsWithoutReplacingProducer(t *testing.T) {
	var demoted atomic.Bool
	catalog := func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		current, err := visualCatalog(ctx, request)
		current.Types = current.Types[:1] // No related visual-demand sources.
		if demoted.Load() {
			pod := &current.Types[0]
			pod.Representations = append(pod.Representations, resourcev2.Representation{ID: "other-format", Revision: "other-r1"})
			pod.DefaultRepresentation = "other-format"
			current.Revision = "presentation-only"
		}
		return current, err
	}
	ctrl, events, provider, resolved, engine, _ := visualFixtureWith(t, catalog)
	target := resolved.Target
	ctx := testInvocationContext()
	openView := func() HostSourceViewOpened {
		view := sourceTestOpen(t, ctrl, resolved)
		t.Cleanup(func() { require.NoError(t, ctrl.CloseSourceView(ctx, "p1", view.ViewID)) })
		return view
	}
	snapshot := func(view HostSourceViewOpened) HostRecord {
		record := waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
			return e.Kind == "snapshot" && len(e.Records) == 1
		}).Records[0]
		waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
			return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
		})
		return record
	}
	first := openView()
	producer := sourceNextOpen(t, provider)
	sourceSend(producer.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{
		Observations: []resourcev2.SourceObservation{tiered(target, "pod", "gold", nil)},
	}})
	sourceSend(producer.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	ordinary := snapshot(first)
	require.NotNil(t, ordinary.Visuals)

	demoted.Store(true)
	second := openView()
	require.Nil(t, snapshot(second).Visuals)
	_, held := engine.Facts(ordinary.AddressKey)
	require.False(t, held, "a demoted producer cannot contribute held facts")
	states, err := ctrl.GetSourceStates(ctx, "p1", target.Route)
	require.NoError(t, err)
	require.Empty(t, states.Types, "the demoted producer no longer participates in connection status")
	withdrawn := events.EventsWithKey(EventSourceState)
	require.NotEmpty(t, withdrawn)
	state, ok := withdrawn[len(withdrawn)-1].Data[0].(HostSourceStateEvent)
	require.True(t, ok)
	require.Equal(t, sourceStateClosed, state.Status.State)
	require.Equal(t, sourceCountUnknown, state.Status.Count.Kind)

	demoted.Store(false)
	third := openView()
	require.Nil(t, snapshot(third).Visuals, "a running isolated producer cannot become a public sidecar lane")
	sourceSend(producer.stream, upsert(tiered(target, "later", "gold", nil)))
	for _, view := range []HostSourceViewOpened{first, second, third} {
		update := waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool {
			return e.Kind == "changes" && len(e.Upserts) == 1
		})
		require.Equal(t, "later", update.Upserts[0].Record.Reference.Address.ID)
		require.Nil(t, update.Upserts[0].Visuals)
	}
	require.Len(t, events.EventsWithKey(EventSourceState), len(withdrawn))
	require.Empty(t, provider.opens, "presentation changes must never open a second producer")
}

func controllerLink(target resourcev2.ReadTarget, id, uid string) resourcev2.DerivedLink {
	return resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: uid, Target: resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: visualOwnerType, ID: id, Scope: []resourcev2.ScopeEntry{}},
	}}
}

// soleRecord matches a snapshot event that lists only the member id.
func soleRecord(id string) func(HostSourceViewEvent) bool {
	return func(e HostSourceViewEvent) bool {
		return e.Kind == "snapshot" && len(e.Records) == 1 && e.Records[0].Record.Reference.Address.ID == id
	}
}

// An incomplete snapshot does not say that a member it did not see is gone: the
// session stops holding it, as its views stop listing it, without retracting
// its visuals. Links are counted once whatever table the replacement keeps, so
// a controller type is released with the last link that names it. A complete
// snapshot retracts what it no longer has.
func TestVisualIncompleteSnapshotStopsHoldingUnseenMembers(t *testing.T) {
	ctrl, events, provider, target, engine, log := visualFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	pods := nextOpenOf(t, provider, visualPodType)
	sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil, controllerLink(target.Target, "web", "d1")),
		tiered(target.Target, "db-1", "gold", nil, controllerLink(target.Target, "db", "d2")),
	}}})
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	first := recordsByID(waitSourceView(t, events, view.Topic, func(e HostSourceViewEvent) bool { return e.Kind == "snapshot" && len(e.Records) == 2 }).Records)
	web, db := first["web-1"], first["db-1"]
	opened := map[string]scriptedSourceOpen{}
	for len(opened) < 2 {
		next := sourceNextOpen(t, provider)
		opened[next.request.Target.Type] = next
	}
	require.Contains(t, opened, visualOwnerType)

	require.NoError(t, ctrl.RefreshSourceView(testInvocationContext(), "p1", view.ViewID))
	partial := nextOpenOf(t, provider, visualPodType)
	sourceSend(partial.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "db-1", "gold", nil, controllerLink(target.Target, "db", "d2")),
	}}})
	sourceSend(partial.stream, sourceBoundary(resourcev2.EnumerationPartial))
	waitSourceView(t, events, view.Topic, soleRecord("db-1"))
	_, held := engine.Facts(web.AddressKey)
	require.False(t, held, "the store holds a member the session no longer has")
	require.Zero(t, log.cleared(derived.ResourceKeyPrefix+web.AddressKey), "an incomplete snapshot retracted a member it did not see")

	sourceSend(partial.stream, upsert(tiered(target.Target, "db-1", "gold", nil)))
	require.Eventually(t, func() bool { return streamClosed(opened[visualOwnerType]) }, 5*time.Second, time.Millisecond,
		"the controller type outlived the last link that names it")

	require.NoError(t, ctrl.RefreshSourceView(testInvocationContext(), "p1", view.ViewID))
	complete := nextOpenOf(t, provider, visualPodType)
	sourceSend(complete.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil),
	}}})
	sourceSend(complete.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	require.NotNil(t, waitSourceView(t, events, view.Topic, soleRecord("web-1")).Records[0].Visuals)
	_, held = engine.Facts(web.AddressKey)
	require.True(t, held)
	_, held = engine.Facts(db.AddressKey)
	require.False(t, held)
	require.Positive(t, log.cleared(derived.ResourceKeyPrefix+db.AddressKey), "a complete snapshot kept a member it no longer has")
	require.NoError(t, ctrl.CloseSourceView(testInvocationContext(), "p1", view.ViewID))
}

// A session that loses access to its source retires its members: the store
// stops holding them and retracts nothing, as when the session closes.
func TestVisualAccessLossDetachesMembers(t *testing.T) {
	ctrl, events, provider, target, engine, log := visualFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	pods := nextOpenOf(t, provider, visualPodType)
	sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil),
	}}})
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	web := waitSourceView(t, events, view.Topic, soleRecord("web-1")).Records[0]
	require.NotNil(t, web.Visuals)

	sourceSend(pods.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "denied"}})
	require.Eventually(t, func() bool {
		_, held := engine.Facts(web.AddressKey)
		return !held
	}, 5*time.Second, time.Millisecond, "the store holds the members of a session that lost access")
	require.Zero(t, log.cleared(derived.ResourceKeyPrefix+web.AddressKey))
	require.NoError(t, ctrl.CloseSourceView(testInvocationContext(), "p1", view.ViewID))
}

func TestVisualDemandOpensLinkedAndReleaseTypesAndReleasesThem(t *testing.T) {
	ctrl, _, provider, target, _, _ := visualFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	pods := sourceNextOpen(t, provider)
	owner := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: "d1", Target: resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: target.Target.Provider, Authority: target.Target.Authority, Type: visualOwnerType, ID: "web", Scope: []resourcev2.ScopeEntry{}},
	}}
	sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil, owner),
	}}})
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	opened := map[string]scriptedSourceOpen{}
	for len(opened) < 2 {
		next := sourceNextOpen(t, provider)
		opened[next.request.Target.Type] = next
	}
	require.Contains(t, opened, visualOwnerType, "the type the pods' controller links name is read")
	require.Contains(t, opened, visualReleaseType, "the connection's release type is read")
	require.Equal(t, target.Target.Route, opened[visualOwnerType].request.Target.Route)
	ctrl.sources.mu.Lock()
	require.Len(t, ctrl.sources.sessions, 3)
	ctrl.sources.mu.Unlock()

	// The link goes away: its type is released, the release type stays while the pods are read.
	sourceSend(pods.stream, upsert(tiered(target.Target, "web-1", "gold", nil)))
	require.Eventually(t, func() bool { return streamClosed(opened[visualOwnerType]) }, 5*time.Second, time.Millisecond)
	require.False(t, streamClosed(opened[visualReleaseType]))

	require.NoError(t, ctrl.CloseSourceView(testInvocationContext(), "p1", view.ViewID))
	require.Eventually(t, func() bool { return streamClosed(opened[visualReleaseType]) && streamClosed(pods) }, 5*time.Second, time.Millisecond)
	ctrl.sources.mu.Lock()
	require.Empty(t, ctrl.sources.sessions)
	ctrl.sources.mu.Unlock()
}

func streamClosed(open scriptedSourceOpen) bool {
	select {
	case <-open.stream.closed:
		return true
	default:
		return false
	}
}

// namespacedCatalog is visualCatalog with a namespace query dimension on every type.
func namespacedCatalog(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	catalog, err := visualCatalog(ctx, request)
	for i := range catalog.Types {
		descriptor := &catalog.Types[i]
		descriptor.QueryDimensions = []resourcev2.Dimension{{Name: "namespace"}}
		capabilities := slices.Clone(descriptor.Capabilities)
		for j := range capabilities {
			capabilities[j].Scope = resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeAny}}
		}
		descriptor.Capabilities = capabilities
	}
	return catalog, err
}

// namespaceOnly admits source reads only inside one namespace, as for a person
// restricted to it.
func namespaceOnly(namespace string) *invocation.Boundary {
	return invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		encoded, ok := target.Scope["query-scope"]
		if operation != "resource.OpenSourceView" || !ok {
			return nil
		}
		var scope resourcev2.QueryScope
		if err := json.Unmarshal([]byte(encoded), &scope); err != nil {
			return err
		}
		for _, constraint := range scope {
			if constraint.Dimension == "namespace" && (constraint.Values == nil || !slices.Equal(*constraint.Values, []string{namespace})) {
				return errors.New("outside the namespace")
			}
		}
		return nil
	}))
}

// A view of one namespace demands that namespace's owners and releases, so a
// person restricted to it still gets lineage. The pod source stamps the owner
// link with its own authority; the owner type has another, and the link still
// names the owner.
func TestVisualDemandScopesLikeItsViewAndBindsLinkAuthorities(t *testing.T) {
	ctrl, _, provider, _, engine, _ := visualFixtureWith(t, namespacedCatalog)
	ctrl.boundary = namespaceOnly("team-a")
	team := []string{"team-a"}
	resolved, err := ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{Route: resourcev2.AccessRoute{Connection: "conn-1"},
		Type: visualPodType, Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: &team}}})
	require.NoError(t, err)
	rule := `{"id":"user/owner","target":{"provider":%q,"type":%q},"propagate":true,"style":{"identity":"web"}}`
	engine.ApplySettings(`{"version":2,"revision":2,"rules":[`+fmt.Sprintf(rule, resolved.Target.Provider, visualOwnerType)+`]}`, false)
	view := sourceTestOpen(t, ctrl, resolved)
	pods := nextOpenOf(t, provider, visualPodType)
	owner := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: "d1", Target: resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: resolved.Target.Provider, Authority: resolved.Target.Authority, Type: visualOwnerType, ID: "web", Scope: []resourcev2.ScopeEntry{}},
	}}
	pod := tiered(resolved.Target, "web-1", "silver", nil, owner)
	sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{pod}}})
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	opened := map[string]scriptedSourceOpen{}
	for len(opened) < 2 {
		next := sourceNextOpen(t, provider)
		opened[next.request.Target.Type] = next
	}
	for _, typ := range []string{visualOwnerType, visualReleaseType} {
		require.Equal(t, resolved.Target.Scope, opened[typ].request.Target.Scope, "%s is read in the view's namespace", typ)
	}
	owners := opened[visualOwnerType]
	require.NotEqual(t, resolved.Target.Authority, owners.request.Target.Authority, "each type has its own authority")
	sourceSend(owners.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		{Record: resourcev2.CompactSourceRecord(sourceTestRecord(owners.request.Target, "web", "d1"))},
	}}})
	sourceSend(owners.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	key, err := registry.CanonicalAddressKey(pod.Record.Reference.Address)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		style := engine.Visual(derived.ResourceKeyPrefix + key)
		return style != nil && style.Identity == "web"
	}, 5*time.Second, time.Millisecond, "the pod inherits its owner's identity")
	require.NoError(t, ctrl.CloseSourceView(testInvocationContext(), "p1", view.ViewID))
}

// A route catalog that cannot be read keeps the demands a session holds; the
// session is reconciled again once it can.
func TestVisualDemandKeepsWhatItHoldsWhileTheCatalogFails(t *testing.T) {
	var failing atomic.Bool
	ctrl, _, provider, target, _, _ := visualFixtureWith(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if failing.Load() {
			return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "The catalog cannot be read.")
		}
		return visualCatalog(ctx, request)
	})
	ctrl.visualDemand.retry = 20 * time.Millisecond
	view := sourceTestOpen(t, ctrl, target)
	pods := nextOpenOf(t, provider, visualPodType)
	owner := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationController, UID: "d1", Target: resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: target.Target.Provider, Authority: target.Target.Authority, Type: visualOwnerType, ID: "web", Scope: []resourcev2.ScopeEntry{}},
	}}
	sourceSend(pods.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil, owner),
	}}})
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	opened := map[string]scriptedSourceOpen{}
	for len(opened) < 2 {
		next := sourceNextOpen(t, provider)
		opened[next.request.Target.Type] = next
	}
	failing.Store(true)
	sourceSend(pods.stream, upsert(tiered(target.Target, "web-1", "gold", nil)))
	require.Never(t, func() bool { return streamClosed(opened[visualOwnerType]) || streamClosed(opened[visualReleaseType]) },
		200*time.Millisecond, 5*time.Millisecond, "a failed catalog read released a demand")
	failing.Store(false)
	require.Eventually(t, func() bool { return streamClosed(opened[visualOwnerType]) }, 5*time.Second, time.Millisecond)
	require.False(t, streamClosed(opened[visualReleaseType]), "the release type is still named")
	require.NoError(t, ctrl.CloseSourceView(testInvocationContext(), "p1", view.ViewID))
}
