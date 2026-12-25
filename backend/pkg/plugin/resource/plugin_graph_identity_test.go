package resource

import (
	"context"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// A call of a bound service carries what the transport says of its caller and no identity of the host's: each method makes that identity of it itself, or the boundary refuses the call in the running application, whatever a
// test that sets the identity by hand sees. So every method of the graph's services is called here with what a native window and what a browser page send.
func TestEveryGraphCallIsAnsweredWithWhatTheTransportSaysOfItsCaller(t *testing.T) {
	for name, transport := range map[string]func() (hostWindowRealm, context.Context, bool){
		"a native window": func() (hostWindowRealm, context.Context, bool) {
			host := newHostWindowRealm()
			return host, invocation.WithNativeWindowID(context.WithValue(context.Background(), application.WindowKey, host.window), host.window.ID()), true
		},
		// A browser page is no window that the host made: it is told no link, and so it has no handle to open.
		"a browser page": func() (hostWindowRealm, context.Context, bool) {
			pages := &graphPages{open: make(map[string]application.Window)}
			realm := invocation.NewWindowRealm(nil, invocation.WithPageSweep(pages.window, time.Hour))
			page := &graphPageWindow{Window: nil, id: 3, client: "browser"}
			pages.set(page.client, page)
			host := hostWindowRealm{AuthenticatedWindows: invocation.NewAuthenticatedWindows(realm), window: page}
			return host, invocation.WithPage(context.WithValue(context.Background(), application.WindowKey, application.Window(page)), page.client), false
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				host, ctx, own := transport()
				_, reads := pluginGraphRigOver(t, host)
				rows := reads.rows("p1")
				for method, row := range rows {
					_, pageErr := row.page(ctx, PluginGraphCaller{Plugin: "p1"})
					require.NoError(t, pageErr, "%s of the page's service", method)
					_, windowErr := row.window(ctx)
					require.NoError(t, windowErr, "%s of the window's service", method)
				}
				caller, request := contribution(reads.busy, "p1")
				got, err := reads.service.Contribution(ctx, caller, request)
				if own {
					require.NoError(t, err, "Contribution")
					require.Len(t, got.Asks[0].Nodes, 1)
					_, openErr := reads.service.Open(ctx, PluginGraphCaller{Plugin: "p1"}, got.Asks[0].Nodes[0].Resource.Handle)
					require.NoError(t, openErr, "Open")
				} else {
					require.Equal(t, "FORBIDDEN", classOf(err), "Contribution: %v", err)
					_, openErr := reads.service.Open(ctx, PluginGraphCaller{Plugin: "p1"}, "a handle")
					require.ErrorContains(t, openErr, "person's own window", "Open")
				}
				require.Equal(t, reflect.TypeOf(reads.service).NumMethod(), len(rows)+2, "every method of the page's service is called")
			})
		})
	}
}
