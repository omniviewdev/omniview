package resource

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	resourceplugin "github.com/omniviewdev/plugin-sdk/pkg/resource/v2/plugin"
)

// presentationDocument describes every field the hints of these tests name. spec.pin and spec.code are the two innocent
// names that a marked document declares secret.
const presentationDocument = `{"type":"object","properties":{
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

// presentationFixture is one plugin of one type per document. It counts the calls for a schema.
type presentationFixture struct {
	ctrl     *controller
	provider *mockProvider
	declared []resource.ResourceType
	calls    *atomic.Int64
}

func newPresentationFixture(t *testing.T, documents map[string]string, types ...resource.ResourceType) *presentationFixture {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	f := &presentationFixture{ctrl: ctrl, declared: types, calls: &atomic.Int64{}}
	f.provider = &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) {
			catalog := canonicalTestCatalog("proof", "unused")
			catalog.Types = f.declared
			return catalog, nil
		},
		ResolveSchemaFunc: func(_ context.Context, request resource.SchemaRequest) (resource.SchemaBinding, error) {
			f.calls.Add(1)
			if document, ok := documents[request.Type]; ok {
				return inlineSchemaBinding(document), nil
			}
			return resource.SchemaBinding{State: "absent"}, nil
		},
	}
	registerMockPlugin(ctrl, "p1", f.provider)
	return f
}

func (f *presentationFixture) catalog(t *testing.T) resource.Catalog {
	t.Helper()
	catalog, err := f.ctrl.Catalog(testInvocationContext(), "p1", resource.CatalogRequest{Route: resource.AccessRoute{Connection: "conn-1"}})
	require.NoError(t, err)
	return catalog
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
	assert.Equal(t, withheld(declared), presentationOf(t, after, "widgets"), "a document that fails the hint gate shows no hinted value")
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

func TestConditionsWithoutTheirTypeOrStatusAreDroppedWhole(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"))
	declared.ConditionsField.Status = "ghost"
	f := newPresentationFixture(t, map[string]string{"widgets": presentationSchema(false)}, presentedType("widgets", declared))
	f.readSchema(t, "widgets")

	after := f.catalog(t)
	assert.Nil(t, presentationOf(t, after, "widgets").ConditionsField)
	assert.Equal(t, 1, after.Dropped.Presentation)
}

func TestATypeWithNoSchemaKeepsTheHintsThatPassTheNameRules(t *testing.T) {
	declared := declaredPresentation(column("size", "spec", "size"), column("secret", "spec", "clientSecret"))
	want := declaredPresentation(column("size", "spec", "size"))

	t.Run("once a read has found none", func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", declared))
		assert.Empty(t, presentationOf(t, f.catalog(t), "widgets").Columns, "the host does not know yet that there is none")
		f.readSchema(t, "widgets")
		assert.Equal(t, want, presentationOf(t, f.catalog(t), "widgets"))
	})

	t.Run("at once for a plugin that resolves no schema", func(t *testing.T) {
		f := newPresentationFixture(t, nil, presentedType("widgets", declared))
		registerMockPlugin(f.ctrl, "p1", &schemalessProvider{f.provider})
		assert.Equal(t, want, presentationOf(t, f.catalog(t), "widgets"))
		require.Zero(t, f.calls.Load())
	})
}

// schemalessProvider states what it can do, and resolving a schema is not among it.
type schemalessProvider struct{ *mockProvider }

func (*schemalessProvider) Features(context.Context) (resource.FeatureSet, error) {
	return resource.FeatureSet{}, nil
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

func TestABlockOutsideItsBoundsIsDroppedAndItsTypeKept(t *testing.T) {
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
