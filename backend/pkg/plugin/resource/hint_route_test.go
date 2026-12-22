package resource

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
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

// readNow is the acquisition of a catalog that a test makes itself, as read now.
func (c *controller) readNow(admission catalogAdmission) catalogAcquisition {
	return catalogAcquisition{catalogAdmission: admission, read: c.hintOrder.Add(1)}
}

// parkNextCatalog holds the next catalog answer, of the catalog as it is now, until release is closed.
func (f *presentationFixture) parkNextCatalog() (chan struct{}, chan struct{}) {
	current := f.provider.CatalogFunc
	parked, release := make(chan struct{}), make(chan struct{})
	var taken atomic.Bool
	f.provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
		answer, err := current(ctx, request)
		if taken.CompareAndSwap(false, true) {
			close(parked)
			<-release
		}
		return answer, err
	}
	return parked, release
}

// The binding of a route moves only forward: a read that began earlier and answers late commits nothing.
func TestALateResolveTargetReplacesNoNewerBinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets")
		target := ResolveTargetRequest{Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets"}
		_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", target)
		require.NoError(t, err)
		parked, release := f.parkNextCatalog()
		late := make(chan error, 1)
		go func() {
			_, resolveErr := f.ctrl.ResolveTarget(testInvocationContext(), "p1", target)
			late <- resolveErr
		}()
		<-parked
		f.revision = "r2"
		_, err = f.ctrl.ResolveTarget(testInvocationContext(), "p1", target)
		require.NoError(t, err)
		f.catalog(t)
		time.Sleep(resourcecatalog.Freshness)
		f.readSchema(t, "widgets")
		require.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
		before := f.signals(t)

		close(release)

		require.Error(t, <-late)
		assert.Equal(t, before, f.signals(t))
		assert.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
	})
}

// Every read that can bind is ordered by when it began, whichever operation made it.
func TestALateReadCommitsNothingOverAnExactReferencesRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets")
		target := ResolveTargetRequest{Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets"}
		_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", target)
		require.NoError(t, err)
		parked, release := f.parkNextCatalog()
		late := make(chan error, 1)
		go func() {
			_, resolveErr := f.ctrl.ResolveTarget(testInvocationContext(), "p1", target)
			late <- resolveErr
		}()
		<-parked
		f.revision = "r2"
		_, err = f.ctrl.ResolveReference(testInvocationContext(), "p1", ResolveReferenceRequest{
			Route: target.Route, Type: "widgets", ID: "one", Representation: "native", Scope: []resource.ScopeEntry{},
		})
		require.NoError(t, err)

		close(release)

		require.Error(t, <-late)
		assert.Equal(t, f.catalog(t).Revision, f.ctrl.plugins["p1"].catalogBindings["conn-1"].revision)
	})
}

// A schema read beside a list open that was made of the type as it was is not waited for when the type changes.
func TestATypeThatChangesDuringItsReadBesideAListIsReadAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		declared := declaredPresentation(column("size", "spec", "size"))
		f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
		route := resource.AccessRoute{Connection: "conn-1"}
		answer := f.provider.ResolveSchemaFunc
		parked, release := make(chan struct{}), make(chan struct{})
		var taken atomic.Bool
		f.provider.ResolveSchemaFunc = func(ctx context.Context, request resource.SchemaRequest) (resource.SchemaBinding, error) {
			if taken.CompareAndSwap(false, true) {
				close(parked)
				<-release
			}
			return answer(ctx, request)
		}
		f.catalog(t)
		f.ctrl.readHintSchema(testInvocationContext(), "p1", route, "widgets")
		<-parked
		changed := presentedType("widgets", declared)
		changed.Representations = []resource.Representation{{ID: "native", Revision: "r2"}}
		f.declared = []resource.ResourceType{changed}
		f.catalog(t)

		f.ctrl.readHintSchema(testInvocationContext(), "p1", route, "widgets")
		synctest.Wait()
		close(release)
		synctest.Wait()

		assert.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
	})
}

// A window whose answer is late is given the catalog the route holds, with what was found of it.
func TestALateCatalogAnswerIsTheRoutesCurrentOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets")
		parked, release := f.parkNextCatalog()
		other := &hintWindow{id: 2}
		late := make(chan resource.Catalog, 1)
		go func() {
			ctx := context.WithValue(context.Background(), application.WindowKey, application.Window(other))
			answer, err := f.wrapper.Catalog(ctx, "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
			assert.NoError(t, err)
			late <- answer.Catalog
		}()
		<-parked
		f.revision = "r2"
		f.catalog(t)
		time.Sleep(resourcecatalog.Freshness)
		f.readSchema(t, "widgets")

		close(release)
		answer := <-late

		assert.Equal(t, f.catalog(t).Revision, answer.Revision)
		assert.NotEmpty(t, presentationOf(t, answer, "widgets").Columns)
	})
}

// The late window missed the notice of the newer verdict: an unchanged revision is not an unchanged type.
func TestALateCatalogAnswerFollowsATypeChangedUnderItsRevision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := judged(t, "widgets")
		parked, release := f.parkNextCatalog()
		other := &hintWindow{id: 2}
		late := make(chan resource.Catalog, 1)
		go func() {
			ctx := context.WithValue(context.Background(), application.WindowKey, application.Window(other))
			answer, err := f.wrapper.Catalog(ctx, "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
			assert.NoError(t, err)
			late <- answer.Catalog
		}()
		<-parked
		f.declared = []resource.ResourceType{presentedType("widgets", declaredPresentation(column("other", "spec", "size")))}
		f.catalog(t)
		f.readSchema(t, "widgets")
		current := presentationOf(t, f.catalog(t), "widgets").Columns
		require.NotEmpty(t, current)

		close(release)

		assert.Equal(t, current, presentationOf(t, <-late, "widgets").Columns)
	})
}

// A reading of a schema that is judged after its route moved on installs nothing.
func TestAnObsoletePublicationInstallsNoVerdict(t *testing.T) {
	for name, move := range map[string]func(t *testing.T, f *presentationFixture){
		"the catalog was replaced": func(t *testing.T, f *presentationFixture) {
			f.revision = "r2"
			f.catalog(t)
		},
		"the route was retired": func(_ *testing.T, f *presentationFixture) {
			f.ctrl.forgetPresentations("p1", "conn-1")
		},
		"the route was retired and read again": func(t *testing.T, f *presentationFixture) {
			f.ctrl.forgetPresentations("p1", "conn-1")
			f.revision = "r2"
			f.catalog(t)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", nil))
				parked, release := make(chan struct{}), make(chan struct{})
				var taken atomic.Bool
				f.ctrl.schemas.OnResolved(func(published resourcecatalog.Publication) {
					if taken.CompareAndSwap(false, true) {
						close(parked)
						<-release
					}
					f.ctrl.schemaResolved(published)
				})
				f.catalog(t)
				read := make(chan struct{})
				go func() {
					defer close(read)
					_, _ = f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", "widgets"))
				}()
				<-parked
				move(t, f)

				close(release)
				<-read

				_, known := f.ctrl.lastWriteOnly("p1", "conn-1", "widgets", presentedType("widgets", nil).Representations[0])
				assert.False(t, known)
			})
		})
	}
}

// A type that changes under one catalog revision is judged again when its schema is read.
func TestATypeThatChangesUnderOneRevisionIsJudgedAgain(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	for name, change := range map[string]func(typ *resource.ResourceType){
		"its presentation": func(typ *resource.ResourceType) {
			typ.Presentation = declaredPresentation(column("other", "spec", "size"))
		},
		"its representation's revision": func(typ *resource.ResourceType) {
			typ.Representations = []resource.Representation{{ID: "native", Revision: "r2"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
				f.catalog(t)
				f.readSchema(t, "widgets")
				changed := presentedType("widgets", declared)
				change(&changed)
				f.declared = []resource.ResourceType{changed}
				require.Empty(t, presentationOf(t, f.catalog(t), "widgets").Columns)

				typ := changed.Representations[0]
				_, err := f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", resource.SchemaRequest{Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets", Target: resource.SchemaTarget{Representation: &typ}})
				require.NoError(t, err)

				assert.NotEmpty(t, presentationOf(t, f.catalog(t), "widgets").Columns)
			})
		})
	}
}

func TestARetiredRouteKeepsNothingOfItsTypes(t *testing.T) {
	f := newPresentationFixture(t, nil, presentedType("widgets", declaredPresentation(column("size", "spec", "size"))))
	// A read that no window made: nothing but the types is kept of the route.
	_, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
	require.NoError(t, err)
	require.True(t, f.ctrl.hasHints("p1", "conn-1", "widgets"))

	f.ctrl.forgetPresentations("p1", "conn-1")

	assert.False(t, f.ctrl.hasHints("p1", "conn-1", "widgets"))
	assert.Empty(t, f.ctrl.hintRoutes, "with no read outstanding nothing is kept of a retired route")
}
