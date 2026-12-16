package resource

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resource "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The owner of the schema arm (schema_view_owner.go): the controller's catalog, read as the editor's schema has always been read, for the readers of a binding.

func schemaViewBinding(typ, path string) viewdata.SchemaBinding {
	return viewdata.SchemaBinding{Plugin: "p1", Connection: "conn-1", Type: typ, Path: path}
}

// schemaViewReaderOf admits the host for the binding and makes the reader that the arm would make for it.
func schemaViewReaderOf(t *testing.T, ctrl *controller, binding viewdata.SchemaBinding) (viewdata.SchemaReader, invocation.Principal) {
	t.Helper()
	ctx, err := ctrl.schemaViews.Admit(testInvocationContext(), binding)
	require.NoError(t, err)
	request, ok := invocation.FromContext(ctx)
	require.True(t, ok)
	reader, err := ctrl.schemaViews.Reader(ctx, access.AudienceOf(request.Principal()), binding)
	require.NoError(t, err)
	return reader, request.Principal()
}

func countingSchemaProvider(calls *atomic.Int64) *mockProvider {
	return &mockProvider{CatalogFunc: schemaTestCatalog(), ResolveSchemaFunc: func(ctx context.Context, request resource.SchemaRequest) (resource.SchemaBinding, error) {
		calls.Add(1)
		return schemaTestResolver(editorTestDocument)(ctx, request)
	}}
}

func TestASchemaBindingReadsTheDocumentOfTheWholeTypeAsTheEditorsSchemaIsRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var calls atomic.Int64
	registerMockPlugin(ctrl, "p1", countingSchemaProvider(&calls))
	reader, opener := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", ""))

	payload, err := reader.Read(t.Context())
	require.NoError(t, err)
	editor, err := ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", "available"))
	require.NoError(t, err)
	require.Equal(t, schemaDocumentPayload(editor), payload, "the binding tells what the editor's schema tells for the type's default representation")
	require.Equal(t, viewdata.SchemaAvailable, payload.Status)
	require.NotNil(t, payload.Document)
	require.Regexp(t, `^#/definitions/n[0-9]+$`, payload.Root)
	require.Nil(t, payload.Field)
	require.Empty(t, payload.Fields)

	// The reader reads as the audience's class and not as the window that opened it, whose end is not the end of the upstream.
	held, ok := reader.(*schemaViewReader)
	require.True(t, ok)
	own := held.scope.Principal()
	require.NotEqual(t, opener.Owner(), own.Owner())
	require.Equal(t, invocation.KindWindow, own.Kind())
	require.Equal(t, access.AudienceOf(opener), access.AudienceOf(own))
}

func TestASchemaBindingWithAPathReadsTheFieldItNamesAndTheFieldsBelowIt(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var calls atomic.Int64
	registerMockPlugin(ctrl, "p1", countingSchemaProvider(&calls))

	root, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", "/spec"))
	payload, err := root.Read(t.Context())
	require.NoError(t, err)
	require.Equal(t, viewdata.SchemaAvailable, payload.Status)
	require.NotNil(t, payload.Field)
	require.Equal(t, "spec", payload.Field.Segment.Name)
	require.Len(t, payload.Fields, 1)
	require.Equal(t, "replicas", payload.Fields[0].Segment.Name)
	require.Nil(t, payload.Document, "a path asks for a field, and the document of the whole type is not its answer")
	require.NotNil(t, payload.Overlay)

	leaf, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", "/spec/replicas"))
	payload, err = leaf.Read(t.Context())
	require.NoError(t, err)
	require.Equal(t, []string{"integer"}, payload.Field.Types)
	require.Empty(t, payload.Fields)

	missing, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", "/spec/nothing"))
	payload, err = missing.Read(t.Context())
	require.NoError(t, err, "a path that the schema does not have is what the catalog found, and an answer")
	require.Equal(t, viewdata.SchemaInvalid, payload.Status)
	require.Equal(t, "INVALID_REQUEST", payload.Code)
	require.Nil(t, payload.Field)
}

func TestASchemaBindingTellsWhatTheCatalogFoundWhenThereIsNoSchemaToRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var calls atomic.Int64
	registerMockPlugin(ctrl, "p1", countingSchemaProvider(&calls))
	for _, typ := range []string{"absent", "unavailable", "unsupported"} {
		for _, path := range []string{"", "/spec"} {
			reader, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding(typ, path))
			payload, err := reader.Read(t.Context())
			require.NoError(t, err, typ+path)
			editor, err := ctrl.ResolveEditorSchema(testInvocationContext(), "p1", targetedSchemaRequest("conn-1", typ))
			require.NoError(t, err)
			require.Equal(t, viewdata.SchemaStatus(editor.Status), payload.Status, "the status is the editor's, for a binding with a path as for one without: "+typ+path)
			require.Equal(t, editor.Code, payload.Code, typ+path)
			require.Nil(t, payload.Document, typ+path)
			require.Empty(t, payload.Fields, typ+path)
		}
	}

	unknown, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("nothing", ""))
	_, err := unknown.Read(t.Context())
	require.Equal(t, "NOT_FOUND", resource.ErrorCode(err))
	undeclared, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("nodefault", ""))
	_, err = undeclared.Read(t.Context())
	require.Equal(t, "UNSUPPORTED", resource.ErrorCode(err), "a type with no default representation names no schema")
}

func TestTheReaderFollowsTheCatalogByItsRevisionAndByNothingElse(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx := testInvocationContext()
	request := targetedSchemaRequest("conn-1", "available")
	catalog, err := schemaTestCatalog()(ctx, resource.CatalogRequest{Route: request.Route})
	require.NoError(t, err)
	var calls atomic.Int64
	registerMockPlugin(ctrl, "p1", &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) { return catalog, nil },
		ResolveSchemaFunc: func(ctx context.Context, request resource.SchemaRequest) (resource.SchemaBinding, error) {
			calls.Add(1)
			return schemaTestResolver(editorTestDocument)(ctx, request)
		},
	})
	read := ResolveTargetRequest{Route: request.Route, Type: request.Type}
	_, err = ctrl.ResolveTarget(ctx, "p1", read)
	require.NoError(t, err)

	reader, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", ""))
	var changed atomic.Int64
	stop := reader.Follow(func() { changed.Add(1) })
	other, _ := schemaViewReaderOf(t, ctrl, viewdata.SchemaBinding{Plugin: "p1", Connection: "conn-2", Type: "available", Path: ""})
	var elsewhere atomic.Int64
	stopOther := other.Follow(func() { elsewhere.Add(1) })

	_, err = ctrl.ResolveTarget(ctx, "p1", read)
	require.NoError(t, err)
	require.Zero(t, changed.Load(), "a catalog that is the same revision is no event")

	catalog.Revision, err = resource.BindCatalogRevision(bindingTestEpoch(t), "replacement")
	require.NoError(t, err)
	_, err = ctrl.ResolveTarget(ctx, "p1", read)
	require.Error(t, err, "the first observation of a catalog that changed revision ends the target that was read from the old one")
	require.Equal(t, int64(1), changed.Load(), "the revision changed once")
	require.Zero(t, elsewhere.Load(), "the catalog of another connection did not change")

	stop()
	stopOther()
	catalog.Revision, err = resource.BindCatalogRevision(bindingTestEpoch(t), "another")
	require.NoError(t, err)
	_, _ = ctrl.ResolveTarget(ctx, "p1", read)
	require.Equal(t, int64(1), changed.Load(), "a reader that stopped following is told nothing")
}

func TestOpeningAListReadsNoSchema(t *testing.T) {
	var calls atomic.Int64
	ctrl, _, provider, target := sourceTestFixture(t, func(provider *scriptedSourceProvider) {
		provider.ResolveSchemaFunc = func(context.Context, resource.SchemaRequest) (resource.SchemaBinding, error) {
			calls.Add(1)
			return resource.SchemaBinding{State: "absent"}, nil
		}
	})
	opened := sourceTestOpen(t, ctrl, target)
	require.NotEmpty(t, opened.ViewID)
	sourceNextOpen(t, provider)
	require.Zero(t, calls.Load(), "a list shows the columns the plugin declares: opening one makes no call for a schema")
	require.Zero(t, ctrl.SchemaArm().Upstreams())
}

func TestOnlyAPersonAndAPluginReadSchemasThroughABindingAndTheBoundarysRefusalIsForbidden(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	ctx, err := ctrl.schemaViews.Admit(testInvocationContext(), schemaViewBinding("available", ""))
	require.NoError(t, err)
	for name, audience := range map[string]access.Audience{
		"an agent":            access.AudienceOf(invocation.ForAgent("s1").Principal()),
		"a caller of no rule": access.AudienceOf(invocation.Principal{}),
	} {
		_, err = ctrl.schemaViews.Reader(ctx, audience, schemaViewBinding("available", ""))
		require.Equal(t, "FORBIDDEN", resource.ErrorCode(err), name)
	}
	require.Equal(t, "FORBIDDEN", resource.ErrorCode(schemaCoded(apperror.Forbidden("Access denied", "no"))))
	require.NoError(t, schemaCoded(nil))
}
