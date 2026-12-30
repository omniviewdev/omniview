package resource

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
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
	pod.Links = []string{resourcev2.LinkRelationOwns}
	owner.Type, owner.DisplayName = visualOwnerType, visualOwnerType
	release.Type, release.DisplayName = visualReleaseType, visualReleaseType
	release.Links = []string{resourcev2.LinkRelationMemberOf}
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
	ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) { p.setCatalog(catalog) })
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
	engine.ApplySettings(`{"version":2,"revision":1,"rules":[`+fmt.Sprintf(rule, target.Target.Provider, visualPodType)+`]}`, "", false)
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

func recordsByID(records []viewdata.ViewRecord) map[string]viewdata.ViewRecord {
	out := make(map[string]viewdata.ViewRecord, len(records))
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
	waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshot" })
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	records, last := heldRows(t, events, view.ViewID, 2, "gold")
	gold := records["gold"]
	require.NotNil(t, gold.Visuals.Self)
	require.Equal(t, visuals.ToneRed, gold.Visuals.Self.Tone)
	require.Equal(t, "gold", gold.Visuals.Self.Identity)
	require.Contains(t, records, "hostile")
	require.Nil(t, records["hostile"].Visuals, "facts the type does not declare are dropped, so no rule reads them")
	facts, ok := engine.Facts(records["hostile"].AddressKey)
	require.True(t, ok, "the member is kept without its facts")
	encoded, err := json.Marshal(facts.Facts)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "secret")
	require.NotContains(t, string(encoded), "tier")

	// A change that no longer matches clears the record's visuals; matching again restores them.
	sourceSend(open.stream, upsert(tiered(target.Target, "gold", "silver", nil)))
	change := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "changes" && len(e.Upserts) == 1 })
	require.Nil(t, change.Upserts[0].Visuals)
	sourceSend(open.stream, upsert(tiered(target.Target, "gold", "gold", nil)))
	change = waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "changes" && len(e.Upserts) == 1 && e.Upserts[0].Visuals != nil
	})
	require.Equal(t, "gold", change.Upserts[0].Visuals.Self.Identity)

	// A refresh re-reads the source; a member the new snapshot keeps is never retracted in between.
	key := derived.ResourceKeyPrefix + gold.AddressKey
	before := log.cleared(key)
	require.NoError(t, ctrl.refreshView(testInvocationContext(), "p1", view.ViewID))
	again := nextOpenOf(t, provider, visualPodType)
	sourceSend(again.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{tiered(target.Target, "gold", "gold", nil)}}})
	sourceSend(again.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	refreshed := waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshot" && e.ViewGeneration != last.ViewGeneration && len(e.Records) == 1
	})
	require.NotNil(t, refreshed.Records[0].Visuals)
	require.Equal(t, before, log.cleared(key), "the refresh retracted a member it kept")
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func controllerLink(target resourcev2.ReadTarget, id, uid string) resourcev2.DerivedLink {
	return resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: uid, Target: resourcev2.ResourceReference{
		Address: resourcev2.ResourceAddress{Provider: target.Provider, Authority: target.Authority, Type: visualOwnerType, ID: id, Scope: []resourcev2.ScopeEntry{}},
	}}
}

// heldRows waits until a view that was told count rows holds the member with its visuals, and answers what it was told of each
// row last, with the event that brought the visuals. The rows of a list that is still loading are told without visuals; once it
// is read, only what changed is told again, in one event or in several.
func heldRows(t *testing.T, events *recordingEmitter, view string, count int, member string) (map[string]viewdata.ViewRecord, viewdata.Event) {
	t.Helper()
	rows := map[string]viewdata.ViewRecord{}
	last := waitSourceView(t, events, view, func(e viewdata.Event) bool {
		maps.Copy(rows, recordsByID(slices.Concat(e.Records, e.Upserts)))
		return len(rows) == count && rows[member].Visuals != nil
	})
	return rows, last
}

// toldWithVisuals matches the snapshot event that tells the member id with its visuals. A view is told the rows of a
// list that is still read without them, and again with them once it is read
// (TestARowToldWhileItsListLoadsIsToldItsVisualsAtTheEnd).
func toldWithVisuals(id string) func(viewdata.Event) bool {
	return func(e viewdata.Event) bool {
		visuals := recordsByID(e.Records)[id].Visuals
		return e.Kind == "snapshot" && visuals != nil
	}
}

// soleRecord matches a snapshot event that lists only the member id.
func soleRecord(id string) func(viewdata.Event) bool {
	return func(e viewdata.Event) bool {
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
	first := recordsByID(waitSourceView(t, events, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshot" && len(e.Records) == 2 }).Records)
	web, db := first["web-1"], first["db-1"]
	opened := map[string]scriptedSourceOpen{}
	for len(opened) < 2 {
		next := sourceNextOpen(t, provider)
		opened[next.request.Target.Type] = next
	}
	require.Contains(t, opened, visualOwnerType)

	require.NoError(t, ctrl.refreshView(testInvocationContext(), "p1", view.ViewID))
	partial := nextOpenOf(t, provider, visualPodType)
	sourceSend(partial.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "db-1", "gold", nil, controllerLink(target.Target, "db", "d2")),
	}}})
	sourceSend(partial.stream, sourceBoundary(resourcev2.EnumerationPartial))
	waitSourceView(t, events, view.ViewID, soleRecord("db-1"))
	_, held := engine.Facts(web.AddressKey)
	require.False(t, held, "the store holds a member the session no longer has")
	require.Zero(t, log.cleared(derived.ResourceKeyPrefix+web.AddressKey), "an incomplete snapshot retracted a member it did not see")

	sourceSend(partial.stream, upsert(tiered(target.Target, "db-1", "gold", nil)))
	require.Eventually(t, func() bool { return streamClosed(opened[visualOwnerType]) }, 5*time.Second, time.Millisecond,
		"the controller type outlived the last link that names it")

	require.NoError(t, ctrl.refreshView(testInvocationContext(), "p1", view.ViewID))
	complete := nextOpenOf(t, provider, visualPodType)
	sourceSend(complete.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
		tiered(target.Target, "web-1", "gold", nil),
	}}})
	sourceSend(complete.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	require.NotNil(t, waitSourceView(t, events, view.ViewID, soleRecord("web-1")).Records[0].Visuals)
	_, held = engine.Facts(web.AddressKey)
	require.True(t, held)
	_, held = engine.Facts(db.AddressKey)
	require.False(t, held)
	require.Positive(t, log.cleared(derived.ResourceKeyPrefix+db.AddressKey), "a complete snapshot kept a member it no longer has")
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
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
	waitSourceView(t, events, view.ViewID, soleRecord("web-1"))
	sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	web := waitSourceView(t, events, view.ViewID, toldWithVisuals("web-1")).Records[0]

	sourceSend(pods.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "FORBIDDEN", Message: "denied"}})
	require.Eventually(t, func() bool {
		_, held := engine.Facts(web.AddressKey)
		return !held
	}, 5*time.Second, time.Millisecond, "the store holds the members of a session that lost access")
	require.Zero(t, log.cleared(derived.ResourceKeyPrefix+web.AddressKey))
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestVisualDemandOpensLinkedAndReleaseTypesAndReleasesThem(t *testing.T) {
	ctrl, _, provider, target, _, _ := visualFixture(t)
	view := sourceTestOpen(t, ctrl, target)
	pods := sourceNextOpen(t, provider)
	owner := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: "d1", Target: resourcev2.ResourceReference{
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

	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
	require.Eventually(t, func() bool {
		keepNoneIdle(ctrl)
		return streamClosed(opened[visualReleaseType]) && streamClosed(pods)
	}, 5*time.Second, time.Millisecond)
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
		if operation != "viewdata.Open" || !ok {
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
	engine.ApplySettings(`{"version":2,"revision":2,"rules":[`+fmt.Sprintf(rule, resolved.Target.Provider, visualOwnerType)+`]}`, "", false)
	view := sourceTestOpen(t, ctrl, resolved)
	pods := nextOpenOf(t, provider, visualPodType)
	owner := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: "d1", Target: resourcev2.ResourceReference{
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
	key, err := resourcev2.AddressKey(pod.Record.Reference.Address)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		style := engine.Visual(derived.ResourceKeyPrefix + key)
		return style != nil && style.Identity == "web"
	}, 5*time.Second, time.Millisecond, "the pod inherits its owner's identity")
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}

func TestVisualDemandRefreshUsesReboundSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		owner := invocation.NewScope(invocation.KindWindow)
		ctx := owner.Context(t.Context())
		catalog, err := visualCatalog(ctx, resourcev2.CatalogRequest{})
		require.NoError(t, err)
		release := &catalog.Types[2]
		release.Capabilities = slices.DeleteFunc(slices.Clone(release.Capabilities), func(capability resourcev2.Capability) bool {
			return capability.Operation == resourcev2.OperationSourceUpdates
		})
		catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "visual")
		require.NoError(t, err)
		ctrl, _, provider, target, _, _ := visualFixtureWith(t, func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return catalog, nil
		})
		ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(p invocation.Principal, operation string, target invocation.Target) error {
			if operation == demandOperation && target.ResourceType == visualReleaseType && access.AudienceOf(p) != access.AudienceOf(owner.Principal()) {
				return errors.New("release demand requires the view's audience")
			}
			return nil
		}))
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported"})
		require.NoError(t, err)
		defer func() { _ = ctrl.closeView(ctx, "p1", view.ViewID) }()
		pods := nextOpenOf(t, provider, visualPodType)
		sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		before := nextOpenOf(t, provider, visualReleaseType)
		require.Equal(t, resourcev2.SourceModeSnapshot, before.request.Mode)
		boundary := sourceBoundary(resourcev2.EnumerationExhausted)
		boundary.SnapshotEnd.Continuity = resourcev2.ContinuityNotApplicable
		sourceSend(before.stream, boundary)
		synctest.Wait()

		catalog.Revision, err = resourcev2.BindCatalogRevision(bindingTestEpoch(t), "visual")
		require.NoError(t, err)
		_, _, err = ctrl.ObserveCatalog(ctx, "p1", target.Target.Route)
		require.Equal(t, scopeCodeResetRequired, resourcev2.ErrorCode(err))
		rebound := nextOpenOf(t, provider, visualReleaseType)
		require.Equal(t, catalog.Revision, rebound.revision)
		require.NotEqual(t, before.request.Target.Authority, rebound.request.Target.Authority)
		sourceSend(rebound.stream, boundary)
		synctest.Wait()

		time.Sleep(visualDemandRefresh)
		refreshed := nextOpenOf(t, provider, visualReleaseType)
		require.Equal(t, catalog.Revision, refreshed.revision)
		require.Equal(t, rebound.request.Target, refreshed.request.Target)
	})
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
	owner := resourcev2.DerivedLink{Relation: resourcev2.LinkRelationOwns, Direction: resourcev2.EdgeIncoming, UID: "d1", Target: resourcev2.ResourceReference{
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
	require.NoError(t, ctrl.closeView(testInvocationContext(), "p1", view.ViewID))
}
