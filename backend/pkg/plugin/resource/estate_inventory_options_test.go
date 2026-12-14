package resource

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestEstateInventoryOptionsControlProviderWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts EstateInventoryOptions
	}{
		{name: "serial small pages", opts: EstateInventoryOptions{Workers: 1, PageSize: 19, PagePace: 40 * time.Millisecond}},
		{name: "two lanes", opts: EstateInventoryOptions{Workers: 2, PageSize: 53, PagePace: 65 * time.Millisecond}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkEstateInventoryDispatch(t, tc.opts) })
		})
	}
}

func checkEstateInventoryDispatch(t *testing.T, opts EstateInventoryOptions) {
	t.Helper()
	routes := []string{"one", "two", "three"}
	ctrl, provider := estateTestProvider(t, routes...)
	estateTestStart(t, ctrl, routes...)
	release := make(chan struct{})
	entered := make(chan struct{}, len(routes))
	type reply struct {
		at        time.Time
		route     string
		pageSize  uint32
		continued bool
	}
	completed := make(chan reply, 2*len(routes))
	provider.EnumerateFunc = func(ctx context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
		var next *string
		name := "second"
		if req.Cursor == nil {
			select {
			case entered <- struct{}{}:
			case <-ctx.Done():
				return resourcev2.SourcePage{}, ctx.Err()
			}
			select {
			case <-release:
			case <-ctx.Done():
				return resourcev2.SourcePage{}, ctx.Err()
			}
			next = new("continue")
			name = "first"
		}
		select {
		case completed <- reply{at: time.Now(), route: req.Target.Route.Connection, pageSize: req.PageSize, continued: req.Cursor != nil}:
		case <-ctx.Done():
			return resourcev2.SourcePage{}, ctx.Err()
		}
		return estateTestPage(req, name, next), nil
	}
	inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()), opts)
	defer inv.Close()
	owner := invocation.NewScope(invocation.KindWindow)
	_, err := inv.Attach(owner.Context(t.Context()))
	require.NoError(t, err)
	time.Sleep(time.Second)
	synctest.Wait()
	require.Len(t, entered, opts.Workers, "workers in provider requests before any can return")
	close(release)

	estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == len(routes) })
	require.Len(t, completed, 2*len(routes))
	first := make(map[string]time.Time, len(routes))
	for range 2 * len(routes) {
		result := <-completed
		require.EqualValues(t, opts.PageSize, result.pageSize)
		if result.continued {
			previous, ok := first[result.route]
			require.True(t, ok)
			require.GreaterOrEqual(t, result.at.Sub(previous), opts.PagePace)
		} else {
			first[result.route] = result.at
		}
	}
}
