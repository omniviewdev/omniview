package toolcatalog

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A caller may release a hold while it holds a lock that a subscriber takes: the entries are gone when release returns, and
// the subscribers are told apart from the caller.
func TestReleaseReturnsWhileASubscriberWaitsForTheCallersLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		b := New(Options{Source: source})
		release := held(t, b)
		require.NotEmpty(t, resourceEntries(b.Snapshot()))
		// A channel stands for the lock: a wait for it is one that the test can see.
		lock := make(chan struct{}, 1)
		var told []Snapshot
		b.Subscribe(func(s Snapshot) {
			lock <- struct{}{}
			told = append(told, s)
			<-lock
		})
		lock <- struct{}{}

		released := make(chan struct{})
		go func() {
			release()
			close(released)
		}()
		synctest.Wait()

		select {
		case <-released:
		default:
			t.Error("release waits for a subscriber")
		}
		assert.Empty(t, resourceEntries(b.Snapshot()))
		assert.False(t, b.Snapshot().ResourcesComplete)

		closed := make(chan struct{})
		go func() {
			b.Close()
			close(closed)
		}()
		synctest.Wait()
		select {
		case <-closed:
			t.Error("Close does not wait for the delivery under way")
		default:
		}

		<-lock
		<-closed
		require.NotEmpty(t, told)
		assert.Empty(t, resourceEntries(told[len(told)-1]))
	})
}

// The resource entries are complete only while a hold runs, the inventory was read in full, every connected connection of
// a running plugin was read since it connected and was marked, and no actions are still to be read.
func TestResourcesAreCompleteOnlyWhenEverythingWasRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
		types, actions := make(chan struct{}), make(chan struct{})
		source.onTypes = func(context.Context, string) error { <-types; return nil }
		source.onTypeActions = func(context.Context, string, string) error { <-actions; return nil }
		b := New(Options{Source: source})
		defer b.Close()
		complete := func() bool { return b.Snapshot().ResourcesComplete }
		var told []bool
		b.Subscribe(func(s Snapshot) { told = append(told, s.ResourcesComplete) })
		b.Build(t.Context())
		assert.False(t, complete(), "no hold")

		release := b.HoldResources()
		synctest.Wait()
		assert.False(t, complete(), "types under way")
		close(types)
		synctest.Wait()
		assert.False(t, complete(), "actions under way")
		close(actions)
		b.Wait()
		assert.True(t, complete())

		// A read that failed leaves the entries as they were, and no longer says that they are all.
		entries := resourceEntries(b.Snapshot())
		source.failTypes("UNAVAILABLE")
		told = nil
		b.Request()
		b.Wait()
		assert.Equal(t, entries, resourceEntries(b.Snapshot()))
		assert.False(t, complete(), "a connection that did not answer")
		require.NotEmpty(t, told)
		assert.False(t, told[len(told)-1], "the change alone reaches a subscriber")

		source.failTypes("")
		told = nil
		b.Request()
		b.Wait()
		assert.True(t, complete())
		require.NotEmpty(t, told)
		assert.True(t, told[len(told)-1])

		source.failTypes("UNAVAILABLE")
		b.Invalidate(fixturePlugin, "c1")
		b.Wait()
		assert.False(t, complete(), "marked")

		source.failTypes("")
		b.Request()
		b.Wait()
		assert.True(t, complete())

		source.mu.Lock()
		source.inventory.Complete = false
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()
		assert.False(t, complete(), "the inventory was not read in full")
		source.mu.Lock()
		source.inventory.Complete = true
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()
		assert.True(t, complete())

		release()
		assert.False(t, complete(), "released")
		b.Wait()
	})
}

// A denial is an answer: nothing of the connection is missing.
func TestADeniedConnectionLeavesTheEntriesComplete(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	source.onTypes = func(context.Context, string) error { return resourcev2.NewError("FORBIDDEN", "no") }
	b := newBuilder(t, source)
	held(t, b)

	assert.True(t, b.Snapshot().ResourcesComplete)
}
