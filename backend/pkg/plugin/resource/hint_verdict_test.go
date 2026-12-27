package resource

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The verdict on a type's hints is kept after its schema is stale, one schema read starts beside the open of a list and
// holds no row, and the block carries where the write-only values are.

// hintedSource is a source whose one type hints at a column and a creation time, and whose schema read waits for the
// test.
func hintedSource(t *testing.T, presentation *resource.TypePresentation) (*controller, *scriptedSourceProvider, ResolvedTarget, *atomic.Int64, chan struct{}) {
	t.Helper()
	calls, release := &atomic.Int64{}, make(chan struct{})
	ctrl, _, provider, target := sourceTestFixture(t, func(provider *scriptedSourceProvider) {
		catalog := provider.CatalogFunc
		provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
			answer, err := catalog(ctx, request)
			answer.Types[0].DefaultRepresentation = answer.Types[0].Representations[0].ID
			answer.Types[0].Presentation = presentation
			return answer, err
		}
		provider.ResolveSchemaFunc = func(ctx context.Context, _ resource.SchemaRequest) (resource.SchemaBinding, error) {
			calls.Add(1)
			select {
			case <-release:
			case <-ctx.Done():
				return resource.SchemaBinding{}, ctx.Err()
			}
			return inlineSchemaBinding(presentationSchema(false)), nil
		}
	})
	return ctrl, provider, target, calls, release
}

func servedTo(t *testing.T, ctrl *controller) *resource.TypePresentation {
	t.Helper()
	catalog, err := ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
	require.NoError(t, err)
	return catalog.Types[0].Presentation
}

func TestAListOpenStartsOneSchemaReadThatHoldsNoRow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		declared := declaredPresentation(column("size", "spec", "size"))
		ctrl, provider, target, calls, release := hintedSource(t, declared)
		require.Empty(t, servedTo(t, ctrl).CreatedField)
		synctest.Wait()
		require.Zero(t, calls.Load(), "a catalog read alone starts no schema read")

		first := sourceTestOpen(t, ctrl, target)
		require.NotEmpty(t, first.ViewID, "the list is open while the schema is still being read")
		defer ctrl.RetireSourceOwner(ctrl.sources.views[first.ViewID].owner)
		sourceNextOpen(t, provider)
		second := sourceTestOpen(t, ctrl, target)
		require.NotEmpty(t, second.ViewID)
		synctest.Wait()
		assert.EqualValues(t, 1, calls.Load(), "two opens of one type share one read")

		close(release)
		synctest.Wait()
		served := servedTo(t, ctrl)
		require.NotNil(t, served)
		assert.Equal(t, declared.CreatedField, served.CreatedField)
		assert.Equal(t, declared.StatusField, served.StatusField)

		sourceTestOpen(t, ctrl, target)
		synctest.Wait()
		assert.EqualValues(t, 1, calls.Load(), "a schema that is still fresh is not read again")
	})
}

func TestTwoWindowsThatOpenOneListShareOneSchemaRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider, target, calls, release := hintedSource(t, declaredPresentation(column("size", "spec", "size")))
		servedTo(t, ctrl)
		pages := &graphPages{open: make(map[string]application.Window)}
		realm := invocation.NewWindowRealm(ctrl.RetireSourceOwner, invocation.WithPageSweep(pages.window, time.Millisecond))
		service, request := pageViews(t, ctrl, realm, target)
		for i, client := range []string{"one", "two"} {
			window := &graphPageWindow{id: uint(i + 1), client: client}
			pages.set(client, window)
			ctx := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, window), client)
			opened, err := service.Open(ctx, request)
			require.NoError(t, err)
			defer ctrl.RetireSourceOwner(realm.ScopeForWindow(window).Principal().Owner())
			defer func() { _ = service.Close(ctx, opened.ViewID) }()
		}
		sourceNextOpen(t, provider)
		synctest.Wait()

		assert.EqualValues(t, 1, calls.Load())
		close(release)
		synctest.Wait()
	})
}

// opensOf opens a list of a type with that presentation five times while its schema read is held, and counts what the
// plugin was asked for its catalog meanwhile.
func opensOf(t *testing.T, presentation *resource.TypePresentation) int64 {
	var catalogs int64
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider, target, _, release := hintedSource(t, presentation)
		var reads atomic.Int64
		catalog := provider.CatalogFunc
		servedTo(t, ctrl)
		provider.CatalogFunc = func(ctx context.Context, request resource.CatalogRequest) (resource.Catalog, error) {
			reads.Add(1)
			return catalog(ctx, request)
		}
		first := sourceTestOpen(t, ctrl, target)
		defer ctrl.RetireSourceOwner(ctrl.sources.views[first.ViewID].owner)
		sourceNextOpen(t, provider)
		for range 4 {
			sourceTestOpen(t, ctrl, target)
		}
		synctest.Wait()
		catalogs = reads.Load()
		close(release)
		synctest.Wait()
	})
	return catalogs
}

func TestTheReadBesideAListOpenAsksForNoCatalogOfItsOwn(t *testing.T) {
	plain := opensOf(t, nil)
	hinted := opensOf(t, declaredPresentation(column("size", "spec", "size")))

	assert.Equal(t, plain, hinted)
}

func TestTheReadBesideAListOpenEndsWithItsRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider, target, _, _ := hintedSource(t, declaredPresentation(column("size", "spec", "size")))
		ended := make(chan struct{})
		provider.ResolveSchemaFunc = func(ctx context.Context, _ resource.SchemaRequest) (resource.SchemaBinding, error) {
			<-ctx.Done()
			close(ended)
			return resource.SchemaBinding{}, ctx.Err()
		}
		servedTo(t, ctrl)
		first := sourceTestOpen(t, ctrl, target)
		defer ctrl.RetireSourceOwner(ctrl.sources.views[first.ViewID].owner)
		sourceNextOpen(t, provider)
		synctest.Wait()

		ctrl.forgetPresentations("p1", "conn-1")
		synctest.Wait()

		select {
		case <-ended:
		default:
			t.Fatal("the schema read outlives the route it was made for")
		}
	})
}

func TestTheVerdictIsServedAfterTheSchemaIsStale(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		declared := declaredPresentation(column("size", "spec", "size"))
		f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
		f.readSchema(t, "widgets")
		time.Sleep(10 * resourcecatalog.Freshness)

		assert.Equal(t, declared, presentationOf(t, f.catalog(t), "widgets"))
		require.EqualValues(t, 1, f.calls.Load())
	})
}

const secretMembers = `,"token2":{"type":"string","writeOnly":true},
	"accounts":{"type":"array","items":{"type":"object","properties":{"name":{"type":"string"},"code":{"type":"string","writeOnly":true}}}},
	"byName":{"type":"object","additionalProperties":{"type":"object","properties":{"key2":{"type":"string","writeOnly":true}}}}`

func field(name string) resourcecatalog.WriteOnlyStep {
	return resourcecatalog.WriteOnlyStep{Kind: resourcecatalog.SegmentField, Name: name, Except: nil}
}

func TestTheBlockCarriesWhereTheWriteOnlyValuesAre(t *testing.T) {
	document := strings.Replace(presentationDocument, "%s", secretMembers, 1)
	plain := presentedType("plain", nil)
	f := newPresentationFixture(t, map[string]string{"widgets": document, "plain": presentationSchema(false)},
		presentedType("widgets", nil), plain, presentedType("gone", nil))

	before := f.answerTo(t, f.window, "conn-1")
	assert.Empty(t, before.WriteOnly, "nothing is said of a type whose schema was not read")
	f.readSchema(t, "widgets")
	f.readSchema(t, "plain")
	f.readSchema(t, "gone")

	answer := f.answerTo(t, f.window, "conn-1")
	item, mapValue := resourcecatalog.WriteOnlyStep{Kind: resourcecatalog.SegmentItem}, resourcecatalog.WriteOnlyStep{Kind: resourcecatalog.SegmentMapValue}
	assert.ElementsMatch(t, [][]resourcecatalog.WriteOnlyStep{
		{field("spec"), field("token2")},
		{field("spec"), field("accounts"), item, field("code")},
		{field("spec"), field("byName"), mapValue, field("key2")},
	}, answer.WriteOnly["widgets"].Paths)
	assert.False(t, answer.WriteOnly["widgets"].Everything)
	for _, typ := range []string{"plain", "gone"} {
		values, known := answer.WriteOnly[typ]
		assert.True(t, known, "%s has none, and says so", typ)
		assert.Equal(t, resourcecatalog.WriteOnly{}, values, typ)
	}
}

// A window that is told of one type reads that one, and is answered of it as the whole catalog says.
func TestAWindowReadsOneTypeAsTheCatalogHasIt(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false), "plain": presentationSchema(false)},
		presentedType("widgets", declared), presentedType("plain", nil))
	f.readSchema(t, "widgets")
	f.readSchema(t, "plain")
	whole := f.answerTo(t, f.window, "conn-1")
	ctx := context.WithValue(t.Context(), application.WindowKey, application.Window(f.window))

	one, err := f.wrapper.CatalogType(ctx, "p1", resource.AccessRoute{Connection: "conn-1"}, "widgets")

	require.NoError(t, err)
	assert.Equal(t, whole.Catalog.Revision, one.Catalog.Revision)
	assert.Equal(t, whole.Catalog.Types[:1], one.Catalog.Types)
	assert.Equal(t, declared, one.Catalog.Types[0].Presentation)
	assert.Equal(t, map[string]resourcecatalog.WriteOnly{"widgets": whole.WriteOnly["widgets"]}, one.WriteOnly)

	none, err := f.wrapper.CatalogType(ctx, "p1", resource.AccessRoute{Connection: "conn-1"}, "gone")
	require.NoError(t, err)
	assert.Empty(t, none.Catalog.Types)
	assert.Empty(t, none.WriteOnly)
}

func TestATypeOfAPluginThatResolvesNoSchemaHasNoWriteOnlyValue(t *testing.T) {
	f := newPresentationFixture(t, nil, presentedType("widgets", nil))
	registerMockPlugin(f.ctrl, "p1", &schemaless{f.provider})

	answer := f.answerTo(t, f.window, "conn-1")

	values, known := answer.WriteOnly["widgets"]
	assert.True(t, known)
	assert.Equal(t, resourcecatalog.WriteOnly{}, values)
	require.Zero(t, f.calls.Load())
}

// No verdict is ever made of the types of a plugin that resolves no schema: its values are judged by name and shape, as
// those of a type with no schema are, and a page of one of its objects is not left without them.
func TestAValueOfAPluginThatResolvesNoSchemaIsJudgedByNameAndShape(t *testing.T) {
	f := newPresentationFixture(t, nil, presentedType("widgets", nil))
	body := coveredObject(map[string]resource.Value{"spec": coveredObject(map[string]resource.Value{"password": coveredText("hunter2"), "size": coveredText("3")})})
	route := resource.AccessRoute{Connection: "conn-1"}
	f.answerTo(t, f.window, "conn-1")
	_, err := f.ctrl.ConcealedValues(testInvocationContext(), "p1", route, "widgets", body)
	require.Equal(t, "UNAVAILABLE", resource.ErrorCode(err), "a plugin that resolves schemas, of which none was read")

	registerMockPlugin(f.ctrl, "p1", &schemaless{f.provider})
	f.answerTo(t, f.window, "conn-1")
	told, err := f.ctrl.ConcealedValues(testInvocationContext(), "p1", route, "widgets", body)

	require.NoError(t, err)
	assert.Equal(t, [][]string{{"spec", "password"}}, told.Covered)
	assert.Empty(t, told.Declared)
	require.Zero(t, f.calls.Load())
}

// A list covers what the page of one of its objects covers: not every text, for want of a verdict that is never made.
func TestAListOfAPluginThatResolvesNoSchemaCoversWhatItsPagesDo(t *testing.T) {
	f := newPresentationFixture(t, nil, presentedType("widgets", nil))
	registerMockPlugin(f.ctrl, "p1", &schemaless{f.provider})
	f.answerTo(t, f.window, "conn-1")
	item := &queuedSourceViewEvent{
		projection: viewdata.Projection{Conceal: true, Fields: []string{"/spec/password", "/spec/size"}},
		target:     resource.ReadTarget{Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets"},
	}
	body := coveredObject(map[string]resource.Value{"spec": coveredObject(map[string]resource.Value{"password": coveredText("hunter2"), "size": coveredText("3")})})

	assert.Equal(t, []string{"/spec/password"}, item.coversOf(f.ctrl, "p1").of(&body))
}

// schemaless states what it can do, and resolving a schema is not among it.
type schemaless struct{ *mockProvider }

func (*schemaless) Features(context.Context) (resource.FeatureSet, error) {
	return resource.FeatureSet{}, nil
}

func TestWriteOnlyPlacesThatCannotBeListedAreEverything(t *testing.T) {
	recursive := `{"type":"object","properties":{"spec":{"$ref":"#/$defs/node"}},"$defs":{"node":{"type":"object","properties":{
		"code":{"type":"string","writeOnly":true},"next":{"$ref":"#/$defs/node"}}}}}`
	unmodelled := `{"type":"object","properties":{"spec":{"type":"object","if":{"required":["a"]},"then":{"properties":{"code":{"type":"string","writeOnly":true}}}}}}`
	f := newPresentationFixture(t, map[string]string{"widgets": recursive, "gadgets": unmodelled}, presentedType("widgets", nil), presentedType("gadgets", nil))
	f.readSchema(t, "widgets")
	f.readSchema(t, "gadgets")

	answer := f.answerTo(t, f.window, "conn-1")

	for _, typ := range []string{"widgets", "gadgets"} {
		assert.Equal(t, resourcecatalog.WriteOnly{Everything: true}, answer.WriteOnly[typ], typ)
	}
}

func conditionWords() []resource.StatusCondition {
	return []resource.StatusCondition{{Type: "Settled", True: "Ready", False: "Waiting"}}
}

func TestStatusConditionsTravelOnlyWithTheConditionsTheyRead(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	declared.StatusConditions = conditionWords()
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))

	encoded, err := json.Marshal(f.catalog(t))
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "Settled", "with no schema held there are no conditions, and no words read from them")

	f.readSchema(t, "widgets")
	assert.Equal(t, conditionWords(), presentationOf(t, f.catalog(t), "widgets").StatusConditions)
}

func TestStatusConditionsGoWithConditionsThatCannotBeDrawn(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	declared.StatusConditions = conditionWords()
	declared.ConditionsField.Status = "ghost"
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	served := presentationOf(t, f.catalog(t), "widgets")

	assert.Nil(t, served.ConditionsField)
	assert.Nil(t, served.StatusConditions)
}
