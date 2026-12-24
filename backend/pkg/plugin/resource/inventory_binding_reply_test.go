package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestObservedResourceRepliesDoNotCrossBrowserSocketReplacement(t *testing.T) {
	for _, operation := range []string{observedSearchOperation, observedResolveOperation} {
		t.Run(operation, func(t *testing.T) {
			ctrl, _, provider, target := sourceTestFixture(t)
			old := &inventoryBindingPage{inventoryBindingWindow: inventoryBindingWindow{id: 1}, client: "browser"}
			replacement := &inventoryBindingPage{inventoryBindingWindow: inventoryBindingWindow{id: 2}, client: old.client}
			var current application.Window = old
			realm := invocation.NewWindowRealm(ctrl.RetireSourceOwner, invocation.WithPageSweep(func(string) application.Window { return current }, time.Hour))
			service := NewObservedResourceSearch(ctrl, invocation.NewAuthenticatedWindows(realm))
			ctx := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, old), old.client)
			record := sourceTestRecord(target.Target, "Cart", "uid-1")
			observeActivationRecord(t, ctrl, provider, realm.ScopeForWindow(old), target, record)
			query := ObservedResourceScope{}
			initial, err := service.SearchObservedResources(ctx, "cart", 1, query)
			require.NoError(t, err)
			require.Len(t, initial.Hits, 1)

			if operation == observedSearchOperation {
				ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(_ invocation.Principal, op string, _ invocation.Target) error {
					if op == operation {
						current = replacement
					}
					return nil
				}))
				response, searchErr := service.SearchObservedResources(ctx, "cart", 1, query)
				require.Error(t, searchErr)
				require.Empty(t, response.Hits, "an old socket must not receive names before the realm sweeps it")
			} else {
				provider.GetFunc = func(context.Context, resourcev2.GetRequest) (resourcev2.Record, error) {
					current = replacement
					return record, nil
				}
				response, resolveErr := service.ResolveObservedResource(ctx, initial.Hits[0].Handle)
				require.Error(t, resolveErr)
				require.Empty(t, response.Reference.Address.ID, "an exact Get may finish, but a replaced socket cannot use its reply")
			}
			require.Same(t, replacement, current, "the actual socket changed while the request ran")
		})
	}
}
