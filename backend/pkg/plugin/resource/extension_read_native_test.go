package resource

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	brokerOwnerID        = "evidence"
	brokerRootType       = "native::Object"
	brokerRelatedType    = "native::Related"
	brokerRestrictedType = "native::Restricted"
	brokerSiblingType    = "native::Sibling"
)

// The fixture replaces only the plugin process and Wails window, not source
// membership, native root admission, per-object policy, or the selected broker.
type brokerOwner struct {
	*scriptedSourceProvider
	families []string
	read     func(context.Context, extensionread.Request) (extensionread.Page, error)
	// getHook answers a lookup itself when it reports handled; every other Get takes the default record.
	getHook       func(context.Context, resourcev2.GetRequest) (resourcev2.Record, bool, error)
	calls         atomic.Int32
	lookups       atomic.Int32
	deniedLookups atomic.Int32
	gets          map[string]*atomic.Int32 // Gets served for each family, the selected root's included.
}

func (b *brokerOwner) getsOf(typ string) int {
	return int(b.gets[typ].Load())
}

func (b *brokerOwner) RelatedSourcesV1(context.Context, extensionread.Request) ([]string, error) {
	return b.families, nil
}

func (b *brokerOwner) ReadRelatedV1(ctx context.Context, in extensionread.Request) (extensionread.Page, error) {
	return b.read(ctx, in)
}

type brokerScope struct {
	invocation.AuthorizeFunc
	all atomic.Bool
}

func (p *brokerScope) CoversResourceGets(invocation.Principal, invocation.Target) bool {
	return p.all.Load()
}

func newCitationBroker(requester string) *brokerOwner {
	provider := &brokerOwner{
		scriptedSourceProvider: &scriptedSourceProvider{mockProvider: &mockProvider{}, opens: make(chan scriptedSourceOpen, 1)},
		families:               []string{brokerRootType, brokerRelatedType, brokerRestrictedType},
		gets:                   make(map[string]*atomic.Int32),
	}
	for _, typ := range []string{brokerRootType, brokerRelatedType, brokerRestrictedType, brokerSiblingType} {
		provider.gets[typ] = new(atomic.Int32)
	}
	provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog(brokerOwnerID, brokerRootType)
		catalog.Types[0].Capabilities = append(catalog.Types[0].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
		for _, typ := range []string{brokerRelatedType, brokerRestrictedType, brokerSiblingType} {
			catalog.Types = append(catalog.Types, canonicalTestCatalog(brokerOwnerID, typ).Types[0])
		}
		for i := range catalog.Types {
			if i > 0 {
				catalog.Types[i].Capabilities = append(catalog.Types[i].Capabilities, resourcev2.Capability{Operation: resourcev2.OperationSourceUpdates, Scope: resourcev2.QueryScope{}, Guarantee: resourcev2.ContinuityBestEffort})
			}
			catalog.Types[i].DefaultRepresentation = "native"
		}
		return catalog, nil
	}
	provider.GetFunc = func(ctx context.Context, get resourcev2.GetRequest) (resourcev2.Record, error) {
		a := get.Reference.Address
		provider.gets[a.Type].Add(1)
		if provider.getHook != nil {
			if record, handled, err := provider.getHook(ctx, get); handled {
				return record, err
			}
		}
		if a.ID == "secret" {
			provider.deniedLookups.Add(1)
		}
		if a.Type == brokerRelatedType {
			provider.lookups.Add(1)
		}
		record := canonicalTestRecord(a.Provider, a.Authority, a.Type, a.ID)
		record.Reference.Incarnation = get.Reference.Incarnation
		if a.ID == "same-name" {
			uid := "replacement"
			record.Reference.Incarnation = &uid
		}
		return record, nil
	}
	provider.read = func(ctx context.Context, in extensionread.Request) (extensionread.Page, error) {
		provider.calls.Add(1)
		session, ok := resourcev2.SessionFromContext(ctx)
		if !ok || session.RequesterID != requester || in.Operation != brokerOwnerID+"/links@1" || in.Route.Connection != "west" || in.Root.Address.ID != "selected" ||
			len(in.Sources) != 2 || in.Sources[0].Type != brokerRootType || in.Sources[1].Type != brokerRelatedType {
			return extensionread.Page{}, errors.New("incorrectly admitted native request")
		}
		target := in.Sources[1]
		ref := func(id, uid string) resourcev2.ResourceReference { return sourceTestRecord(target, id, uid).Reference }
		root := in.Root
		page := extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType}, Coverage: "complete", Rows: []extensionread.Candidate{
			readCandidate("in", ref("witness", "seen"), root), readCandidate("out", root, ref("neighbor", "present")),
			readCandidate("hidden neighbor", root, ref("secret", "private")), readCandidate("hidden evidence", ref("secret", "private"), root),
			readCandidate("replaced UID", root, ref("same-name", "old")), readCandidate("forged root", root, sourceTestRecord(in.Sources[0], "not-selected", *root.Incarnation).Reference),
			{Row: map[string]any{"label": "address-only"}, Evidence: []resourcev2.ResourceReference{ref("witness", "seen")}},
		}}
		for i := range 12 {
			page.Rows = append(page.Rows, readCandidate("lookup", root, ref("lookup-"+strconv.Itoa(i), "uid")))
		}
		return page, nil
	}
	return provider
}

// brokerFixture is the host side of a related read: a real controller and window realm, a source view that attests the
// selected root, and the read service. Only the plugin process and the Wails window are replaced.
type brokerFixture struct {
	t          *testing.T
	ctrl       *controller
	realm      *invocation.WindowRealm
	emitted    *recordingEmitter
	route      resourcev2.AccessRoute
	caller     func(id uint, client string) context.Context
	window     context.Context
	policy     *brokerScope
	deniedRoot atomic.Bool
	provider   *brokerOwner
	service    *ExtensionReadService
	key        extensionread.Binding
	proof      ExtensionRootProof
}

func newBrokerFixture(t *testing.T) *brokerFixture {
	t.Helper()
	ctrl, emitted := newTestControllerWithEmitter(t)
	realm := invocation.NewWindowRealm(nil)
	f := &brokerFixture{t: t, ctrl: ctrl, realm: realm, emitted: emitted, route: resourcev2.AccessRoute{Connection: "west"}, policy: &brokerScope{}}
	f.caller = func(id uint, client string) context.Context {
		return context.WithValue(context.Background(), application.WindowKey, &graphPageWindow{id: id, client: client})
	}
	f.window = f.caller(1, "page-one")
	ctx := realm.Context(f.window)
	trusted, err := invocation.NewBoundary(nil).Admit(ctx, "fixture", invocation.Target{})
	require.NoError(t, err)
	actor, ok := invocation.FromContext(trusted)
	require.True(t, ok)
	f.policy.AuthorizeFunc = func(p invocation.Principal, op string, target invocation.Target) error {
		if p.Kind() != invocation.KindWindow || (op == "resource.Get" && ((!f.policy.all.Load() && target.Object == "secret") || (f.deniedRoot.Load() && target.ResourceType == brokerRootType))) || (op == "resource.Enumerate" && target.ResourceType == brokerRestrictedType) {
			return errors.New("private denial reason")
		}
		return nil
	}
	ctrl.boundary = invocation.NewBoundary(f.policy)
	f.provider = newCitationBroker(actor.Principal().Owner())
	registerMockPlugin(ctrl, brokerOwnerID, f.provider)
	view, snapshot := f.follow(brokerRootType, "selected")
	route := f.route
	f.key = extensionread.Binding{Point: brokerOwnerID + "/tabs", Offer: "peer/body", Read: "read-pin"}
	f.proof = ExtensionRootProof{Owner: brokerOwnerID, Connection: route.Connection, ViewID: view.ViewID, ViewGeneration: snapshot.ViewGeneration + ":" + snapshot.MemberRevisions[0], RowKey: snapshot.Records[0].Key, Reference: snapshot.Records[0].Record.Reference}
	f.service = NewExtensionReadService(ctrl, realm, ctrl.boundary, func(binding extensionread.Binding) (extensionread.Contract, bool) {
		return extensionread.Contract{Operation: brokerOwnerID + "/links@1", Row: map[string]string{"label": "string"}, OwnerLife: context.Background(), ContributorLife: context.Background()}, binding == f.key
	})
	return f
}

// follow opens a view of one family the way a list page does and feeds it the given members, so that the window observes
// them: a read that cites one needs no Get.
func (f *brokerFixture) follow(typ string, ids ...string) (HostSourceViewOpened, viewdata.Event) {
	f.t.Helper()
	ctx := f.realm.Context(f.window)
	resolved, err := f.ctrl.ResolveTarget(ctx, brokerOwnerID, ResolveTargetRequest{Route: f.route, Type: typ, Scope: resourcev2.QueryScope{}, Representation: "native"})
	require.NoError(f.t, err)
	view, err := f.ctrl.OpenSourceView(ctx, brokerOwnerID, HostSourceViewRequest{TargetID: resolved.TargetID, Target: resolved.Target, Updates: "ifSupported"})
	require.NoError(f.t, err)
	f.t.Cleanup(func() { _ = f.ctrl.CloseSourceView(ctx, brokerOwnerID, view.ViewID) })
	require.NoError(f.t, f.ctrl.SyncSourceView(ctx, brokerOwnerID, view.ViewID))
	open := sourceNextOpen(f.t, f.provider.scriptedSourceProvider)
	for from := 0; from < len(ids); from += defaultSourceMaxBatchItems {
		batch := make([]resourcev2.SourceObservation, 0, defaultSourceMaxBatchItems)
		for _, id := range ids[from:min(from+defaultSourceMaxBatchItems, len(ids))] {
			batch = append(batch, resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(sourceTestRecord(resolved.Target, id, id+"-uid"))})
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: batch}})
	}
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	snapshot := waitSourceView(f.t, f.emitted, view.ViewID, func(e viewdata.Event) bool { return e.Kind == "snapshot" && len(e.Records) > 0 })
	waitSourceView(f.t, f.emitted, view.ViewID, func(e viewdata.Event) bool {
		return e.Kind == "snapshotEnd" && e.Status != nil && e.Status.State == "following"
	})
	return view, snapshot
}

func (f *brokerFixture) run(ctx context.Context, binding extensionread.Binding, root ExtensionRootProof) ExtensionReadResult {
	data, err := json.Marshal(extensionReadRequest{Binding: binding, Root: root})
	require.NoError(f.t, err)
	return f.service.ReadRelatedV1(ctx, string(data))
}

// read is the selected root's own read, from the window that selected it.
func (f *brokerFixture) read() ExtensionReadResult {
	return f.run(f.window, f.key, f.proof)
}

func TestExtensionReadNativeDispatchUsesRealWindowAndIndependentlyAuthorizedCitations(t *testing.T) {
	fixture := newBrokerFixture(t)
	window, caller, policy, provider, service := fixture.window, fixture.caller, fixture.policy, fixture.provider, fixture.service
	key, proof, run := fixture.key, fixture.proof, fixture.run
	deniedRoot := &fixture.deniedRoot
	for _, forged := range []context.Context{context.Background(), caller(2, "other-page"), caller(1, "reconnected-page")} {
		require.Equal(t, ExtensionReadResult{State: "unavailable"}, run(forged, key, proof))
	}
	unresolved := key
	unresolved.Read = "replaced-read"
	require.Equal(t, ExtensionReadResult{State: "unavailable"}, run(window, unresolved, proof))
	changed := proof
	changed.Connection = "east"
	require.Equal(t, ExtensionReadResult{State: "unavailable"}, run(window, key, changed))
	changed = proof
	wrongUID := "replacement"
	changed.Reference.Incarnation = &wrongUID
	require.Equal(t, ExtensionReadResult{State: "unavailable"}, run(window, key, changed))
	deniedRoot.Store(true)
	require.Equal(t, ExtensionReadResult{State: "unavailable"}, run(window, key, proof))
	deniedRoot.Store(false)
	require.Zero(t, provider.calls.Load(), "lookalikes, wrong windows, unresolved bindings and denied root Gets must not reach owner acquisition")
	result := run(window, key, proof)
	require.Equal(t, "ready", result.State)
	require.NotNil(t, result.Page)
	require.Equal(t, "partial", result.Page.Coverage)
	require.False(t, result.Page.Truncated, "a missing right or acquisition limit cannot prove one extra authorized row")
	require.Len(t, result.Page.Rows, 15)
	require.Equal(t, []map[string]any{{"label": "in"}, {"label": "out"}, {"label": "address-only"}}, result.Page.Rows[:3])
	for _, row := range result.Page.Rows[3:] {
		require.Equal(t, map[string]any{"label": "lookup"}, row)
	}
	require.EqualValues(t, 1, provider.calls.Load())
	require.Zero(t, provider.deniedLookups.Load())
	require.EqualValues(t, 15, provider.lookups.Load(), "a citation made twice is asked for once; one that is refused or is not the object was asked for too")

	// Collection listing is allowed, but an object filter remains. A denied
	// neighbor must change neither coverage nor any other disclosed bit.
	provider.families = []string{brokerRootType, brokerRelatedType}
	hidden := false
	provider.read = func(_ context.Context, in extensionread.Request) (extensionread.Page, error) {
		page := extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType}, Coverage: "complete", Rows: []extensionread.Candidate{}}
		if hidden {
			page.Rows = append(page.Rows, readCandidate("private", in.Root, sourceTestRecord(in.Sources[1], "secret", "uid").Reference))
		}
		return page, nil
	}
	absent := run(window, key, proof)
	require.Equal(t, &ExtensionReadPage{Rows: []map[string]any{}, Coverage: "partial"}, absent.Page)
	hidden = true
	require.Equal(t, absent, run(window, key, proof))
	hidden = false
	policy.all.Store(true)
	require.Equal(t, &ExtensionReadPage{Rows: []map[string]any{}, Coverage: "complete"}, run(window, key, proof).Page)

	t.Run("an answer whose generation retired while the owner was reading is never delivered", func(t *testing.T) {
		var retired atomic.Bool
		service.resolve = func(binding extensionread.Binding) (extensionread.Contract, bool) {
			return extensionread.Contract{Operation: brokerOwnerID + "/links@1", Row: map[string]string{"label": "string"}, OwnerLife: context.Background(), ContributorLife: context.Background()}, !retired.Load() && binding == key
		}
		page := extensionread.Page{Sources: []string{brokerRootType, brokerRelatedType}, Coverage: "complete", Rows: []extensionread.Candidate{}}
		provider.read = func(context.Context, extensionread.Request) (extensionread.Page, error) { return page, nil }
		require.Equal(t, &ExtensionReadPage{Rows: []map[string]any{}, Coverage: "complete"}, run(window, key, proof).Page, "while its load is current the same read answers")
		provider.read = func(context.Context, extensionread.Request) (extensionread.Page, error) {
			retired.Store(true) // the plugin is reloaded, or updated, while its provider is still reading
			return page, nil
		}
		require.Equal(t, ExtensionReadResult{State: "unavailable"}, run(window, key, proof), "the complete page of a retired generation is dropped, not disclosed")
	})
}

func TestRelatedReadDoesNotWidenRootIdentityScope(t *testing.T) {
	root := []resourcev2.ScopeEntry{{Dimension: "project", Value: "authorized"}}
	typ := resourcev2.ResourceType{IdentityDimensions: []resourcev2.Dimension{{Name: "project"}}, QueryDimensions: []resourcev2.Dimension{{Name: "project"}, {Name: "selector"}}}
	scope, ok := relatedScope(root, typ)
	require.True(t, ok)
	values := []string{"authorized"}
	require.Equal(t, resourcev2.QueryScope{{Dimension: "project", Match: resourcev2.ScopeOneOf, Values: &values}, {Dimension: "selector", Match: resourcev2.ScopeAny}}, scope)
	for _, dims := range [][]resourcev2.ScopeEntry{nil, {{Dimension: "different", Value: "authorized"}}, {{Dimension: "project", Value: "authorized"}, {Dimension: "extra", Value: "required"}}} {
		_, accepted := relatedScope(dims, typ)
		require.False(t, accepted)
	}
}
