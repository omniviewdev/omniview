package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The catalog of a plugin after the question: the same, with another type, or with another definition of the one asked about.
const (
	catalogAsAsked = iota
	catalogWithAnother
	catalogDefinedAnew
	catalogReplaced
)

func catalogMovedAfterwards(provider *mockProvider) *atomic.Int32 {
	var now atomic.Int32
	provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		catalog := canonicalTestCatalog("native", "pods")
		switch now.Load() {
		case catalogWithAnother:
			catalog.Revision = "with-another"
			catalog.Types = append(catalog.Types, canonicalTestCatalog("native", "widgets").Types...)
		case catalogDefinedAnew:
			catalog.Revision = "anew"
			catalog.Types[0].DisplayName = "Other pods"
		case catalogReplaced:
			catalog.Revision = "replaced"
			catalog.Types[0].IdentityDimensions = []resourcev2.Dimension{{Name: "namespace", AllowEmpty: false}}
		}
		return catalog, nil
	})
	return &now
}

func TestAYesInTheAppHoldsWhileTheTypeIsTheSame(t *testing.T) {
	for name, tc := range map[string]struct {
		now  int32
		sent int32
	}{"another type was added": {catalogWithAnother, 2}, "its type is defined anew": {catalogDefinedAnew, 0}, "its type is another of the same name": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _ := newTestControllerWithEmitter(t)
				newTestActionRecorder(t, ctrl)
				provider := finiteTestProvider("native")
				var sent atomic.Int32
				provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
					return batchDeleteRecord(req), nil
				}
				provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
					sent.Add(1)
					return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
				}
				now := catalogMovedAfterwards(provider)
				registerMockPlugin(ctrl, "p1", provider)
				ask, yes := deleteDialog(t, ctrl, "one", "two")
				asked := ask()
				now.Store(tc.now)
				result, err := yes(asked)
				require.Equal(t, tc.sent, sent.Load(), "%+v %v", result.Delete, err)
				ctrl.StopConsent()
			})
		})
	}
}

func TestAYesInTheHostsWindowHoldsWhileTheTypeIsTheSame(t *testing.T) {
	for name, tc := range map[string]struct {
		now  int32
		sent int32
	}{"another type was added": {catalogWithAnother, 1}, "its type is defined anew": {catalogDefinedAnew, 0}, "its type is another of the same name": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			ctrl, _ := newTestControllerWithEmitter(t)
			newTestActionRecorder(t, ctrl)
			provider := finiteTestProvider("native")
			var sent atomic.Int32
			var under string
			native := provider.MutateFunc
			provider.MutateFunc = func(ctx context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
				under, _ = resourcev2.CatalogRevisionFromContext(ctx)
				sent.Add(1)
				return native(ctx, req)
			}
			now := catalogMovedAfterwards(provider)
			registerMockPlugin(ctrl, "p1", provider)
			request := deleteConsentRequest(t, ctrl)
			presented, approve := holdDeleteConsent(ctrl)
			done := make(chan error, 1)
			go func() {
				_, err := ctrl.Mutate(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "p1", request)
				done <- err
			}()
			waitForDeleteConsent(t, presented)
			now.Store(tc.now)
			close(approve)
			err := waitForDeleteConsent(t, done)
			require.Equal(t, tc.sent, sent.Load(), "%v", err)
			if tc.sent == 0 {
				require.Equal(t, "RESET_REQUIRED", requireAppError(t, err).Code)
				return
			}
			require.NoError(t, err)
			current, err := ctrl.Catalog(testInvocationContext(), "p1", resourcev2.CatalogRequest{Route: request.Route})
			require.NoError(t, err)
			require.Equal(t, current.Revision, under, "sent under the catalog that offers it now")
		})
	}
}

func TestAYesToAnApplyHoldsWhileTheTypeIsTheSame(t *testing.T) {
	for name, tc := range map[string]struct {
		now  int32
		sent int
	}{"another type was added": {catalogWithAnother, 1}, "its type is defined anew": {catalogDefinedAnew, 0}, "its type is another of the same name": {catalogReplaced, 0}} {
		t.Run(name, func(t *testing.T) {
			f := newApplyFixture(t)
			now := catalogMovedAfterwards(f.provider)
			f.onAsk = func() { now.Store(tc.now) }
			_, err := f.ctrl.RunApply(applyWindow(t), "p1", f.request(t, "r1", nil))
			require.Len(t, f.asked, 1)
			require.Len(t, f.mutations, tc.sent, "%v", err)
			require.Equal(t, tc.sent == 0, err != nil)
		})
	}
}

func TestADeleteOfSeveralGoesOnWhenAnotherTypeIsAdded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		newTestActionRecorder(t, ctrl)
		provider := finiteTestProvider("native")
		now := catalogMovedAfterwards(provider)
		var sent atomic.Int32
		provider.GetFunc = func(_ context.Context, req resourcev2.GetRequest) (resourcev2.Record, error) {
			return batchDeleteRecord(req), nil
		}
		provider.MutateFunc = func(_ context.Context, req resourcev2.MutationRequest) (resourcev2.Record, error) {
			sent.Add(1)
			now.Store(catalogWithAnother)
			return batchDeleteRecord(resourcev2.GetRequest{Route: req.Route, Reference: req.Reference, Representation: "native"}), nil
		}
		registerMockPlugin(ctrl, "p1", provider)
		ask, yes := deleteDialog(t, ctrl, "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve")
		result, err := yes(ask())
		require.NoError(t, err)
		require.EqualValues(t, 12, sent.Load(), "%+v", result.Delete)
		ctrl.StopConsent()
	})
}
