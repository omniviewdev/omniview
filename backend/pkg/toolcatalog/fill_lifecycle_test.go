package toolcatalog

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// widgetsAndScopes is a source whose one connection declares a type and the values of a query dimension.
func widgetsAndScopes() *fakeSource {
	source := newFakeSource()
	declared := resourceType("widgets")
	declared.QueryDimensions = []resourcev2.Dimension{{Name: "area"}}
	source.connect(fixturePlugin, []string{"c1"}, declared)
	answer := source.types["fixture-plugin/c1"]
	answer.Features.Traits = append(answer.Features.Traits, resourcev2.FeatureScopeValues)
	source.types["fixture-plugin/c1"] = answer
	return source
}

func (s *fakeSource) failTypes(code string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onTypes = nil
	if code != "" {
		s.onTypes = func(context.Context, string) error { return resourcev2.NewError(code, "no") }
	}
}

// A connection whose catalog is denied contributes nothing, and one whose read may succeed later keeps what it has.
func TestADeniedCatalogLeavesNothingOfItsConnection(t *testing.T) {
	for code, keeps := range map[string]bool{
		"FORBIDDEN": false, "UNAUTHORIZED": false, "PERMISSION_DENIED": false, "UNAVAILABLE": true, "TIMEOUT": true,
		"PROVIDER_ERROR": true, "NOT_FOUND": true,
	} {
		t.Run(code, func(t *testing.T) {
			source := widgetsAndScopes()
			b := newBuilder(t, source)
			held(t, b)
			before := resourceEntries(b.Snapshot())
			require.Contains(t, before, "fixture-plugin/op/scope_values")

			source.failTypes(code)
			b.Request()
			b.Wait()

			if keeps {
				assert.Equal(t, before, resourceEntries(b.Snapshot()))
				return
			}
			assert.Empty(t, resourceEntries(b.Snapshot()))
			source.failTypes("")
			b.Request()
			b.Wait()
			assert.Equal(t, before, resourceEntries(b.Snapshot()), "until it is read again")
		})
	}
}

// What a connection declared before it was last disconnected is not published for it until it is read again.
func TestAReconnectedConnectionContributesOnceItIsReadAgain(t *testing.T) {
	source := widgetsAndScopes()
	b := newBuilder(t, source)
	held(t, b)
	before := resourceEntries(b.Snapshot())
	build := func(connected []string, complete bool) {
		source.mu.Lock()
		source.inventory.Connected = map[string][]string{fixturePlugin: connected}
		source.inventory.Complete, source.inventory.Transient = complete, !complete
		source.mu.Unlock()
		b.Build(t.Context())
		b.Wait()
	}
	source.failTypes("UNAVAILABLE")

	// A readiness that could not be read is no disconnection.
	build(nil, false)
	build([]string{"c1"}, true)
	assert.Equal(t, before, resourceEntries(b.Snapshot()))

	build(nil, true)
	build([]string{"c1"}, true)
	assert.Empty(t, resourceEntries(b.Snapshot()))

	source.failTypes("")
	b.Request()
	b.Wait()
	assert.Equal(t, before, resourceEntries(b.Snapshot()))
}

// A retirement holds back everything of its connection, not its actions alone.
func TestAMarkedConnectionContributesNothingUntilItIsReadAgain(t *testing.T) {
	source := widgetsAndScopes()
	b := newBuilder(t, source)
	held(t, b)
	source.failTypes("UNAVAILABLE")

	b.Invalidate(fixturePlugin, "c1")
	b.Wait()

	assert.Empty(t, resourceEntries(b.Snapshot()))
	b.Build(t.Context())
	assert.Empty(t, resourceEntries(b.Snapshot()), "nor in a build's")
}

// Profiles that never answered and are gone leave nothing behind, also when their read ends after they went.
func TestConnectionsThatNeverAnsweredLeaveNoState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source := newFakeSource()
		source.connect(fixturePlugin, []string{"c"}, resourceType("widgets"))
		b := New(Options{Source: source})
		defer b.Close()
		b.Build(t.Context())
		b.HoldResources()
		b.Wait()
		before := retained(b)
		set := func(connections []string) {
			source.mu.Lock()
			source.inventory.Configured[fixturePlugin] = connections
			source.inventory.Connected[fixturePlugin] = connections
			source.mu.Unlock()
			b.Request()
		}
		unanswered := func(_ context.Context, route string) error {
			if route == "fixture-plugin/c" {
				return nil
			}
			return resourcev2.NewError("UNAVAILABLE", "no")
		}
		source.mu.Lock()
		source.onTypes = unanswered
		source.mu.Unlock()
		for i := range 20 {
			set([]string{"c", fmt.Sprintf("gone%d", i)})
			b.Wait()
			set([]string{"c"})
			b.Wait()
		}
		assert.Equal(t, before, retained(b))

		release := make(chan struct{})
		source.mu.Lock()
		source.onTypes = func(_ context.Context, route string) error {
			if route == "fixture-plugin/late" {
				<-release
				return resourcev2.NewError("TIMEOUT", "no")
			}
			return nil
		}
		source.mu.Unlock()
		set([]string{"late"})
		synctest.Wait()
		set([]string{"c"})
		synctest.Wait()
		close(release)
		b.Wait()

		assert.Equal(t, before, retained(b))
	})
}
