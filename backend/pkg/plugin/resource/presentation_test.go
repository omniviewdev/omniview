package resource

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// presentationDocument describes every field the hints of these tests name. spec.pin and spec.code are the two innocent
// names that a marked document declares secret.
const presentationDocument = `{"type":"object","properties":{
	"labels":{"type":"object","additionalProperties":{"type":"string"}},
	"metadata":{"type":"object","properties":{"madeAt":{"type":"string","format":"date-time"}}},
	"data":{"type":"object","properties":{"mode":{"type":"string"}}},
	"spec":{"type":"object","properties":{"size":{"type":"integer"},"apiToken":{"type":"string"}%s}},
	"status":{"type":"object","properties":{"phase":{"type":"string"},"conditions":{"type":"array","items":{"type":"object","properties":{
		"type":{"type":"string"},"status":{"type":"string"},"reason":{"type":"string"},"message":{"type":"string"},"seenToken":{"type":"string"}}}}}}}}`

const markedMembers = `,"pin":{"type":"string","writeOnly":true},"code":{"type":"string","format":"password"}`

func presentationSchema(marked bool) string {
	members := ""
	if marked {
		members = markedMembers
	}
	return strings.Replace(presentationDocument, "%s", members, 1)
}

func column(id string, path ...string) resource.ColumnHint {
	return resource.ColumnHint{ID: id, Title: strings.ToUpper(id), Path: path, Cell: resource.CellKindText}
}

func declaredPresentation(columns ...resource.ColumnHint) *resource.TypePresentation {
	return &resource.TypePresentation{
		Columns:      columns,
		CreatedField: resource.FieldPath{"metadata", "madeAt"},
		StatusField:  resource.FieldPath{"status", "phase"},
		StatusRoles:  map[string]string{"Ready": resource.StatusRoleHealthy},
		ConditionsField: &resource.ConditionsHint{
			Path: resource.FieldPath{"status", "conditions"}, Type: "type", Status: "status", Reason: "reason", Message: "message",
		},
		ReadOnlyPaths: []resource.FieldPath{{"status"}},
		Group:         "a word the host never reads",
		List:          resource.ListModeNone,
	}
}

// withheld is what a host serves of a declaration whose schema it does not hold: nothing that names a value to show.
func withheld(p *resource.TypePresentation) *resource.TypePresentation {
	return &resource.TypePresentation{StatusRoles: p.StatusRoles, ReadOnlyPaths: p.ReadOnlyPaths, Group: p.Group, List: p.List}
}

func presentedType(name string, p *resource.TypePresentation) resource.ResourceType {
	descriptor := schemaTestType(name, true)
	descriptor.Presentation = p
	return descriptor
}

// hintWindow is a window as Wails builds it, to the extent that a signal reaches it: a native window is told through its
// own, and records what it was told.
type hintWindow struct {
	application.Window
	id uint

	mu      sync.Mutex
	told    []string
	emitted []string
	// revisions is what it was told of new catalog revisions, by whichever way reaches it.
	revisions []string
	// labels is what it was told of label answers that changed.
	labels []string
}

func (w *hintWindow) ID() uint { return w.id }

func (w *hintWindow) OnWindowEvent(events.WindowEventType, func(*application.WindowEvent)) func() {
	return func() {}
}

func (w *hintWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.record(&w.told, event.Name, event.Data)
}

func (w *hintWindow) record(into *[]string, name string, data any) {
	encoded, err := json.Marshal(data)
	w.mu.Lock()
	defer w.mu.Unlock()
	if name == "resource/catalog/presentation" && err == nil {
		*into = append(*into, string(encoded))
	}
	if name == "resource/catalog/revision" && err == nil {
		w.revisions = append(w.revisions, string(encoded))
	}
	if name == "resource/shown/changed" && err == nil {
		w.labels = append(w.labels, string(encoded))
	}
}

func (w *hintWindow) heard(from *[]string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(*from)
}

// hintPage is the page of a browser: Wails names it by a client, cannot address it, and sends what it emits to every page.
type hintPage struct{ *hintWindow }

func (p hintPage) ClientID() string { return "client" }

func (p hintPage) EmitEvent(name string, data ...any) bool {
	p.record(&p.emitted, name, data[0])
	return true
}

// presentationFixture is one plugin of one type per document. It counts the calls for a schema.
type presentationFixture struct {
	ctrl      *controller
	wrapper   *ServiceWrapper
	realm     *invocation.WindowRealm
	window    *hintWindow
	provider  *mockProvider
	declared  []resource.ResourceType
	documents map[string]string
	revision  string
	failure   error
	calls     *atomic.Int64
}

func newPresentationFixture(t *testing.T, documents map[string]string, types ...resource.ResourceType) *presentationFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	f := &presentationFixture{ctrl: ctrl, window: &hintWindow{id: 1}, declared: types, documents: documents, revision: "r1", calls: &atomic.Int64{}}
	f.realm = invocation.NewWindowRealm(ctrl.RetireSourceOwner)
	f.wrapper = &ServiceWrapper{Ctrl: ctrl, Realm: f.realm}
	f.provider = &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			catalog := canonicalTestCatalog("proof", "unused")
			catalog.Types, catalog.Revision = f.declared, f.revision
			return catalog, nil
		},
		ResolveSchemaFunc: func(_ context.Context, request resource.SchemaRequest) (resource.SchemaBinding, error) {
			f.calls.Add(1)
			if f.failure != nil {
				return resource.SchemaBinding{}, f.failure
			}
			if document, ok := f.documents[request.Type]; ok {
				return inlineSchemaBinding(document), nil
			}
			return resource.SchemaBinding{State: "absent"}, nil
		},
	}
	registerMockPlugin(ctrl, "p1", f.provider)
	return f
}

// signals is what the fixture's window was told. It waits for the deliveries under way, so it runs inside a bubble.
func (f *presentationFixture) signals(*testing.T) []string {
	synctest.Wait()
	return f.window.heard(&f.window.told)
}

// readAs reads the catalog of a connection as the runtime of a window does.
func (f *presentationFixture) readAs(t *testing.T, window application.Window, connection string) resource.Catalog {
	t.Helper()
	return f.answerTo(t, window, connection).Catalog
}

// answerTo is the whole of what a window is answered.
func (f *presentationFixture) answerTo(t *testing.T, window application.Window, connection string) WindowCatalog {
	t.Helper()
	ctx := context.WithValue(context.Background(), application.WindowKey, window)
	catalog, err := f.wrapper.Catalog(ctx, "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: connection}})
	require.NoError(t, err)
	return catalog
}

func (f *presentationFixture) catalog(t *testing.T) resource.Catalog {
	t.Helper()
	return f.readAs(t, f.window, "conn-1")
}

func (f *presentationFixture) readSchema(t *testing.T, typ string) {
	t.Helper()
	_, err := f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", typ))
	require.NoError(t, err)
}

func presentationOf(t *testing.T, catalog resource.Catalog, typ string) *resource.TypePresentation {
	t.Helper()
	i := slices.IndexFunc(catalog.Types, func(d resource.ResourceType) bool { return d.Type == typ })
	require.GreaterOrEqual(t, i, 0, "the type is kept")
	return catalog.Types[i].Presentation
}

func TestAHintIsServedOnlyFromASchemaTheHostAlreadyHolds(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))

	before := f.catalog(t)
	assert.Equal(t, withheld(declared), presentationOf(t, before, "widgets"))
	assert.Zero(t, before.Dropped.Presentation, "a hint that waits for its schema is not a dropped one")
	require.Zero(t, f.calls.Load(), "reading the catalog, which is all a list does, makes no call for a schema")

	f.readSchema(t, "widgets")
	require.EqualValues(t, 1, f.calls.Load())

	after := f.catalog(t)
	assert.Equal(t, declared, presentationOf(t, after, "widgets"))
	assert.Zero(t, after.Dropped.Presentation)
	require.EqualValues(t, 1, f.calls.Load(), "the held schema is read with no new call")
	assert.Equal(t, declaredPresentation(column("size", "spec", "size")), f.declared[0].Presentation, "the plugin's own answer is not written to")
}

func TestAHintAtAFieldTheSchemaMarksSecretIsNeverServed(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("pin", "spec", "pin"), column("code", "spec", "code"))
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(true)}, presentedType("widgets", declared))

	assert.Empty(t, presentationOf(t, f.catalog(t), "widgets").Columns, "before the schema is held")
	f.readSchema(t, "widgets")

	after := f.catalog(t)
	assert.Equal(t, declaredPresentation(column("size", "spec", "size")), presentationOf(t, after, "widgets"), "only what names a marked value is withheld")
	assert.Equal(t, 1, after.Dropped.Presentation)
}

func TestAHintThatNamesASecretOrNoFieldOfTheSchemaIsDropped(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("token", "spec", "apiToken"), column("mode", "data", "mode"), column("ghost", "spec", "ghost"))
	declared.StatusField = resource.FieldPath{"status", "ghost"}
	declared.ConditionsField.Reason = "seenToken"
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))

	before := f.catalog(t)
	assert.Equal(t, 1, before.Dropped.Presentation, "a name the host refuses is refused with no schema")
	f.readSchema(t, "widgets")

	after := f.catalog(t)
	want := declaredPresentation(column("size", "spec", "size"))
	want.StatusField = nil
	want.ConditionsField.Reason = ""
	assert.Equal(t, want, presentationOf(t, after, "widgets"))
	assert.Equal(t, 1, after.Dropped.Presentation, "one partly dropped block is counted once")
}

// The leaving field names a value a page draws from, so it is judged as every other hint that does. It is judged also where
// it is the one thing wrong with a block, or the only member that names a value.
func TestALeavingFieldIsServedOnlyWhereItNamesADeclaredValueThatIsNoSecret(t *testing.T) {
	leaving := func(path ...string) *resource.TypePresentation {
		return &resource.TypePresentation{LeavingField: path}
	}
	for name, tc := range map[string]struct {
		marked bool
		path   []string
		want   []string
	}{
		"a declared time":  {false, []string{"metadata", "madeAt"}, []string{"metadata", "madeAt"}},
		"a secret's name":  {false, []string{"spec", "apiToken"}, nil},
		"a marked value":   {true, []string{"spec", "pin"}, nil},
		"no field":         {false, []string{"metadata", "ghost"}, nil},
		"a whole object":   {false, []string{"metadata"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(tc.marked)}, presentedType("widgets", leaving(tc.path...)))
			assert.Empty(t, presentationOf(t, f.catalog(t), "widgets").LeavingField, "before the schema is read nothing names a value")
			f.readSchema(t, "widgets")

			assert.Equal(t, resource.FieldPath(tc.want), presentationOf(t, f.catalog(t), "widgets").LeavingField)
		})
	}
}

func TestConditionsWithoutTheirTypeOrStatusAreDroppedWhole(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	declared.ConditionsField.Status = "ghost"
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	after := f.catalog(t)
	assert.Nil(t, presentationOf(t, after, "widgets").ConditionsField)
	assert.Equal(t, 1, after.Dropped.Presentation)
}

func TestATypeWithNoSchemaHasNoHintThatNamesAValue(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	f := newPresentationFixture(t, nil, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	assert.Equal(t, withheld(declared), presentationOf(t, f.catalog(t), "widgets"), "a name alone does not say that a value is no secret")
}

func TestAHintPointsOnlyAtADeclaredScalar(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("spec", "spec"), column("list", "status", "conditions"), column("entry", "labels", "app"))
	declared.CreatedField = resource.FieldPath{"metadata"}
	declared.StatusField = resource.FieldPath{"status"}
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	served := presentationOf(t, f.catalog(t), "widgets")
	assert.Equal(t, []resource.ColumnHint{column("size", "spec", "size")}, served.Columns, "an object would carry every member of it, secret ones too")
	assert.Empty(t, served.CreatedField)
	assert.Empty(t, served.StatusField)
}

func TestConditionsNeedAListWhoseItemsAreAllDescribedAlike(t *testing.T) {
	item := `{"type":"object","properties":{"type":{"type":"string"},"status":{"type":"string"},"reason":{"type":"object"},"message":{"type":"string"}}}`
	for name, tc := range map[string]struct {
		conditions string
		want       *resource.ConditionsHint
	}{
		"a member that is no scalar goes": {
			conditions: `{"type":"array","items":` + item + `}`,
			want:       &resource.ConditionsHint{Path: resource.FieldPath{"status", "conditions"}, Type: "type", Status: "status", Message: "message"},
		},
		"a list whose first item is described apart": {
			conditions: `{"type":"array","prefixItems":[` + item + `],"items":` + item + `}`,
			want:       nil,
		},
		"no list": {conditions: item, want: nil},
	} {
		t.Run(name, func(t *testing.T) {
			document := `{"type":"object","properties":{"status":{"type":"object","properties":{"conditions":` + tc.conditions + `}}}}`
			f := newPresentationFixture(t, map[string]string{"widgets": document}, presentedType("widgets", declaredPresentation()))
			f.readSchema(t, "widgets")

			assert.Equal(t, tc.want, presentationOf(t, f.catalog(t), "widgets").ConditionsField)
		})
	}
}

func TestATypeWithASensitiveHistoryHasNoHintThatNamesAValue(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	sensitive := presentedType("widgets", declared)
	sensitive.History = &resource.HistoryPolicy{Sensitive: true}
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, sensitive)
	f.readSchema(t, "widgets")

	served := f.catalog(t)
	assert.Equal(t, withheld(declared), presentationOf(t, served, "widgets"))
	assert.Equal(t, 1, served.Dropped.Presentation)
}

func TestAHeldSchemaOfAnOlderRepresentationRevisionServesNoHint(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")
	require.Len(t, presentationOf(t, f.catalog(t), "widgets").Columns, 1)

	next := presentedType("widgets", declared)
	next.Representations = []resource.Representation{{ID: "native", Revision: "r2"}}
	f.declared = []resource.ResourceType{next}
	assert.Equal(t, withheld(declared), presentationOf(t, f.catalog(t), "widgets"))
}

// A verdict is served under the catalog revision it was made under, and goes with a later read that fails.
func TestAVerdictThatNoLongerHoldsServesNoHint(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	for name, change := range map[string]func(t *testing.T, f *presentationFixture){
		"the catalog moved to another revision": func(_ *testing.T, f *presentationFixture) { f.revision = "r2" },
		"the read after it failed": func(t *testing.T, f *presentationFixture) {
			time.Sleep(resourcecatalog.Freshness)
			f.failure = errors.New("no schema today")
			_, _ = f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", "widgets"))
			require.EqualValues(t, 2, f.calls.Load())
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
				f.readSchema(t, "widgets")
				require.Equal(t, declared, presentationOf(t, f.catalog(t), "widgets"))

				change(t, f)

				assert.Equal(t, withheld(declared), presentationOf(t, f.catalog(t), "widgets"))
			})
		})
	}
}

// A catalog can be read after a new schema is published and before the host has judged it. That read is answered with
// the verdict there is, and is told when that one is replaced.
func TestAReadBetweenANewSchemaAndItsVerdictIsToldOfTheReplacement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		declared := declaredPresentation(column("size", "spec", "size"))
		f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
		var park atomic.Bool
		parked, release := make(chan struct{}), make(chan struct{})
		f.ctrl.schemas.OnResolved(func(published resourcecatalog.Publication) {
			if park.Load() {
				close(parked)
				<-release
			}
			f.ctrl.schemaResolved(published)
		})
		f.catalog(t)
		f.readSchema(t, "widgets")
		require.Equal(t, declared, presentationOf(t, f.catalog(t), "widgets"))
		before := f.signals(t)

		time.Sleep(resourcecatalog.Freshness)
		// The new schema marks the value the one column names.
		f.documents = map[string]string{"widgets": strings.Replace(presentationSchema(false), `"size":{"type":"integer"}`, `"size":{"type":"integer","writeOnly":true}`, 1)}
		park.Store(true)
		read := make(chan error, 1)
		go func() {
			_, err := f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", "widgets"))
			read <- err
		}()
		<-parked
		other := &hintWindow{id: 2}
		assert.Len(t, presentationOf(t, f.readAs(t, other, "conn-1"), "widgets").Columns, 1)
		close(release)
		require.NoError(t, <-read)
		synctest.Wait()

		const withdrawn = `{"pluginId":"p1","connectionId":"conn-1","type":"widgets","withdrawn":true}`
		assert.Equal(t, []string{withdrawn}, f.signals(t)[len(before):])
		assert.Equal(t, []string{withdrawn}, other.heard(&other.told))
		assert.Empty(t, presentationOf(t, f.readAs(t, other, "conn-1"), "widgets").Columns)
	})
}

// An authority can be replaced with no change of the catalog revision: the hints read under the old one are withdrawn.
func TestAHintIsWithdrawnWhenItsAuthorityIsReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		epoch := bindingTestEpoch(t)
		declared := declaredPresentation(column("size", "spec", "size"))
		presented := func(backing string) resource.Catalog {
			catalog := bindingTestCatalog(t, epoch, "unchanged", backing)
			catalog.Types[0].DefaultRepresentation = catalog.Types[0].Representations[0].ID
			catalog.Types[0].Presentation = declared
			return catalog
		}
		f := newPresentationFixture(t, nil)
		catalog := presented("before")
		f.provider.ResolveSchemaFunc = func(context.Context, resource.SchemaRequest) (resource.SchemaBinding, error) {
			return inlineSchemaBinding(presentationSchema(false)), nil
		}
		registerMockPlugin(f.ctrl, "p1", &bindingTestProvider{mockProvider: f.provider, catalog: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			return catalog, nil
		}})
		route := bindingTestRequest().Route
		f.readAs(t, f.window, route.Connection)
		representation := catalog.Types[0].Representations[0]
		_, err := f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", resource.SchemaRequest{Route: route, Type: "objects", Target: resource.SchemaTarget{Representation: &representation}})
		require.NoError(t, err)
		require.Len(t, presentationOf(t, f.readAs(t, f.window, route.Connection), "objects").Columns, 1)
		before := f.signals(t)

		catalog = presented("after")
		_, err = f.ctrl.ResolveTarget(testInvocationContext(), "p1", bindingTestRequest())
		require.NoError(t, err)

		assert.Equal(t, []string{`{"pluginId":"p1","connectionId":"binding-route","type":"objects","withdrawn":true}`}, f.signals(t)[len(before):])
	})
}

// A signal names a plugin, a connection and a type, so it goes only to the native windows that were served that
// connection's catalog. A page of a browser cannot be addressed: what is emitted to it is heard by every page, so it
// names nothing.
func TestASignalReachesOnlyTheWindowsThatHoldTheCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		declared := declaredPresentation(column("size", "spec", "size"))
		f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
		elsewhere, closed, page := &hintWindow{id: 2}, &hintWindow{id: 3}, hintPage{&hintWindow{id: 4}}
		f.catalog(t)
		f.readAs(t, elsewhere, "conn-2")
		f.readAs(t, closed, "conn-1")
		f.readAs(t, page, "conn-1")
		closedScope, err := f.realm.AdmitWindow(closed)
		require.NoError(t, err)
		f.ctrl.RetireSourceOwner(closedScope.Principal().Owner())

		f.readSchema(t, "widgets")

		assert.Equal(t, []string{`{"pluginId":"p1","connectionId":"conn-1","type":"widgets","withdrawn":false}`}, f.signals(t))
		assert.Empty(t, elsewhere.heard(&elsewhere.told), "a window that holds another connection learns nothing")
		assert.Empty(t, closed.heard(&closed.told), "a window that is gone is told nothing")
		assert.Empty(t, page.heard(&page.told))
		assert.Equal(t, []string{`{"pluginId":"","connectionId":"","withdrawn":false}`}, page.heard(&page.emitted))
	})
}

func TestAWindowIsToldWhenAHintItWasServedNoLongerHolds(t *testing.T) {
	const (
		added     = `{"pluginId":"p1","connectionId":"conn-1","type":"widgets","withdrawn":false}`
		withdrawn = `{"pluginId":"p1","connectionId":"conn-1","type":"widgets","withdrawn":true}`
	)
	declared := declaredPresentation(column("size", "spec", "size"))
	serve := func(t *testing.T) *presentationFixture {
		t.Helper()
		f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
		f.catalog(t)
		require.Empty(t, f.signals(t))
		f.readSchema(t, "widgets")
		require.Equal(t, []string{added}, f.signals(t), "a schema read adds hints: the window may show them on its next visit")
		require.Equal(t, declared, presentationOf(t, f.catalog(t), "widgets"))
		return f
	}
	read := func(f *presentationFixture) {
		time.Sleep(resourcecatalog.Freshness)
		_, _ = f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", "widgets"))
	}

	t.Run("not when the schema reads the same", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := serve(t)
			read(f)
			assert.Equal(t, []string{added}, f.signals(t))
		})
	})
	t.Run("when the schema changed, after a catalog read of the old verdict", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := serve(t)
			time.Sleep(resourcecatalog.Freshness)
			f.catalog(t)
			f.documents = map[string]string{"widgets": presentationSchema(true)}
			read(f)
			assert.Equal(t, []string{added, withdrawn}, f.signals(t)[:2])
		})
	})
	t.Run("when the schema read fails", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := serve(t)
			f.failure = errors.New("no schema today")
			read(f)
			assert.Equal(t, []string{added, withdrawn}, f.signals(t))
		})
	})
	t.Run("when a catalog read finds another revision", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := serve(t)
			f.revision = "r2"
			f.catalog(t)
			assert.Equal(t, []string{added, withdrawn}, f.signals(t))
		})
	})
	t.Run("when another call finds another revision", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			f := serve(t)
			f.revision = "r2"
			_, err := f.ctrl.ResolveTarget(testInvocationContext(), "p1", ResolveTargetRequest{Route: resource.AccessRoute{Connection: "conn-1"}, Type: "widgets"})
			require.NoError(t, err)
			assert.Equal(t, []string{added, withdrawn}, f.signals(t))
		})
	})
}

// Every way a block leaves the host process: the window's catalog read, the observation that the connection broker hands
// another plugin and the relay reads, the schema answers, the schema binding, the signal and the log.
func TestNoServingPathCarriesAHintThatWasNotAdmitted(t *testing.T) {
	synctest.Test(t, noServingPathCarriesAHintThatWasNotAdmitted)
}

func noServingPathCarriesAHintThatWasNotAdmitted(t *testing.T) {
	marked, named := column("pin", "spec", "pin"), column("token", "spec", "apiToken")
	marked.Title, named.Title = "UNVETTED-MARKED", "UNVETTED-NAMED"
	declared := declaredPresentation(column("size", "spec", "size"), marked, named)
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(true)}, presentedType("widgets", declared))
	sink, logger := recordingLogger()
	f.ctrl.logger = logger
	route := resource.AccessRoute{Connection: "conn-1"}
	request := targetedSchemaRequest("conn-1", "widgets")
	sent := map[string]any{}

	read := func(stage string) {
		host, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: route})
		require.NoError(t, err)
		sent[stage+" catalog"] = host
		sent[stage+" window"] = f.catalog(t)
	}
	read("before")

	editor, err := f.ctrl.ResolveEditorSchema(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	sent["editor schema"] = editor
	binding, err := f.ctrl.ResolveSchema(testInvocationContext(), "p1", request)
	require.NoError(t, err)
	sent["schema"] = binding
	view := viewdata.SchemaBinding{Plugin: "p1", Connection: "conn-1", Type: "widgets"}
	ctx, err := f.ctrl.schemaViews.Admit(testInvocationContext(), view)
	require.NoError(t, err)
	call, ok := invocation.FromContext(ctx)
	require.True(t, ok)
	reader, err := f.ctrl.schemaViews.Reader(ctx, access.AudienceOf(call.Principal()), view)
	require.NoError(t, err)
	payload, err := reader.Read(ctx, false)
	require.NoError(t, err)
	sent["schema binding"] = payload
	read("after")

	observed, _, err := f.ctrl.ObserveCatalog(testInvocationContext(), "p1", route)
	require.NoError(t, err)
	require.Nil(t, presentationOf(t, observed, "widgets"), "a borrower and an agent draw nothing, so they are sent no block")
	sent["observation"] = observed
	sent["signals"] = f.signals(t)
	sent["log"] = loggedLines(sink)

	for path, answer := range sent {
		encoded, marshalErr := json.Marshal(answer)
		require.NoError(t, marshalErr, path)
		assert.NotContains(t, string(encoded), "UNVETTED", path)
	}
}

// A provider inside the host process skips the SDK's decoder, so the host's own check of a decoded block is what
// refuses one here. A block that a remote plugin sends is the decoder's to drop.
func TestABlockOutsideItsBoundsThatReachesTheHostDecodedIsDroppedAndItsTypeKept(t *testing.T) {
	columns := make([]resource.ColumnHint, resource.MaxPresentationColumns+1)
	for i := range columns {
		columns[i] = column("c"+strings.Repeat("x", i), "spec", "size")
	}
	hidden := declaredPresentation(column("size", "spec", "size"))
	hidden.Columns[0].Title = "Size\u202e"
	f := newPresentationFixture(t, nil, presentedType("widgets", declaredPresentation(columns...)), presentedType("gadgets", hidden))
	sink, logger := recordingLogger()
	f.ctrl.logger = logger

	served := f.catalog(t)
	assert.Nil(t, presentationOf(t, served, "widgets"))
	assert.Nil(t, presentationOf(t, served, "gadgets"))
	assert.Equal(t, 2, served.Dropped.Presentation)
	f.catalog(t)

	var lines []string
	for _, line := range loggedLines(sink) {
		if strings.Contains(line, "presentation") {
			lines = append(lines, line)
		}
	}
	require.Len(t, lines, 1, "a developer is told once, not on every read of the catalog")
	assert.Contains(t, lines[0], "types=2")
	assert.NotContains(t, lines[0], "Size", "no text of the plugin's")
}

// The shapes of the two first-party catalogs as their SDK v0.58.0 builds send them: types with no presentation.
func TestACatalogWithNoPresentationIsServedAsThePluginSentIt(t *testing.T) {
	clustered := schemaTestType("group/v1/widgets", true)
	clustered.QueryDimensions = []resource.Dimension{{Name: "area", AllowEmpty: true}}
	clustered.IdentityDimensions = []resource.Dimension{{Name: "area", AllowEmpty: true}}
	clustered.ShortNames, clustered.Categories = []string{"wd"}, []string{"workloads"}
	clustered.NativeAuthorityHint = &resource.NativeAuthorityHint{Scheme: "fixture", ID: "one", Continuity: resource.ContinuityStableNative}
	cloud := schemaTestType("service::gadget", true)
	cloud.QueryDimensions = []resource.Dimension{{Name: "account"}, {Name: "region"}}
	cloud.IdentityDimensions = []resource.Dimension{{Name: "account"}, {Name: "region"}}
	cloud.Capabilities = []resource.Capability{{Operation: resource.OperationGet}, {Operation: resource.OperationEnumerate}}
	for _, typ := range []*resource.ResourceType{&clustered, &cloud} {
		for i := range typ.Capabilities {
			for _, dimension := range typ.QueryDimensions {
				typ.Capabilities[i].Scope = append(typ.Capabilities[i].Scope, resource.ScopeConstraint{Dimension: dimension.Name, Match: "any"})
			}
		}
	}
	f := newPresentationFixture(t, nil, clustered, cloud)

	served := f.catalog(t)
	assert.Equal(t, []resource.ResourceType{clustered, cloud}, served.Types)
	assert.Zero(t, served.Dropped)
	require.Zero(t, f.calls.Load())
}

// Through the SDK's own transport: the host announces that it reads presentation, so a plugin built on the SDK sends
// the block. (An SDK server refuses a block that breaks a bound before it sends it, and the SDK's decoder drops one
// that another server sends.)
func TestAPluginSendsPresentationOverTheWire(t *testing.T) {
	kept := declaredPresentation(column("size", "spec", "size"))
	kept.StatusConditions = conditionWords()
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", kept))

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(resourceplugin.ServerOptions()...)
	resourceplugin.RegisterServer(server, f.provider)
	go func() { _ = server.Serve(listener) }()
	connection, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close(); server.Stop(); _ = listener.Close() })
	registerMockPlugin(f.ctrl, "p1", resourceplugin.NewClient(connection))

	served := f.catalog(t)
	assert.Equal(t, withheld(kept), presentationOf(t, served, "widgets"), "the block travels, and waits for its schema")
	assert.Zero(t, served.Dropped.Presentation)

	f.readSchema(t, "widgets")
	assert.Equal(t, kept, presentationOf(t, f.catalog(t), "widgets"))
}

func TestConditionsThatHaveNoStatusMemberAreServedWithNoWords(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	declared.ConditionsField.Status = ""
	declared.ConditionsField.WithoutStatus = true
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	served := presentationOf(t, f.catalog(t), "widgets")
	require.NotNil(t, served.ConditionsField)
	assert.True(t, served.ConditionsField.WithoutStatus)
	assert.Equal(t, declared.ConditionsField.Message, served.ConditionsField.Message)
	assert.Empty(t, served.StatusConditions, "there is no status to say a word of")
}
