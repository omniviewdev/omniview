package toolcatalog

import (
	"context"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Whether the resource entries are complete, and whether asking again later can bring more, are two answers.
func TestIncompleteEntriesSayWhetherMoreIsBeingRead(t *testing.T) {
	quiet := resourceType("quiet")
	quiet.Capabilities = quiet.Capabilities[:2]
	for name, one := range map[string]struct {
		arrange           func(source *fakeSource, b *Builder)
		complete, reading bool
	}{
		"all read": {func(*fakeSource, *Builder) {}, true, false},
		"actions that failed": {func(s *fakeSource, _ *Builder) {
			s.onTypeActions = func(context.Context, string, string) error { return resourcev2.NewError("UNAVAILABLE", "no") }
		}, false, true},
		"actions refused": {func(s *fakeSource, _ *Builder) {
			s.onTypeActions = func(context.Context, string, string) error { return resourcev2.NewError("FORBIDDEN", "no") }
		}, false, false},
		"actions past the bound": {func(_ *fakeSource, b *Builder) { b.limits.indexed = 1 }, false, false},
		"a partial catalog": {func(s *fakeSource, _ *Builder) {
			answer := s.types["fixture-plugin/c1"]
			answer.Catalog.Coverage.Kind = "partial"
			s.types["fixture-plugin/c1"] = answer
		}, false, false},
		"a running plugin whose states were not answered": {func(s *fakeSource, _ *Builder) {
			s.plugins["other-plugin"] = "other"
			s.inventory.Configured["other-plugin"] = []string{"c9"}
			s.inventory.Unanswered = []string{"other-plugin"}
		}, false, true},
		"a stopped plugin whose states were not answered": {func(s *fakeSource, _ *Builder) {
			s.inventory.Unanswered = []string{"other-plugin"}
		}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			source := newFakeSource()
			source.connect(fixturePlugin, []string{"c1"}, resourceType("a"), resourceType("b"))
			b := newBuilder(t, source)
			one.arrange(source, b)
			held(t, b)

			snapshot := b.Snapshot()
			assert.Equal(t, one.complete, snapshot.ResourcesComplete, "complete")
			assert.Equal(t, one.reading, snapshot.ResourcesReading, "reading")
		})
	}
}

// A connection that was lost or marked is not complete while its catalog is being read again, and is being read.
func TestAConnectionIsIncompleteWhileItIsReadAgain(t *testing.T) {
	for name, move := range map[string]func(t *testing.T, source *fakeSource, b *Builder){
		"marked": func(_ *testing.T, _ *fakeSource, b *Builder) { b.Invalidate(fixturePlugin, "c1") },
		"reconnected": func(t *testing.T, source *fakeSource, b *Builder) {
			for _, connected := range [][]string{nil, {"c1"}} {
				source.mu.Lock()
				source.inventory.Connected = map[string][]string{fixturePlugin: connected}
				source.mu.Unlock()
				b.Build(t.Context())
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				source := newFakeSource()
				source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
				b := New(Options{Source: source})
				defer b.Close()
				release := held(t, b)
				defer release()
				require.True(t, b.Snapshot().ResourcesComplete)
				gate := make(chan struct{})
				source.mu.Lock()
				source.onTypes = func(context.Context, string) error { <-gate; return nil }
				source.mu.Unlock()

				move(t, source, b)
				synctest.Wait()

				assert.False(t, b.Snapshot().ResourcesComplete)
				assert.True(t, b.Snapshot().ResourcesReading)
				close(gate)
				b.Wait()
				assert.True(t, b.Snapshot().ResourcesComplete)
				assert.False(t, b.Snapshot().ResourcesReading)
			})
		})
	}
}

// A hold taken while a build runs leaves the published snapshot as it was, which must already say that the entries are
// still being read.
func TestAHoldSaysAtOnceThatTheEntriesAreBeingRead(t *testing.T) {
	source := newFakeSource()
	source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
	b := newBuilder(t, source)
	b.Build(t.Context())
	release := source.holdReads()
	b.Request()
	<-source.entered

	drop := b.HoldResources()
	defer drop()
	assert.True(t, b.Snapshot().ResourcesReading)
	assert.False(t, b.Snapshot().ResourcesComplete)
	release()
	b.Wait()
}

// The proof is kept by plugin too, so that a consumer can count only the plugins that its caller may see.
func TestTheProofIsKeptByPlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1"}, resourceType("widgets"))
		source.connect("other-plugin", []string{"c2"}, resourceType("gadgets"))
		source.onTypeActions = func(_ context.Context, route, _ string) error {
			if route == "other-plugin/c2" {
				return resourcev2.NewError("FORBIDDEN", "no")
			}
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		release := held(t, b)
		defer release()

		snapshot := b.Snapshot()
		assert.Equal(t, Proof{Complete: true, Reading: false}, snapshot.ResourcesHost)
		assert.Equal(t, map[string]Proof{"other-plugin": {Complete: false, Reading: false}}, snapshot.ResourcesByPlugin)
		gate := make(chan struct{})
		source.mu.Lock()
		source.onTypes = func(context.Context, string) error { <-gate; return nil }
		source.mu.Unlock()
		b.Invalidate("other-plugin", "c2")
		synctest.Wait()

		assert.Equal(t, map[string]Proof{"other-plugin": {Complete: false, Reading: true}}, b.Snapshot().ResourcesByPlugin)
		close(gate)
		b.Wait()
	})
}
