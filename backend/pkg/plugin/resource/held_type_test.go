package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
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

// The reads that bind a connection to a catalog hold it too, so the declarations follow them.
func TestHeldTypeFollowsAReadThatBindsAnotherCatalog(t *testing.T) {
	f := newHeldFixture(t)
	f.read(t)
	require.True(t, f.holds("widgets"))

	f.declared[0].AgentValues, f.revision = resource.AgentValuesHidden, "r2"
	_, err := f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
		Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: []resource.ScopeEntry{}, ID: "w-1",
	})
	require.NoError(t, err)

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

// A binding that committed a catalog that the host does not hold leaves the held one to say nothing.
func TestHeldTypeAnswersNothingForACatalogThatTheConnectionNoLongerHas(t *testing.T) {
	f := newHeldFixture(t)
	f.read(t)
	require.True(t, f.holds("widgets"))

	f.ctrl.pluginsMu.Lock()
	bound := f.ctrl.plugins["p1"].catalogBindings["conn-1"]
	bound.revision = "r2"
	f.ctrl.plugins["p1"].catalogBindings["conn-1"] = bound
	f.ctrl.pluginsMu.Unlock()

	assert.False(t, f.holds("widgets"))
}

// A read that names a type is refused before it binds the connection to anything when the plugin's catalog no longer
// lists the type. What the read saw is held all the same: the declaration of before says nothing any more.
func TestHeldTypeAnswersNothingOfATypeThatAReadSawGone(t *testing.T) {
	route := resource.AccessRoute{Connection: "conn-1"}
	reads := map[string]func(t *testing.T, f *heldFixture) func() error{
		"a reference is resolved": func(_ *testing.T, f *heldFixture) func() error {
			return func() error {
				_, err := f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
					Route: route, Type: "gadgets", Scope: []resource.ScopeEntry{}, ID: "g-1",
				})
				return err
			}
		},
		"an object is read": func(t *testing.T, f *heldFixture) func() error {
			resolved, err := f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
				Route: route, Type: "gadgets", Scope: []resource.ScopeEntry{}, ID: "g-1",
			})
			require.NoError(t, err)
			return func() error {
				_, readErr := f.ctrl.Get(testInvocationContext(), "p1", HostGetRequest{TargetID: resolved.TargetID, Request: resource.GetRequest{
					Route: route, Reference: resolved.Reference, Representation: resolved.Representation,
				}})
				return readErr
			}
		},
	}
	for name, prepare := range reads {
		t.Run(name, func(t *testing.T) {
			f := newHeldFixture(t)
			f.read(t)
			ask := prepare(t, f)
			require.True(t, f.holds("gadgets"))

			f.declared, f.revision = f.declared[:1], "r2"
			require.Error(t, ask(), "the type is gone")

			assert.False(t, f.holds("gadgets"))
		})
	}
}

// A first read has no record that a stop could retire: what it answers after the stop is of a connection that is gone.
func TestAReadThatOutlivesItsConnectionHoldsNoCatalog(t *testing.T) {
	f := newHeldFixture(t)
	asked, release := make(chan struct{}), make(chan struct{})
	answer := f.provider.CatalogFunc
	f.provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		close(asked)
		<-release
		return answer(context.WithoutCancel(ctx), request)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		// What the caller of a stopped connection is answered is not this test's: only what is held after it.
		_, _ = f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
			Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Scope: []resource.ScopeEntry{}, ID: "w-1",
		})
	}()
	<-asked
	_, err := f.ctrl.StopConnection(testInvocationContext(), "p1", "conn-1")
	require.NoError(t, err)

	close(release)
	<-done

	f.ctrl.presentationMu.Lock()
	defer f.ctrl.presentationMu.Unlock()
	assert.Empty(t, f.ctrl.hintRoutes)
}

// The check before a delete reads the catalog again: what it sees is held, and the declaration of before says nothing.
func TestHeldTypeAnswersNothingOfACatalogThatTheCheckBeforeADeleteSawReplaced(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	newTestActionRecorder(t, ctrl)
	provider := finiteTestProvider("native")
	initial := canonicalTestCatalog("native", "pods")
	var rotated atomic.Bool
	provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
		catalog := initial
		if rotated.Load() {
			catalog = canonicalTestCatalog("native", "pods")
			catalog.Revision, catalog.Types[0].DisplayName = "replacement", "Other pods"
		}
		return catalog, nil
	})
	registerMockPlugin(ctrl, "p1", provider)
	request := deleteConsentRequest(t, ctrl)
	presented, approve := holdDeleteConsent(ctrl)
	ctx := invocation.NewScope(invocation.KindWindow).Context(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := ctrl.Mutate(ctx, "p1", request)
		done <- err
	}()
	waitForDeleteConsent(t, presented)
	_, ok := ctrl.HeldType("p1", "conn-1", "pods")
	require.True(t, ok)

	rotated.Store(true)
	close(approve)
	require.Error(t, waitForDeleteConsent(t, done))

	_, ok = ctrl.HeldType("p1", "conn-1", "pods")
	assert.False(t, ok)
}

// A catalog that changed under one revision is refused to the page of the old plan, and is the plugin's answer all the
// same.
func TestHeldTypeFollowsAnInventoryReadThatRefusesTheSameRevision(t *testing.T) {
	ctrl, provider := estateTestProvider(t, "route")
	catalog := catalogWithInventoryPeer()
	provider.setCatalog(func(context.Context, resource.CatalogRequest) (resource.Catalog, error) { return catalog, nil })
	provider.EnumerateFunc = func(_ context.Context, req resource.EnumerateRequest) (resource.SourcePage, error) {
		return estateTestPage(req, "first", new("continuation")), nil
	}
	estateTestStart(t, ctrl, "route")
	ctx, run, input := plannedInventoryCatalogRead(t, ctrl, estateTestPolicy(estateTestRule()))
	page, _, err := ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
	require.NoError(t, err)
	input.Request.Cursor = page.NextCursor
	held, ok := ctrl.HeldType(estateTestPlugin, "route", estateTestKind)
	require.True(t, ok)
	require.False(t, held.HiddenFromAgents())

	told := 0
	pageContextOf(t, ctrl).Observe(func() { told++ })
	catalog.Types[0].AgentValues = resource.AgentValuesHidden
	_, _, err = ctrl.enumerateInventory(ctx, estateTestPlugin, input, run)
	require.ErrorIs(t, err, errInventoryCatalogChanged)
	assert.Positive(t, told, "what is held changed under one revision")

	held, ok = ctrl.HeldType(estateTestPlugin, "route", estateTestKind)
	require.True(t, ok)
	assert.True(t, held.HiddenFromAgents())
}
