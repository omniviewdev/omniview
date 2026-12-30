package resource

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"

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

	payload, err := reader.Read(t.Context(), false)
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
	payload, err := root.Read(t.Context(), false)
	require.NoError(t, err)
	require.Equal(t, viewdata.SchemaAvailable, payload.Status)
	require.NotNil(t, payload.Field)
	require.Equal(t, "spec", payload.Field.Segment.Name)
	require.Len(t, payload.Fields, 1)
	require.Equal(t, "replicas", payload.Fields[0].Segment.Name)
	require.Nil(t, payload.Document, "a path asks for a field, and the document of the whole type is not its answer")
	require.NotNil(t, payload.Overlay)

	leaf, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", "/spec/replicas"))
	payload, err = leaf.Read(t.Context(), false)
	require.NoError(t, err)
	require.Equal(t, []string{"integer"}, payload.Field.Types)
	require.Empty(t, payload.Fields)

	missing, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", "/spec/nothing"))
	payload, err = missing.Read(t.Context(), false)
	require.NoError(t, err, "a path that the schema does not have is what the catalog found, and an answer")
	require.Equal(t, viewdata.SchemaInvalid, payload.Status)
	require.Equal(t, "INVALID_REQUEST", payload.Code)
	require.Nil(t, payload.Field)
}

func TestASchemaBindingWithholdsHintsThatPathPrivacyForbids(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	registerMockPlugin(ctrl, "p1", &mockProvider{CatalogFunc: schemaTestCatalog(), ResolveSchemaFunc: schemaTestResolver(privateHintsDocument)})
	read := func(pointer string) viewdata.SchemaPayload {
		t.Helper()
		reader, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("available", pointer))
		payload, err := reader.Read(t.Context(), false)
		require.NoError(t, err)
		require.Equal(t, viewdata.SchemaAvailable, payload.Status, pointer)
		require.NotNil(t, payload.Field, pointer)
		return payload
	}
	for _, pointer := range []string{"/spec", "/spec/password", "/spec/apiToken", "/data", "/data/key", "/settings", "/spec/list"} {
		requireNoSchemaHints(t, pointer, *read(pointer).Field)
	}
	// A map value named by a private key, and the fields below a private name.
	requireNoSchemaHints(t, "/spec/config/token", *read("/spec/config/token").Field)
	credentials := read("/spec/credentials")
	requireNoSchemaHints(t, "/spec/credentials", *credentials.Field)
	requireNoSchemaHints(t, "/spec/credentials user", schemaFieldsByName(credentials.Fields)["user"])
	// The same reads keep the hints of public fields.
	require.Equal(t, "1", string(read("/spec/replicas").Field.Default))
	require.Equal(t, `"x"`, string(read("/spec/config/mode").Field.Default))
	spec := schemaFieldsByName(read("/spec").Fields)
	require.Equal(t, "1", string(spec["replicas"].Default))
	requireNoSchemaHints(t, "/spec password", spec["password"])
}

func TestASchemaBindingTellsWhatTheCatalogFoundWhenThereIsNoSchemaToRead(t *testing.T) {
	ctrl, _ := newTestControllerWithEmitter(t)
	var calls atomic.Int64
	registerMockPlugin(ctrl, "p1", countingSchemaProvider(&calls))
	for _, typ := range []string{"absent", "unavailable", "unsupported"} {
		for _, path := range []string{"", "/spec"} {
			reader, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding(typ, path))
			payload, err := reader.Read(t.Context(), false)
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
	_, err := unknown.Read(t.Context(), false)
	require.Equal(t, "NOT_FOUND", resource.ErrorCode(err))
	undeclared, _ := schemaViewReaderOf(t, ctrl, schemaViewBinding("nodefault", ""))
	_, err = undeclared.Read(t.Context(), false)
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
	stop := reader.Follow(func() { changed.Add(1) }, func() {})
	other, _ := schemaViewReaderOf(t, ctrl, viewdata.SchemaBinding{Plugin: "p1", Connection: "conn-2", Type: "available", Path: ""})
	var elsewhere atomic.Int64
	stopOther := other.Follow(func() { elsewhere.Add(1) }, func() {})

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

func TestSchemaAndSourceViewsShareWindowCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		window, ctx := windowScope(t, ctrl)
		arm, schemas := ctrl.ViewArm(), ctrl.SchemaArm()
		list, err := arm.Open(ctx, resourcesBindingOf(target), viewdata.Reader{})
		require.NoError(t, err)
		sourceNextOpen(t, provider)
		binding := schemaViewBinding(target.Target.Type, "")
		for range viewdata.MaxWindowViews - 1 {
			_, err = schemas.Open(ctx, binding, viewdata.Reader{})
			require.NoError(t, err)
		}
		_, err = schemas.Open(ctx, binding, viewdata.Reader{})
		require.Equal(t, "RESOURCE_LIMIT", resource.ErrorCode(err))
		require.NoError(t, arm.Close(ctx, list.ViewID))
		last, err := schemas.Open(ctx, binding, viewdata.Reader{})
		require.NoError(t, err)
		_, err = arm.Open(ctx, resourcesBindingOf(target), viewdata.Reader{})
		require.Equal(t, "RESOURCE_LIMIT", resource.ErrorCode(err))
		require.NoError(t, schemas.Close(ctx, last.ViewID))
		_, err = arm.Open(ctx, resourcesBindingOf(target), viewdata.Reader{})
		require.NoError(t, err)
		ctrl.RetireSourceOwner(window.Principal().Owner())
		_, err = schemas.Open(ctx, binding, viewdata.Reader{})
		require.Equal(t, "NOT_FOUND", resource.ErrorCode(err))
	})
}

// The page retries every pull with its original cursor, as after a lost reply.
func openSchemaPage(t *testing.T, ctrl *controller, read ResolveTargetRequest) (context.Context, viewdata.Opened, func() viewdata.Batch) {
	t.Helper()
	window, ctx := windowScope(t, ctrl)
	owner := window.Principal().Owner()
	d := newDeliveryUnderTest()
	ctrl.sources.delivery = d.Delivery
	ctrl.schemaArm = viewdata.NewSchemaArm(ctrl.schemaViews, d.Delivery, viewdata.WithAnswerClock(d.clock.Now))
	d.windows.reach(owner, &deliveredPage{deliveredWindow: newDeliveredWindow()})
	binding := viewdata.SchemaBinding{Plugin: "p1", Connection: read.Route.Connection, Type: read.Type}
	view, err := ctrl.schemaArm.Open(ctx, binding, viewdata.Reader{})
	require.NoError(t, err)
	return ctx, view, func() viewdata.Batch { return d.pageBatch(owner, view.ViewID, view.PullCursor) }
}

func TestSchemaViewReadsOncePerRevisionEvenWhenCatalogMovesDuringRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		epoch := bindingTestEpoch(t)
		first := bindingTestCatalog(t, epoch, "first", "backing")
		first.Types[0].DefaultRepresentation = first.Types[0].Representations[0].ID
		second := bindingTestCatalog(t, epoch, "second", "backing")
		second.Types[0].DefaultRepresentation = first.Types[0].DefaultRepresentation
		var active atomic.Pointer[resource.Catalog]
		active.Store(&first)
		var calls atomic.Int32
		release := make(chan struct{})
		registerMockPlugin(ctrl, "p1", &mockProvider{
			CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) { return *active.Load(), nil },
			ResolveSchemaFunc: func(context.Context, resource.SchemaRequest) (resource.SchemaBinding, error) {
				if calls.Add(1) == 1 {
					<-release
					return inlineSchemaBinding(editorTestDocument), nil
				}
				return inlineSchemaBinding(`{"type":"boolean"}`), nil
			},
		})
		read := bindingTestRequest()
		ctx, view, pull := openSchemaPage(t, ctrl, read)
		synctest.Wait()
		require.Equal(t, int32(1), calls.Load())
		active.Store(&second)
		for range 2 {
			_, err := ctrl.ResolveTarget(ctx, "p1", read)
			require.NoError(t, err)
		}
		close(release)
		synctest.Wait()
		require.Equal(t, int32(2), calls.Load())
		require.NoError(t, ctrl.schemaArm.Sync(ctx, view.ViewID))
		synctest.Wait()
		reply := pull()
		require.Len(t, reply.Events, 1)
		require.NotNil(t, reply.Events[0].Schema)
		require.NotNil(t, reply.Events[0].Schema.Document)
		require.Contains(t, string(reply.Events[0].Schema.Document.Schema), `"boolean"`)
	})
}

func TestSchemaViewResumesAfterRestartWithUnchangedCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _ := newTestControllerWithEmitter(t)
		catalog := bindingTestCatalog(t, bindingTestEpoch(t), "one", "backing")
		catalog.Types[0].DefaultRepresentation = catalog.Types[0].Representations[0].ID
		var calls atomic.Int32
		registerMockPlugin(ctrl, "p1", &mockProvider{
			CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) { return catalog, nil },
			ResolveSchemaFunc: func(context.Context, resource.SchemaRequest) (resource.SchemaBinding, error) {
				if calls.Add(1) == 1 {
					return inlineSchemaBinding(editorTestDocument), nil
				}
				return inlineSchemaBinding(`{"type":"boolean"}`), nil
			},
		})
		read := bindingTestRequest()
		ctx, view, pull := openSchemaPage(t, ctrl, read)
		synctest.Wait()
		require.NoError(t, ctrl.schemaArm.Sync(ctx, view.ViewID))
		synctest.Wait()
		first := pull()
		require.Len(t, first.Events, 1)
		require.NotNil(t, first.Events[0].Schema)
		require.Equal(t, int32(1), calls.Load())

		release, err := ctrl.fenceStoppedRoute(nil, "p1", read.Route.Connection, nil)
		require.NoError(t, err)
		synctest.Wait()
		require.Equal(t, int32(1), calls.Load(), "a stopped route must not be read")
		release()
		// Startup observes the same catalog. Further observations must not start another read.
		for range 2 {
			_, err = ctrl.ResolveTarget(ctx, "p1", read)
			require.NoError(t, err)
			synctest.Wait()
		}
		require.Equal(t, int32(2), calls.Load(), "exactly one fresh resolution without Refresh or another Sync")
		recovered := pull()
		require.NotEmpty(t, recovered.Events)
		last := recovered.Events[len(recovered.Events)-1]
		require.Equal(t, viewdata.PhaseReady, last.State.Phase)
		require.NotNil(t, last.Schema)
		require.NotNil(t, last.Schema.Document)
		require.Contains(t, string(last.Schema.Document.Schema), `"boolean"`)
	})
}

func TestSchemaViewRetiresAuthorityBeforePageReplay(t *testing.T) {
	for _, retirement := range []string{"connection", "generation", "authority"} {
		t.Run(retirement, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				assertRetirementBeforeReplay(t, retirement)
			})
		})
	}
}

func assertRetirementBeforeReplay(t *testing.T, retirement string) {
	t.Helper()
	ctrl, _ := newTestControllerWithEmitter(t)
	epoch := bindingTestEpoch(t)
	catalog := bindingTestCatalog(t, epoch, "one", "backingA")
	catalog.Types[0].DefaultRepresentation = catalog.Types[0].Representations[0].ID
	var active atomic.Pointer[resource.Catalog]
	active.Store(&catalog)
	provider := &mockProvider{
		CatalogFunc: func(context.Context, resource.CatalogRequest) (resource.Catalog, error) { return *active.Load(), nil },
		ResolveSchemaFunc: func(context.Context, resource.SchemaRequest) (resource.SchemaBinding, error) {
			if active.Load() != &catalog {
				return inlineSchemaBinding(`{"type":"boolean"}`), nil
			}
			return inlineSchemaBinding(editorTestDocument), nil
		},
	}
	registerMockPlugin(ctrl, "p1", provider)
	read := bindingTestRequest()
	ctx, view, pull := openSchemaPage(t, ctrl, read)
	synctest.Wait()
	require.NoError(t, ctrl.schemaArm.Sync(ctx, view.ViewID))
	synctest.Wait()
	first := pull()
	require.Len(t, first.Events, 1)
	require.NotNil(t, first.Events[0].Schema)
	require.Equal(t, viewdata.SchemaAvailable, first.Events[0].Schema.Status)
	switch retirement {
	case "connection":
		require.NoError(t, ctrl.invalidateProfileRoutes("p1", []string{read.Route.Connection}))
	case "generation":
		registerMockPlugin(ctrl, "p1", provider)
	case "authority":
		replacement := bindingTestCatalog(t, epoch, "two", "backingB")
		replacement.Types[0].DefaultRepresentation = catalog.Types[0].DefaultRepresentation
		active.Store(&replacement)
		_, err := ctrl.ResolveTarget(ctx, "p1", read)
		require.NoError(t, err)
	}
	synctest.Wait()
	replay := pull()
	synctest.Wait()
	if len(replay.Events) == 0 {
		replay = pull()
	}
	var unavailable bool
	for _, event := range replay.Events {
		if event.State != nil && event.State.Phase == viewdata.PhaseUnavailable {
			unavailable = true
		}
		if event.Schema != nil {
			require.NotEqual(t, first.Events[0].Schema.Observation, event.Schema.Observation)
		}
	}
	require.True(t, unavailable, "retirement clears the old answer before replacement")
}

func TestOpeningAListOfATypeWithNoValueHintReadsNoSchema(t *testing.T) {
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
	require.Zero(t, calls.Load(), "a type with no member that names a value has nothing for a schema to judge")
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
