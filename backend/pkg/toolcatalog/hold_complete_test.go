package toolcatalog

import (
	"context"
	"slices"
	"strings"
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

// The proof and what was left out are kept by connection, so that a consumer counts only the connections that its caller
// may see: one that is refused says nothing to a caller of the others.
func TestTheProofIsKeptByConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c1", "c2"}, resourceType("widgets"))
		refused := source.types["fixture-plugin/c2"]
		refused.Catalog.Types = append(slices.Clone(refused.Catalog.Types), resourceType(strings.Repeat("x", 600)))
		source.types["fixture-plugin/c2"] = refused
		source.onTypeActions = func(_ context.Context, route, _ string) error {
			if route == "fixture-plugin/c2" {
				return resourcev2.NewError("FORBIDDEN", "no")
			}
			return nil
		}
		b := New(Options{Source: source})
		defer b.Close()
		release := held(t, b)
		defer release()

		snapshot := b.Snapshot()
		second := ConnectionRef{fixturePlugin, "c2"}
		assert.Equal(t, Proof{Complete: true, Reading: false}, snapshot.ResourcesHost)
		assert.Equal(t, map[ConnectionRef]Proof{second: {Complete: false, Reading: false}}, snapshot.ResourcesByConnection)
		assert.Equal(t, map[ConnectionRef]bool{second: true}, snapshot.OmittedOn)
		for connection, complete := range map[string]bool{"c1": true, "c2": false} {
			view := func(e *Entry) ([]string, bool) {
				return []string{connection}, slices.Contains(e.Connections, connection)
			}
			sees := func(_, of string) bool { return of == connection || of == "" }
			result, err := Search(snapshot, view, sees, Query{Text: "widgets get"})
			require.NoError(t, err)
			assert.Equal(t, complete, result.Complete, connection)
			require.NotEmpty(t, result.Rows)
			assert.Equal(t, !complete, result.Rows[0].ActionsUnlisted, connection)
		}

		gate := make(chan struct{})
		source.mu.Lock()
		source.onTypes = func(context.Context, string) error { <-gate; return nil }
		source.mu.Unlock()
		b.Invalidate(fixturePlugin, "c2")
		synctest.Wait()

		assert.Equal(t, map[ConnectionRef]Proof{second: {Complete: false, Reading: true}}, b.Snapshot().ResourcesByConnection)
		close(gate)
		b.Wait()
	})
}
