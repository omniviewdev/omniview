package actions

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const wailsTestBorrowedJSON = `{"route":{"connection":"cluster"},"action":"mark","input":{"kind":"map","value":{}},` +
	`"expectedDescriptor":{"id":"mark","label":"Mark","description":"","icon":"","scope":"connection","streaming":false,"effect":"write","connectionOwner":"owner"}}`

// borrowRunController says how the service handed a run on: marked as of a borrowed connection, or not.
type borrowRunController struct {
	wailsLaneController
	marked []bool
	listed []string
}

func (c *borrowRunController) Action(ctx context.Context, _ string, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
	c.marked = append(c.marked, borrowedRoute(ctx))
	return resourcev2.Value{Kind: "null"}, nil
}

func (c *borrowRunController) GetBorrowedActions(_ context.Context, plugin, owner string, route resourcev2.AccessRoute) ([]sdkaction.Descriptor, error) {
	c.listed = append(c.listed, plugin+" on "+owner+" "+route.Connection)
	return []sdkaction.Descriptor{}, nil
}

// Only a window that the host made lists and runs a borrowed action: the question about it is put in the host's own window,
// which a page of a browser does not see.
func TestOnlyTheHostsOwnWindowRunsABorrowedAction(t *testing.T) {
	controller := &borrowRunController{}
	native, window, _ := newWailsLaneFixture(t, controller)
	page := &wailsTestPage{id: 9, client: "browser-document"}
	realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(func(string) application.Window { return page }, 1<<40))
	browser := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.client)
	remote := NewService(controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
	route := CatalogRoute{Connection: "cluster", Owner: "owner"}

	_, err := native.Run(window, "guest", laneUnary, wailsTestBorrowedJSON)
	require.NoError(t, err)
	require.Equal(t, []bool{true}, controller.marked)
	listed, err := native.ListPinned(window, "guest", route, "")
	require.NoError(t, err)
	require.Equal(t, "[]", listed)
	require.Equal(t, []string{"guest on owner cluster"}, controller.listed)

	_, err = remote.Run(browser, "guest", laneUnary, wailsTestBorrowedJSON)
	requireActionBindingCode(t, err, "FORBIDDEN")
	listed, err = remote.ListPinned(browser, "guest", route, "")
	require.NoError(t, err)
	require.Equal(t, "[]", listed)
	require.Len(t, controller.marked, 1, "a browser page's run reached the hub")
	require.Len(t, controller.listed, 1)

	// A run of an action that borrows nothing is as it was, from either.
	_, err = remote.Run(browser, "guest", laneUnary, wailsTestActionJSON)
	require.NoError(t, err)
	require.Equal(t, []bool{true, false}, controller.marked)
}
