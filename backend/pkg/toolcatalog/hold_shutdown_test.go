package toolcatalog

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// heldBuilder is a builder with a hold over one connection that has been read, and the release of the hold.
func heldBuilder(ctx context.Context, t *testing.T) (*Builder, func()) {
	t.Helper()
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := New(Options{Source: source, Context: ctx})
	t.Cleanup(b.Close)
	release := held(t, b)
	require.NotEmpty(t, resourceEntries(b.Snapshot()))
	require.True(t, b.Snapshot().ResourcesComplete)
	return b, release
}

func requireDropped(t *testing.T, b *Builder) {
	t.Helper()
	assert.Empty(t, resourceEntries(b.Snapshot()))
	assert.False(t, b.Snapshot().ResourcesComplete)
}

// A release that returns leaves nothing of its hold published, also when a new hold's fill replaced what is held before the
// release could publish.
func TestAReleaseThatANewHoldOvertookStillDropsItsEntries(t *testing.T) {
	b, _ := heldBuilder(t.Context(), t)
	// The steps of a release and of the hold that overtakes it, up to where the old release takes publish.
	b.mu.Lock()
	old := b.holdEpoch
	b.holdEpoch++
	b.mu.Unlock()
	b.publish.Lock()
	b.fill = fillState{hold: old + 1, routes: map[resourceRoute]*routeState{}, failed: map[resourceRoute]bool{}, carried: nil, failures: 0}
	b.publish.Unlock()

	b.dropResources(old)

	requireDropped(t, b)
}

// Shutdown keeps no held entries, and tells nobody.
func TestShutdownDropsTheHeldEntriesWithoutACallback(t *testing.T) {
	for name, end := range map[string]func(b *Builder, cancel context.CancelFunc, release func()){
		"the base context ended":    func(_ *Builder, cancel context.CancelFunc, release func()) { cancel(); release() },
		"closed with the hold held": func(b *Builder, _ context.CancelFunc, _ func()) { b.Close() },
		"released while Close is under way": func(b *Builder, _ context.CancelFunc, release func()) {
			// Close's first step.
			b.mu.Lock()
			b.closed = true
			b.mu.Unlock()
			release()
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			b, release := heldBuilder(ctx, t)
			var told int
			b.Subscribe(func(Snapshot) { told++ })

			end(b, cancel, release)

			requireDropped(t, b)
			b.Wait()
			assert.Zero(t, told)
		})
	}
}

// What was not proven leaves the entries incomplete: actions that could not be read, or a type with actions past the types
// whose actions are read.
func TestEntriesAreCompleteOnlyWhenEveryTypeIsProven(t *testing.T) {
	quiet := resourceType("quiet")
	quiet.Capabilities = quiet.Capabilities[:2]
	for name, one := range map[string]struct {
		types    []resourcev2.ResourceType
		answer   string
		indexed  int
		complete bool
	}{
		"an answer that cannot be read": {[]resourcev2.ResourceType{resourceType("widgets")}, "INVALID_RESPONSE", 0, false},
		"actions refused":               {[]resourcev2.ResourceType{resourceType("widgets")}, "FORBIDDEN", 0, false},
		"actions past the bound":        {[]resourcev2.ResourceType{resourceType("a"), resourceType("b")}, "", 1, false},
		"no action past the bound":      {[]resourcev2.ResourceType{resourceType("a"), quiet}, "", 1, true},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, one.types...)
			if one.answer != "" {
				source.onTypeActions = func(context.Context, string, string) error { return resourcev2.NewError(one.answer, "no") }
			}
			b := newBuilder(t, source)
			if one.indexed > 0 {
				b.limits.indexed = one.indexed
			}
			held(t, b)

			assert.Equal(t, one.complete, b.Snapshot().ResourcesComplete)
		})
	}
}

// A subscriber is told of the generations published after it subscribed, and of none before.
func TestASubscriberIsNotToldOfEarlierGenerations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		b := New(Options{Source: source})
		defer b.Close()
		gate := make(chan struct{})
		b.Subscribe(func(Snapshot) { <-gate })
		// A delivery that stays in the first subscriber, with another generation waiting behind it.
		b.Request()
		synctest.Wait()
		require.True(t, b.Build(t.Context()))
		joined := b.Snapshot().Generation
		var told []uint64
		b.Subscribe(func(s Snapshot) { told = append(told, s.Generation) })

		close(gate)
		synctest.Wait()
		assert.Empty(t, told)

		b.Build(t.Context())
		b.Wait()
		assert.Equal(t, []uint64{joined + 1}, told)
	})
}
