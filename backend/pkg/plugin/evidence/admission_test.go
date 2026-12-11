package evidence

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	audit "github.com/omniviewdev/plugin-sdk/pkg/audit/v1"
)

const (
	fixtureOwner     = "test.resources"
	fixtureAdapter   = "test.archive"
	fixtureSource    = "metadata-archive"
	fixtureAuthority = "authority-shared"
	fixtureType      = "platform/objects"
	fixtureRealm     = "identity-realm"
)

func leftRoute() Route {
	return Route{PluginID: fixtureOwner, ConnectionID: "partition-left"}
}

func rightRoute() Route {
	return Route{PluginID: fixtureOwner, ConnectionID: "partition-right"}
}

type admissionWindow struct {
	application.Window
	id      uint
	onClose func(*application.WindowEvent)
}

func (w *admissionWindow) ID() uint { return w.id }
func (w *admissionWindow) OnWindowEvent(_ events.WindowEventType, fn func(*application.WindowEvent)) func() {
	w.onClose = fn
	return func() {}
}

type admissionClient struct {
	queries   atomic.Int32
	describes atomic.Int32
	query     func(context.Context, *audit.QueryRequest) (*audit.Page, error)
	profile   func(*audit.ProfileReceipt)
}

func (c *admissionClient) Describe(_ context.Context, req *audit.DescribeRequest) (*audit.Description, error) {
	c.describes.Add(1)
	profile := &audit.ProfileReceipt{
		SourceId: req.GetProfile().GetSourceId(), ProfileId: req.GetProfile().GetProfileId(), Revision: "profile-original",
		Label: "Fixture archive", ActorRealm: fixtureRealm, Modes: fixtureModes(),
		Scope: fixtureScope("left", "right"), ResourceMatch: audit.MatchPrecision_INCARNATION,
		MaxRangeSeconds: 3600, MaxRows: 5,
	}
	if c.profile != nil {
		c.profile(profile)
	}
	return &audit.Description{Major: audit.Major, Profile: profile}, nil
}

func (c *admissionClient) Query(ctx context.Context, req *audit.QueryRequest) (*audit.Page, error) {
	c.queries.Add(1)
	return c.query(ctx, req)
}

func fixtureModes() []audit.Mode {
	return []audit.Mode{audit.Mode_RESOURCE, audit.Mode_ACTOR_REF, audit.Mode_LITERAL_EXACT}
}

func fixtureScope(scopes ...string) *audit.Scope {
	return &audit.Scope{Authority: fixtureAuthority, Types: []string{fixtureType}, Scopes: scopes}
}

func fixtureRef(scope string) *audit.ResourceRef {
	return &audit.ResourceRef{Provider: fixtureOwner, Authority: fixtureAuthority, Type: fixtureType, Scope: scope, Id: "target", Incarnation: "known-incarnation"}
}

func fixtureNamespace(route Route) string {
	if route == leftRoute() {
		return "left"
	}
	return "right"
}

func fixtureRequest(route Route) Request {
	start := time.Unix(1_800_000_000, 0).UTC()
	return Request{Route: route, Resource: fixtureRef(fixtureNamespace(route)), From: start, To: start.Add(time.Minute), Limit: 2}
}

func fixtureRow(q *audit.QueryRequest, key string, ref *audit.ResourceRef) *audit.Evidence {
	ref = proto.CloneOf(ref)
	ref.Incarnation = ""
	return &audit.Evidence{
		Key: key, Time: timestamppb.New(q.GetWindow().GetFrom().AsTime().Add(time.Second)), TimePrecision: audit.TimePrecision_SECOND,
		Stage: "response", Action: "read", Phase: audit.Phase_COMPLETION, Outcome: audit.Outcome_SUCCEEDED,
		Target: ref, Match: audit.MatchPrecision_ADDRESS, Locator: &audit.Locator{Kind: "entry", Ref: key},
	}
}

func fixturePage(q *audit.QueryRequest, row *audit.Evidence, more bool) *audit.Page {
	page := &audit.Page{
		SourceId: q.GetSourceId(), ProfileId: q.GetProfileId(), ProfileRevision: q.GetProfileRevision(), SnapshotId: "native-snapshot-id",
		Rows: []*audit.Evidence{row}, Coverage: &audit.Coverage{Requested: q.GetWindow(), Attested: []*audit.Window{q.GetWindow()}},
	}
	if more {
		page.Continuation = []byte("native-position-secret")
	}
	return page
}

type admissionFixture struct {
	t              *testing.T
	realm          *invocation.WindowRealm
	epochs         *Epochs
	service        *Service
	providerLife   context.Context
	cancelProvider context.CancelFunc
	ownerRefused   atomic.Bool
}

func newAdmissionFixture(t *testing.T, client *admissionClient, authorize invocation.AuthorizeFunc, release func(Route)) *admissionFixture {
	t.Helper()
	providerLife, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if authorize == nil {
		authorize = func(invocation.Principal, string, invocation.Target) error { return nil }
	}
	f := &admissionFixture{
		t: t, realm: invocation.NewWindowRealm(nil), epochs: &Epochs{}, providerLife: providerLife, cancelProvider: cancel,
	}
	f.service = NewService(Options{
		Realm: f.realm, Boundary: invocation.NewBoundary(authorize), Epochs: f.epochs,
		ResolveOwner: func(_ context.Context, route Route) (OwnerLease, error) {
			return OwnerLease{
				Revision: "credential-" + route.ConnectionID, Life: context.Background(), Current: func() bool { return true },
				AdmitTarget: func(_ context.Context, ref *audit.ResourceRef) bool {
					return !f.ownerRefused.Load() && ref.GetProvider() == fixtureOwner && ref.GetAuthority() == fixtureAuthority &&
						ref.GetType() == fixtureType && ref.GetScope() == fixtureNamespace(route) && ref.GetId() == "target"
				},
				Release: func() {
					if release != nil {
						release(route)
					}
				},
			}, nil
		},
		ResolveProvider: func(_ string) (ProviderLease, error) {
			return ProviderLease{
				Client: client, Generation: 7, Fingerprint: "descriptor-fingerprint", Life: f.providerLife,
				Current: func() bool { return f.providerLife.Err() == nil },
				Description: &audit.Description{Major: audit.Major, Sources: []*audit.Source{{
					Id: fixtureSource, Label: "Fixture archive", Modes: fixtureModes(),
					ResourceMatch: audit.MatchPrecision_INCARNATION, MaxRangeSeconds: 3600, MaxRows: 5,
				}}},
			}, nil
		},
	})
	return f
}

func (f *admissionFixture) window(id uint) (*admissionWindow, context.Context, invocation.Principal) {
	f.t.Helper()
	window := &admissionWindow{id: id}
	scope := f.realm.ScopeForWindow(window)
	require.NotNil(f.t, scope)
	return window, context.WithValue(context.Background(), application.WindowKey, window), scope.Principal()
}

func (f *admissionFixture) approval(route Route) Binding {
	f.t.Helper()
	pin, release, err := f.epochs.Pin(route)
	require.NoError(f.t, err)
	f.t.Cleanup(release)
	return Binding{
		Route: route, OwnerRevision: "credential-" + route.ConnectionID,
		ProviderID: fixtureAdapter, ProviderGeneration: 7, Fingerprint: "descriptor-fingerprint",
		SourceID: fixtureSource, ProfileID: route.ConnectionID, ProfileRevision: "profile-original",
		Scope: fixtureScope(fixtureNamespace(route)), Modes: []audit.Mode{audit.Mode_RESOURCE},
		Resource: fixtureRef(fixtureNamespace(route)), Epoch: pin, ProviderLife: f.providerLife,
	}
}

func noDisclosure(t *testing.T, state State, r Result) {
	t.Helper()
	encoded, err := json.Marshal(r)
	require.NoError(t, err)
	require.JSONEq(t, `{"state":"`+string(state)+`"}`, string(encoded))
}

func TestEvidenceAdmissionIsolatesWindowsConnectionsAndContinuations(t *testing.T) {
	var sourceDenied atomic.Bool
	sourceDenied.Store(true)
	client := &admissionClient{query: func(_ context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		if q.GetProfileId() == rightRoute().ConnectionID && sourceDenied.Load() {
			return nil, audit.ErrForbidden
		}
		if want := fixtureScope(q.GetResource().GetScope()); !proto.Equal(q.GetScope(), want) {
			return nil, audit.ErrForbidden
		}
		if q.GetSnapshotId() == "" {
			return fixturePage(q, fixtureRow(q, "event-a", q.GetResource()), true), nil
		}
		if q.GetSnapshotId() != "native-snapshot-id" || string(q.GetContinuation()) != "native-position-secret" {
			return nil, audit.ErrResetRequired
		}
		return fixturePage(q, fixtureRow(q, "event-b", q.GetResource()), false), nil
	}}
	f := newAdmissionFixture(t, client, nil, nil)
	_, ctx, principal := f.window(1)
	_, other, otherPrincipal := f.window(2)
	a, b := fixtureRequest(leftRoute()), fixtureRequest(rightRoute())

	noDisclosure(t, StateForbidden, f.service.Read(invocation.HostContext(context.Background()), a))
	noDisclosure(t, StateNotConfigured, f.service.Read(ctx, a))
	require.Zero(t, client.describes.Load())
	require.NoError(t, f.service.Bind(principal, f.approval(leftRoute())))
	require.NoError(t, f.service.Bind(principal, f.approval(rightRoute())))
	require.NoError(t, f.service.Bind(otherPrincipal, f.approval(leftRoute())))

	first := f.service.Read(ctx, a)
	require.Equal(t, StateOK, first.State)
	require.Equal(t, "left", first.Page.Rows[0].GetTarget().GetScope())
	require.Empty(t, first.Page.Rows[0].GetTarget().GetIncarnation(), "address match must not inherit the selected incarnation")
	require.Equal(t, leftRoute(), first.Page.Provenance.Route)
	require.NotEmpty(t, first.Page.Cursor)
	encoded, err := json.Marshal(first)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), "native-position-secret")
	require.NotContains(t, string(encoded), "native-snapshot-id")

	a.Cursor = first.Page.Cursor
	foreign := b
	foreign.Cursor = a.Cursor
	changed := a
	changed.To = changed.To.Add(time.Second)
	peerTarget := b
	peerTarget.Resource = a.Resource
	describes := client.describes.Load()
	noDisclosure(t, StateResetRequired, f.service.Read(other, a))
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, foreign))
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, changed))
	noDisclosure(t, StateForbidden, f.service.Read(ctx, peerTarget))
	require.Equal(t, describes, client.describes.Load(), "foreign approval cannot even probe a profile")
	require.EqualValues(t, 1, client.queries.Load())

	noDisclosure(t, StateForbidden, f.service.Read(ctx, b))
	sourceDenied.Store(false)
	require.NoError(t, f.service.Bind(principal, f.approval(rightRoute())))
	right := f.service.Read(ctx, b)
	require.Equal(t, StateOK, right.State)
	require.Equal(t, "right", right.Page.Rows[0].GetTarget().GetScope())

	f.service.Release(other, a.Cursor)
	second := f.service.Read(ctx, a)
	require.Equal(t, StateOK, second.State)
	require.Equal(t, "event-b", second.Page.Rows[0].GetKey(), "tied page must resume after last authorized key")
	require.Empty(t, second.Page.Cursor)
	f.service.Release(ctx, a.Cursor)
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, a))
}

func TestEvidenceAdmissionRequiresActorGrantAndPerRowEntitlement(t *testing.T) {
	var deniedRow atomic.Uint32
	client := &admissionClient{query: func(_ context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		ref := fixtureRef("left")
		switch deniedRow.Load() {
		case 1:
			ref.Id = "unobserved"
		case 2:
			ref.Scope = "right"
		}
		row := fixtureRow(q, "actor-event", ref)
		row.Actors = []*audit.ActorRef{{Realm: fixtureRealm, Subject: "opaque-actor", Role: audit.ActorRole_AUTHENTICATED}}
		return fixturePage(q, row, true), nil
	}}
	f := newAdmissionFixture(t, client, nil, nil)
	_, ctx, principal := f.window(1)
	binding := f.approval(leftRoute())
	require.NoError(t, f.service.Bind(principal, binding))

	q := fixtureRequest(leftRoute())
	q.Resource = nil
	q.Actor = &audit.ActorRef{Realm: fixtureRealm, Subject: "opaque-actor", Role: audit.ActorRole_AUTHENTICATED}
	noDisclosure(t, StateForbidden, f.service.Read(ctx, q))
	binding.Resource, binding.Modes, binding.ActorRealm = nil, []audit.Mode{audit.Mode_ACTOR_REF}, fixtureRealm
	require.NoError(t, f.service.Bind(principal, binding))
	wrongRealm := q
	wrongRealm.Actor = proto.CloneOf(q.Actor)
	wrongRealm.Actor.Realm = "different-realm"
	noDisclosure(t, StateForbidden, f.service.Read(ctx, wrongRealm))
	require.Zero(t, client.describes.Load())

	allowed := f.service.Read(ctx, q)
	require.Equal(t, StateOK, allowed.State)
	require.Equal(t, "actor-event", allowed.Page.Rows[0].GetKey())

	deniedRow.Store(1)
	noDisclosure(t, StateInvalidEvidence, f.service.Read(ctx, q))
	deniedRow.Store(2)
	noDisclosure(t, StateInvalidEvidence, f.service.Read(ctx, q))
}

func TestEvidenceAdmissionCannotReuseAnApprovalAfterIdenticalReobservation(t *testing.T) {
	client := &admissionClient{query: func(_ context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		return fixturePage(q, fixtureRow(q, "first-event", q.GetResource()), true), nil
	}}
	f := newAdmissionFixture(t, client, nil, nil)
	_, ctx, principal := f.window(1)
	var membership atomic.Uint64
	membership.Store(1)
	pinned := membership.Load()
	b := f.approval(leftRoute())
	b.GuardApprovedTarget = func(context.Context) bool { return membership.Load() == pinned }
	retired := make(chan struct{})
	b.OnRetire = func() { close(retired) }
	require.NoError(t, f.service.Bind(principal, b))
	request := fixtureRequest(leftRoute())
	first := f.service.Read(ctx, request)
	require.Equal(t, StateOK, first.State)
	require.NotEmpty(t, first.Page.Cursor)

	// The current owner's per-read proof still accepts exactly the same
	// reference and incarnation. Only the approval's original receipt retired.
	membership.Store(2)
	request.Cursor = first.Page.Cursor
	describes := client.describes.Load()
	noDisclosure(t, StateRevoked, f.service.Read(ctx, request))
	awaitEvidence(t, retired)
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, request))
	require.Equal(t, describes, client.describes.Load())
	require.EqualValues(t, 1, client.queries.Load())

	b.OnRetire = nil
	reapproved := membership.Load()
	b.GuardApprovedTarget = func(context.Context) bool { return membership.Load() == reapproved }
	require.NoError(t, f.service.Bind(principal, b))
	request.Cursor = ""
	require.Equal(t, StateOK, f.service.Read(ctx, request).State)
}

func TestEvidenceAdmissionDropsAllPositionsAfterNativeSnapshotReset(t *testing.T) {
	client := &admissionClient{query: func(_ context.Context, q *audit.QueryRequest) (*audit.Page, error) {
		switch string(q.GetContinuation()) {
		case "":
			return fixturePage(q, fixtureRow(q, "event-a", q.GetResource()), true), nil
		case "native-position-secret":
			page := fixturePage(q, fixtureRow(q, "event-b", q.GetResource()), true)
			page.Continuation = []byte("native-second-position")
			return page, nil
		case "native-second-position":
			return nil, audit.ErrResetRequired
		default:
			return nil, audit.ErrInvalidRequest
		}
	}}
	f := newAdmissionFixture(t, client, nil, nil)
	_, ctx, principal := f.window(1)
	require.NoError(t, f.service.Bind(principal, f.approval(leftRoute())))
	request := fixtureRequest(leftRoute())
	first := f.service.Read(ctx, request)
	require.Equal(t, StateOK, first.State)
	require.NotEmpty(t, first.Page.Cursor)
	request.Cursor = first.Page.Cursor
	second := f.service.Read(ctx, request)
	require.Equal(t, StateOK, second.State)
	require.NotEmpty(t, second.Page.Cursor)
	request.Cursor = second.Page.Cursor
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, request))

	describes := client.describes.Load()
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, request))
	request.Cursor = first.Page.Cursor
	noDisclosure(t, StateResetRequired, f.service.Read(ctx, request))
	require.Equal(t, describes, client.describes.Load(), "expired chain must not redispatch through any old position")
	require.EqualValues(t, 3, client.queries.Load())
}
