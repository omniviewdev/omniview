package resource

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestAdmitReferencePinsMetadataWithoutGetAndKeepsRequestLifetime(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Revision = "utility-admission"
		catalog.Types[0].Capabilities = nil
		return catalog, nil
	})
	var targets []invocation.Target
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		require.Equal(t, "exec.CreateSession", operation)
		targets = append(targets, target)
		return nil
	}))
	parent, cancel := context.WithCancel(testInvocationContext())
	defer cancel()
	ctx, err := ctrl.AdmitReference(parent, "exec.CreateSession", "p1", input.Route, input.Reference)
	require.NoError(t, err)
	require.NoError(t, ctx.Err(), "temporary catalog cleanup must not cancel utility admission")
	_, ok := resourcev2.CatalogRevisionFromContext(ctx)
	require.True(t, ok)
	require.Len(t, targets, 2)
	require.NotEmpty(t, targets[1].Scope["query-scope"])
	request, ok := invocation.FromContext(ctx)
	require.True(t, ok)
	require.Equal(t, "exec.CreateSession", request.Operation())
	require.Equal(t, input.Reference.Address.ID, request.Target().Object)
	cancel()
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

func TestAdmitReferenceDerivedScopeDenialStopsUtilityAdmission(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, target invocation.Target) error {
		require.Equal(t, "logs.CreateSession", operation)
		if target.Scope["query-scope"] != "" {
			return errors.New("derived scope denied")
		}
		return nil
	}))
	_, err := ctrl.AdmitReference(testInvocationContext(), "logs.CreateSession", "p1", input.Route, input.Reference)
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
}

func TestAdmitReferenceRejectsUnknownOperationAndUntrustedContext(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	_, err := ctrl.AdmitReference(testInvocationContext(), "resource.Get", "p1", resourcev2.AccessRoute{}, resourcev2.ResourceReference{})
	require.Error(t, err)
	_, err = ctrl.AdmitReference(context.Background(), "metric.Query", "p1", resourcev2.AccessRoute{}, resourcev2.ResourceReference{})
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)
}

// The signal service admits each reference of a read as its own operation, which the host's policy is asked about.
func TestAdmitReferenceAdmitsASignalRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		return canonicalTestCatalog("p1", "box"), nil
	})
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "box", "restart")
	var operations []string
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, operation string, _ invocation.Target) error {
		operations = append(operations, operation)
		return nil
	}))

	_, err := ctrl.AdmitReference(testInvocationContext(), "signals.Read", "p1", input.Route, input.Reference)

	require.NoError(t, err)
	require.Equal(t, []string{"signals.Read", "signals.Read"}, operations)
}

// A caller that reads after it admitted asks whether what admitted the reference is still there: the same run of the plugin, with the same source behind the route.
// A caller that keeps an admitted context lets go of what its batch read, since the context holds the batch for as long as it lives.
func TestAReleasedAdmissionBatchKeepsNoCatalog(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	var reads atomic.Int32
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		reads.Add(1)
		return canonicalTestCatalog("p1", "box"), nil
	})
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "box", "restart")
	// admit says how often the catalog was read for an admission in the batch.
	admit := func(batch context.Context) int32 {
		t.Helper()
		before := reads.Load()
		admitted, err := ctrl.AdmitReference(batch, "signals.Read", "p1", input.Route, input.Reference)
		require.NoError(t, err)
		require.NoError(t, ctrl.ReferenceCurrent(admitted))
		return reads.Load() - before
	}

	batch, release := WithReleasableAdmissionBatch(testInvocationContext())
	require.Positive(t, admit(batch))
	require.Zero(t, admit(batch), "the batch shares what it read")
	release()
	require.Positive(t, admit(batch), "the batch still holds the catalog")

	others := WithAdmissionBatch(testInvocationContext())
	within, releaseWithin := WithReleasableAdmissionBatch(others)
	require.Positive(t, admit(within))
	releaseWithin()
	require.Zero(t, admit(others), "a batch that another made is that one's to let go")
}

func TestAnAdmittedReferenceStopsBeingCurrent(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	// start is a run of the plugin.
	start := func() {
		provider := &mockProvider{}
		registerActionTestPlugin(ctrl, "p1", provider)
		provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return canonicalTestCatalog("p1", "box"), nil
		})
	}
	admit := func() context.Context {
		t.Helper()
		input := admittedActionRequest(t, ctrl, "p1", "conn-1", "box", "restart")
		admitted, err := ctrl.AdmitReference(testInvocationContext(), "signals.Read", "p1", input.Route, input.Reference)
		require.NoError(t, err)
		require.NoError(t, ctrl.ReferenceCurrent(admitted))
		return admitted
	}

	start()
	beforeRetirement := admit()
	ctrl.pluginsMu.Lock()
	err := ctrl.invalidateSourceRoutesLocked("p1", []string{"conn-1"}, false)
	ctrl.pluginsMu.Unlock()
	require.NoError(t, err)
	require.Error(t, ctrl.ReferenceCurrent(beforeRetirement), "the route's source was retired")

	start()
	beforeRestart := admit()
	start()
	require.Error(t, ctrl.ReferenceCurrent(beforeRestart), "the plugin started again")

	require.Error(t, ctrl.ReferenceCurrent(testInvocationContext()), "nothing was admitted")
}

func TestAdmitReferenceBoundsAcceptedCatalogRevision(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Revision = strings.Repeat("r", resourcev2.MaxCatalogRevisionBytes+1)
		return catalog, nil
	})
	ctx, err := ctrl.AdmitReference(testInvocationContext(), "metric.Query", "p1", input.Route, input.Reference)
	require.NoError(t, err)
	revision, ok := resourcev2.CatalogRevisionFromContext(ctx)
	require.True(t, ok)
	require.NotEmpty(t, revision)
	require.LessOrEqual(t, len(revision), resourcev2.MaxCatalogRevisionBytes)
}

func TestAdmitReferenceDistinguishesProviderMismatchFromRetiredAuthority(t *testing.T) {
	for _, mismatch := range []struct {
		name   string
		code   string
		mutate func(*resourcev2.ResourceReference)
	}{
		{name: "provider", code: "INVALID_REQUEST", mutate: func(reference *resourcev2.ResourceReference) { reference.Address.Provider = "other-provider" }},
		{name: "authority", code: "RESET_REQUIRED", mutate: func(reference *resourcev2.ResourceReference) { reference.Address.Authority += "-retired" }},
	} {
		// A reference judged against a catalog an earlier admission of the same
		// batch acquired must be classified like one that acquired its own.
		for _, shared := range []bool{false, true} {
			name := mismatch.name
			if shared {
				name += "/shared batch catalog"
			}
			t.Run(name, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				provider := &mockProvider{}
				registerActionTestPlugin(ctrl, "p1", provider)
				input := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
				acquire := provider.currentCatalog()
				catalogCalls := 0
				provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					catalogCalls++
					return acquire(ctx, request)
				})
				ctx := testInvocationContext()
				if shared {
					ctx = WithAdmissionBatch(ctx)
					_, err := ctrl.AdmitReference(ctx, "exec.CreateSession", "p1", input.Route, input.Reference)
					require.NoError(t, err)
				}
				mismatch.mutate(&input.Reference)
				_, err := ctrl.AdmitReference(ctx, "exec.CreateSession", "p1", input.Route, input.Reference)
				require.Error(t, err)
				require.Equal(t, mismatch.code, requireAppError(t, err).Code)
				require.Equal(t, 1, catalogCalls, "one catalog acquisition serves the whole pass")
			})
		}
	}
}

func TestAdmitReferenceBatchSharesCatalogButAuthorizesEveryReference(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	catalogCalls := 0
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalogCalls++
		return canonicalTestCatalog("p1", "pods"), nil
	})
	authorized := 0
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		authorized++
		if target.Object == "denied" {
			return errors.New("denied")
		}
		return nil
	}))
	reference := func(id string) resourcev2.ResourceReference {
		ref := input.Reference
		ref.Address.ID = id
		return ref
	}
	batch := WithAdmissionBatch(testInvocationContext())
	var last context.Context
	for _, id := range []string{"a", "b", "c", "d"} {
		ctx, err := ctrl.AdmitReference(batch, "metric.Query", "p1", input.Route, reference(id))
		require.NoError(t, err)
		last = ctx
	}
	require.Equal(t, 1, catalogCalls, "catalog is acquired once per batch and type")
	require.Equal(t, 8, authorized, "every reference is admitted and reauthorized individually")

	_, err := ctrl.AdmitReference(batch, "metric.Query", "p1", input.Route, reference("denied"))
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", requireAppError(t, err).Code)

	stale := reference("e")
	stale.Address.Authority += "-retired"
	_, err = ctrl.AdmitReference(batch, "metric.Query", "p1", input.Route, stale)
	require.Error(t, err)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code, "shared authority still rejects a stale reference")
	require.Equal(t, 1, catalogCalls)

	// The admitted context must not carry the batch into delivery-time admissions.
	_, err = ctrl.AdmitReference(last, "metric.Query", "p1", input.Route, reference("f"))
	require.NoError(t, err)
	require.Equal(t, 2, catalogCalls, "a context returned from admission starts a new catalog acquisition")

	// A concurrent catalog observation can retire authority without replacing
	// the plugin process or advancing the connection epoch.
	ctrl.finite.mu.Lock()
	resolver := ctrl.finite.authorities["p1"]
	ctrl.finite.mu.Unlock()
	_, err = resolver.ObserveCatalog("p1", input.Route.Connection, authorityTestCatalog("p1", nil))
	require.NoError(t, err)
	_, err = ctrl.AdmitReference(batch, "metric.Query", "p1", input.Route, reference("g"))
	require.Error(t, err)
	require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
}

// The authority of a route ends with the process of its plugin, so a forward of a person that is started again names one that is retired.
func TestAReferenceIsTakenAnewForTheNextProcessOfItsPlugin(t *testing.T) {
	hint := func(id string) *resourcev2.NativeAuthorityHint {
		return &resourcev2.NativeAuthorityHint{Scheme: "cluster", ID: id, Continuity: resourcev2.ContinuityConnectionLocal}
	}
	for name, tc := range map[string]struct {
		was, now *resourcev2.NativeAuthorityHint
		moved    bool
	}{
		"the same system":          {hint("one"), hint("one"), false},
		"another system":           {hint("one"), hint("two"), true},
		"one that is not said":     {nil, nil, false},
		"one that is said no more": {hint("one"), nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			run := func(said *resourcev2.NativeAuthorityHint) *controller {
				ctrl, _ := newTestControllerWithEmitter(t)
				provider := &mockProvider{}
				registerActionTestPlugin(ctrl, "p1", provider)
				provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
					catalog := canonicalTestCatalog("p1", "pods")
					catalog.Types[0].NativeAuthorityHint = said
					return catalog, nil
				})
				return ctrl
			}
			admit := func(ctrl *controller, ctx context.Context, input resourcev2.ActionRequest) (AdmittedReference, error) {
				ctx, err := ctrl.AdmitReference(ctx, "networker.StartResourcePortForwardingSession", "p1", input.Route, input.Reference)
				admitted, _ := AdmittedReferenceOf(ctx)
				return admitted, err
			}
			before := run(tc.was)
			input := admittedActionRequest(t, before, "p1", "conn-1", "pods", "restart")
			uid := "uid-1"
			input.Reference.Incarnation = &uid
			first, err := admit(before, testInvocationContext(), input)
			require.NoError(t, err)
			require.Equal(t, input.Reference, first.Reference)

			after := run(tc.now)
			after.pluginStoreFn = before.pluginStoreFn
			after.plugins["p1"].borrowableStarts = map[string]uint64{"conn-1": after.plugins["p1"].sourceEpoch["conn-1"]}
			_, err = admit(after, testInvocationContext(), input)
			require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code, "what nobody starts again stays refused")

			var asked []string
			after.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
				asked = append(asked, target.Scope["authority"])
				return nil
			}))
			again, err := admit(after, RenewReference(testInvocationContext(), first), input)
			require.Equal(t, tc.moved, after.targetMoved("p1", "conn-1"), "the notice of a move")
			if tc.moved {
				require.Equal(t, "CONFLICT", requireAppError(t, err).Code)
				return
			}
			require.NoError(t, err)
			require.NotEqual(t, input.Reference.Address.Authority, again.Reference.Address.Authority)
			same := again.Reference
			same.Address.Authority = input.Reference.Address.Authority
			require.Equal(t, input.Reference, same, "the same object, by its uid too")
			require.Equal(t, again.Reference.Address.Authority, asked[len(asked)-1], "the policy is asked about the one that is used")
			require.Equal(t, again.Reference.Address.Authority, asked[len(asked)-2])
			require.Equal(t, first.System, again.System, "what was said is what the next one is compared with")
		})
	}
}

// The words of a move belong to the notice that a person answers. A connection that is not started has none.
func TestAnotherSystemIsSaidOnlyWithTheNoticeOfTheMove(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	provider := &mockProvider{}
	registerActionTestPlugin(ctrl, "p1", provider)
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("p1", "pods")
		catalog.Types[0].NativeAuthorityHint = &resourcev2.NativeAuthorityHint{Scheme: "cluster", ID: "two", Continuity: resourcev2.ContinuityConnectionLocal}
		return catalog, nil
	})
	input := admittedActionRequest(t, ctrl, "p1", "conn-1", "pods", "restart")
	was := AdmittedReference{Reference: input.Reference, System: resourcev2.NativeAuthorityHint{Scheme: "cluster", ID: "one", Continuity: resourcev2.ContinuityConnectionLocal}}
	for _, started := range []bool{false, true} {
		if started {
			ctrl.plugins["p1"].borrowableStarts = map[string]uint64{"conn-1": ctrl.plugins["p1"].sourceEpoch["conn-1"]}
		}
		_, err := ctrl.AdmitReference(RenewReference(testInvocationContext(), was), "networker.StartResourcePortForwardingSession", "p1", input.Route, input.Reference)
		require.Equal(t, started, ctrl.targetMoved("p1", "conn-1"))
		want := "RESET_REQUIRED"
		if started {
			want = "CONFLICT"
		}
		require.Equal(t, want, requireAppError(t, err).Code)
	}
}
