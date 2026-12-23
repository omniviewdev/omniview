package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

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
		send := func() {
			t.Helper()
			facts++
			_, err := f.ctrl.acceptMetadata("p1", state, answerEvent("conn-1", strconv.Itoa(facts), serverVersion("v1.30.1")))
			require.NoError(t, err)
			synctest.Wait()
		}
		// Facts, and then the time the host leaves between two reads.
		publish := func() {
			t.Helper()
			send()
			time.Sleep(time.Minute)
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
		send()
		send()
		send()
		assert.Equal(t, before+1, reads.Load(), "one read of a connection is under way at a time")
		close(held)
		time.Sleep(time.Minute)
		assert.Equal(t, before+2, reads.Load(), "and what asked during it is answered by one more")

		held, before = nil, reads.Load()
		for range 100 {
			send()
			time.Sleep(10 * time.Millisecond)
		}
		assert.LessOrEqual(t, reads.Load(), before+2, "a second is left between the reads of a connection")
		asked := reads.Load()
		time.Sleep(time.Minute)
		assert.Equal(t, asked+1, reads.Load(), "and the last request is answered")
	})
}

// What a window is told last is what its next recheck is compared with, however it was told.
func TestARevisionThatGoesBackIsToldAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", nil))
		resolve := func() {
			t.Helper()
			_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
				Route: resourcev2.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: resourcev2.QueryScope{},
			})
			require.NoError(t, err)
		}
		first := f.catalog(t).Revision
		resolve()
		f.revision = "r2"
		resolve()
		synctest.Wait()
		require.Len(t, f.window.heard(&f.window.revisions), 1)

		f.revision = "r1"
		_, err := f.ctrl.acceptMetadata("p1", f.ctrl.plugins["p1"], answerEvent("conn-1", "1", serverVersion("v1.30.1")))
		require.NoError(t, err)
		synctest.Wait()

		want, err := json.Marshal(CatalogRevisionChange{PluginID: "p1", ConnectionID: "conn-1", Revision: first})
		require.NoError(t, err)
		events := f.window.heard(&f.window.revisions)
		require.Len(t, events, 2)
		assert.Equal(t, string(want), events[1])
	})
}
