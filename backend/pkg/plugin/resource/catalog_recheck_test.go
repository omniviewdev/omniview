package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A window that only holds a catalog is read by nothing else: no search, no list, no check. The facts that a plugin
// publishes of the connection, which it does when the catalog changes, are what the host reads the catalog again by.
func TestFactsOfAnIdleConnectionTellItsWindowsTheNewRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", nil))
		var reads atomic.Int64
		var held chan struct{}
		serve := f.provider.CatalogFunc
		f.provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			reads.Add(1)
			if held != nil {
				<-held
			}
			return serve(ctx, request)
		}
		state := f.ctrl.plugins["p1"]
		facts := 0
		publish := func() {
			t.Helper()
			facts++
			_, err := f.ctrl.acceptMetadata("p1", state, answerEvent("conn-1", strconv.Itoa(facts), serverVersion("v1.30.1")))
			require.NoError(t, err)
			synctest.Wait()
		}
		told := func() []string {
			synctest.Wait()
			return f.window.heard(&f.window.revisions)
		}

		publish()
		assert.Zero(t, reads.Load(), "no window holds the catalog")

		f.catalog(t)
		publish()
		assert.Empty(t, told(), "the revision is the one the window was served")

		f.revision = "r2"
		publish()
		events := told()
		require.Len(t, events, 1)
		want, err := json.Marshal(CatalogRevisionChange{PluginID: "p1", ConnectionID: "conn-1", Revision: f.catalog(t).Revision})
		require.NoError(t, err)
		assert.Equal(t, string(want), events[0])
		publish()
		assert.Len(t, told(), 1, "a revision is told once")

		before := reads.Load()
		held = make(chan struct{})
		publish()
		publish()
		publish()
		assert.Equal(t, before+1, reads.Load(), "one read of a connection is under way at a time")
		close(held)
		synctest.Wait()
		assert.Equal(t, before+2, reads.Load(), "and what asked during it is answered by one more")
	})
}
