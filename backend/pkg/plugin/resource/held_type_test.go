package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// heldFixture is one plugin with a readable type and a hidden one, and a count of the calls for its catalog.
type heldFixture struct {
	*presentationFixture
	catalogs atomic.Int64
}

func newHeldFixture(t *testing.T) *heldFixture {
	t.Helper()
	hidden := schemaTestType("gadgets", true)
	hidden.AgentValues = resource.AgentValuesHidden
	f := &heldFixture{presentationFixture: newPresentationFixture(t, nil, schemaTestType("widgets", true), hidden)}
	answer := f.provider.CatalogFunc
	f.provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		f.catalogs.Add(1)
		return answer(ctx, request)
	}
	return f
}

// read reads the connection as a page on it does: its catalog, and the authority of a type.
func (f *heldFixture) read(t *testing.T) {
	t.Helper()
	_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{
		Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Representation: "native",
	})
	require.NoError(t, err)
}

func (f *heldFixture) holds(typ string) bool {
	_, ok := f.ctrl.HeldType("p1", "conn-1", typ)
	return ok
}

func TestHeldTypeAnswersFromTheCatalogOfTheConnection(t *testing.T) {
	f := newHeldFixture(t)
	assert.False(t, f.holds("widgets"), "no catalog was read")
	require.Zero(t, f.catalogs.Load(), "a miss asks no plugin")

	f.read(t)
	asked := f.catalogs.Load()

	widgets, ok := f.ctrl.HeldType("p1", "conn-1", "widgets")
	require.True(t, ok)
	assert.Equal(t, "widgets", widgets.Type)
	assert.False(t, widgets.HiddenFromAgents())
	gadgets, ok := f.ctrl.HeldType("p1", "conn-1", "gadgets")
	require.True(t, ok)
	assert.True(t, gadgets.HiddenFromAgents())

	assert.False(t, f.holds("sprockets"), "a type that the catalog does not list")
	for _, other := range [][2]string{{"p1", "conn-2"}, {"p2", "conn-1"}, {"", ""}} {
		_, ok = f.ctrl.HeldType(other[0], other[1], "widgets")
		assert.False(t, ok, "%q", other)
	}
	assert.Equal(t, asked, f.catalogs.Load(), "a held type is read from memory")
}

func TestHeldTypeAnswersNothingOnceItsCatalogNoLongerStands(t *testing.T) {
	tests := map[string]func(t *testing.T, f *heldFixture){
		"the connection was stopped": func(t *testing.T, f *heldFixture) {
			_, err := f.ctrl.StopConnection(testInvocationContext(), "p1", "conn-1")
			require.NoError(t, err)
		},
		"the plugin runs in a new process": func(_ *testing.T, f *heldFixture) {
			registerMockPlugin(f.ctrl, "p1", f.provider)
		},
		"the plugin's process ended": func(_ *testing.T, f *heldFixture) {
			f.ctrl.pluginsMu.Lock()
			defer f.ctrl.pluginsMu.Unlock()
			f.ctrl.plugins["p1"].cancel()
		},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			f := newHeldFixture(t)
			f.read(t)
			require.True(t, f.holds("widgets"))

			change(t, f)

			assert.False(t, f.holds("widgets"))
		})
	}
}

// Some reads bind the connection to a catalog of which the host keeps no declaration: the one it holds is then of
// another catalog and says nothing.
func TestHeldTypeAnswersNothingForACatalogThatTheConnectionNoLongerHas(t *testing.T) {
	f := newHeldFixture(t)
	f.read(t)
	require.True(t, f.holds("widgets"))

	f.declared[0].AgentValues, f.revision = resource.AgentValuesHidden, "r2"
	_, err := f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
		Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: []resource.ScopeEntry{}, ID: "w-1",
	})
	require.NoError(t, err)

	assert.False(t, f.holds("widgets"), "the held declaration is of the catalog before")

	f.read(t)
	widgets, ok := f.ctrl.HeldType("p1", "conn-1", "widgets")
	require.True(t, ok)
	assert.True(t, widgets.HiddenFromAgents())
}

func TestHeldTypeWaitsForNoPlugin(t *testing.T) {
	f := newHeldFixture(t)
	f.read(t)
	asked, release := make(chan struct{}), make(chan struct{})
	answer := f.provider.CatalogFunc
	f.provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		close(asked)
		<-release
		return answer(ctx, request)
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
		done <- err
	}()
	<-asked

	assert.True(t, f.holds("widgets"), "a catalog that the plugin has not answered holds nothing up")
	_, ok := f.ctrl.HeldType("p1", "conn-2", "widgets")
	assert.False(t, ok)

	close(release)
	require.NoError(t, <-done)
}
