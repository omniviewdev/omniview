package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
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
		var held atomic.Pointer[chan struct{}]
		serve := f.provider.CatalogFunc
		f.provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			reads.Add(1)
			if block := held.Load(); block != nil {
				<-*block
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
		block := make(chan struct{})
		held.Store(&block)
		send()
		send()
		send()
		assert.Equal(t, before+1, reads.Load(), "one read of a connection is under way at a time")
		close(block)
		time.Sleep(time.Minute)
		assert.Equal(t, before+2, reads.Load(), "and what asked during it is answered by one more")

		held.Store(nil)
		before = reads.Load()
		for range 95 {
			send()
			time.Sleep(10 * time.Millisecond)
		}
		assert.LessOrEqual(t, reads.Load(), before+2, "a second is left between the reads of a connection")
		asked := reads.Load()
		time.Sleep(time.Minute)
		assert.Equal(t, asked+1, reads.Load(), "and the last request is answered")
	})
}

// The reads that a window does not ask for: none for a connection that is removed, one more after the first read of a
// catalog that facts arrived during, none after the plugin's life ends, and no second word of a revision told already.
func TestWhenTheHostRechecksACatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", nil))
		var reads atomic.Int64
		var held atomic.Pointer[chan struct{}]
		serve := f.provider.CatalogFunc
		f.provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := serve(ctx, request)
			reads.Add(1)
			if block := held.Swap(nil); block != nil {
				<-*block
			}
			return catalog, err
		}
		state := f.ctrl.plugins["p1"]
		facts := 0
		send := func(removed bool) {
			t.Helper()
			facts++
			event := answerEvent("conn-1", strconv.Itoa(facts), serverVersion("v1.30.1"))
			if removed {
				event.Removed = true
				event.Snapshot.Entries = map[string]resourcev2.ConnectionMetadataEntry{}
			}
			_, err := f.ctrl.acceptMetadata("p1", state, event)
			require.NoError(t, err)
			synctest.Wait()
		}
		told := func() int {
			synctest.Wait()
			return len(f.window.heard(&f.window.revisions))
		}

		// Facts arrive while the first window's first read is on its way, with the catalog changed under it.
		block := make(chan struct{})
		held.Store(&block)
		var first sync.WaitGroup
		first.Go(func() { f.catalog(t) })
		synctest.Wait()
		f.revision = "r2"
		send(false)
		close(block)
		first.Wait()
		time.Sleep(time.Minute)
		assert.Equal(t, 1, told(), "the window learns what it missed")

		// A revision told by a recheck is not told again by the binding of it.
		_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
			Route: resourcev2.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: resourcev2.QueryScope{},
		})
		require.NoError(t, err)
		f.revision = "r3"
		send(false)
		time.Sleep(time.Minute)
		require.Equal(t, 2, told())
		_, err = f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
			Route: resourcev2.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: resourcev2.QueryScope{},
		})
		require.NoError(t, err)
		assert.Equal(t, 2, told(), "with the search on a change is told once")

		before := reads.Load()
		send(true)
		assert.Equal(t, before, reads.Load(), "a removed connection is not read")

		f.ctrl.forgetPresentations("p1", "conn-1")
		f.ctrl.presentationMu.Lock()
		record := f.ctrl.hintRoutes[schemaRoute{pluginID: "p1", connection: "conn-1"}]
		assert.True(t, record == nil || record.served == "", "what was told is forgotten with the catalog")
		f.ctrl.presentationMu.Unlock()

		f.catalog(t)
		life, end := context.WithCancel(t.Context())
		block = make(chan struct{})
		held.Store(&block)
		before = reads.Load()
		go f.ctrl.recheckCatalog(life, "p1", "conn-1")
		synctest.Wait()
		f.ctrl.recheckCatalog(life, "p1", "conn-1")
		end()
		close(block)
		time.Sleep(time.Minute)
		assert.Equal(t, before+1, reads.Load(), "nothing is read for a plugin whose life ended")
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
