package resource

import (
	"context"
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the host keeps of a route's hints follows the route's current catalog.

func judged(t *testing.T, types ...string) *presentationFixture {
	t.Helper()
	documents := map[string]string{}
	var declared []resource.ResourceType
	for _, typ := range types {
		documents[typ] = presentationSchema(false)
		declared = append(declared, presentedType(typ, declaredPresentation(column("size", "spec", "size"))))
	}
	f := newPresentationFixture(t, documents, declared...)
	f.catalog(t)
	for _, typ := range types {
		f.readSchema(t, typ)
	}
	require.NotEmpty(t, presentationOf(t, f.catalog(t), types[0]).Columns)
	return f
}

// Another window reads a catalog that no longer says what the first was served: the first is told.
func TestACatalogThatSaysOtherwiseUnderOneRevisionWithdrawsWhatOtherWindowsWereServed(t *testing.T) {
	const widgets = `{"pluginId":"p1","connectionId":"conn-1","type":"widgets","withdrawn":true}`
	for name, change := range map[string]func(typ resource.ResourceType) []resource.ResourceType{
		"a representation of another revision": func(typ resource.ResourceType) []resource.ResourceType {
			typ.Representations = []resource.Representation{{ID: "native", Revision: "r2"}}
			return []resource.ResourceType{typ}
		},
		"another authority hint": func(typ resource.ResourceType) []resource.ResourceType {
			typ.NativeAuthorityHint = &resource.NativeAuthorityHint{Scheme: "fixture", ID: "other", Continuity: resource.ContinuityStableNative}
			return []resource.ResourceType{typ}
		},
		"no such type": func(resource.ResourceType) []resource.ResourceType { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := judged(t, "widgets")
				before := f.signals(t)

				f.declared = change(f.declared[0])
				other := f.readAs(t, &hintWindow{id: 2}, "conn-1")

				assert.Equal(t, []string{widgets}, f.signals(t)[len(before):])
				for _, typ := range other.Types {
					assert.Empty(t, typ.Presentation.Columns)
				}
			})
		})
	}
}

// A read that was started before another and answers after it takes nothing from what the later one found.
func TestAnOlderCatalogThatArrivesLateTakesNothingAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets")
		current := f.provider.CatalogFunc
		parked, release := make(chan struct{}), make(chan struct{})
		var parking bool
		f.provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
			answer, err := current(ctx, request)
			if parking {
				parking = false
				close(parked)
				<-release
				answer.Revision = "r0"
			}
			return answer, err
		}
		parking = true
		late := make(chan error, 1)
		go func() {
			ctx := context.WithValue(context.Background(), application.WindowKey, application.Window(&hintWindow{id: 3}))
			_, err := f.wrapper.Catalog(ctx, "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
			late <- err
		}()
		<-parked
		require.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
		before := f.signals(t)
		close(release)
		require.NoError(t, <-late)

		assert.Equal(t, before, f.signals(t))
		assert.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
	})
}

func TestARevisionChangeSendsOneWithdrawalForTheRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets", "gadgets", "sprockets")
		before := f.signals(t)

		f.revision = "r2"
		f.catalog(t)

		assert.Equal(t, []string{`{"pluginId":"p1","connectionId":"conn-1","withdrawn":true}`}, f.signals(t)[len(before):])
	})
}

// A declaration refused whole is refused again when the type's verdict is read.
func TestARefusedBlockStaysRefusedUnderItsVerdict(t *testing.T) {
	refused := declaredPresentation(column("size", "spec", "size"))
	refused.Columns[0].Title = "Size\u202e"
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", refused))
	f.catalog(t)
	f.readSchema(t, "widgets")

	served := f.catalog(t)

	assert.Nil(t, presentationOf(t, served, "widgets"))
	assert.Equal(t, 1, served.Dropped.Presentation)
	_, err := json.Marshal(served)
	require.NoError(t, err)
}

// A verdict that was dropped while its schema is still fresh is judged again from the answer that is kept.
func TestADroppedVerdictIsJudgedAgainWithoutAskingThePlugin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets")
		f.ctrl.withdrawPresentations("p1", "conn-1")
		require.Empty(t, presentationOf(t, f.catalog(t), "widgets").Columns)

		f.readSchema(t, "widgets")

		assert.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
		require.EqualValues(t, 1, f.calls.Load())
	})
}

func TestARetiredRouteKeepsNothingOfItsTypes(t *testing.T) {
	f := newPresentationFixture(t, nil, presentedType("widgets", declaredPresentation(column("size", "spec", "size"))))
	// A read that no window made: nothing but the types is kept of the route.
	_, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
	require.NoError(t, err)
	require.True(t, f.ctrl.hasHints("p1", "conn-1", "widgets"))

	f.ctrl.forgetPresentations("p1", "conn-1")

	assert.False(t, f.ctrl.hasHints("p1", "conn-1", "widgets"))
}
