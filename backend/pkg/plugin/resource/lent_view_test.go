package resource

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a contributor's view is told of the owner's objects: p2 contributes to a page of p1, and reads the type that p1 lends it.

const lentViewSchema = `{"type":"object","properties":{
	"name":{"type":"string"},
	"note":{"type":"string"},
	"spec":{"type":"object","properties":{"token":{"type":"string","writeOnly":true}}}}}`

type lentViewRig struct {
	ctrl      *controller
	events    *recordingEmitter
	provider  *scriptedSourceProvider
	target    ResolvedTarget
	manifests *lentManifests
	// ctx is a call of the person's own window.
	ctx context.Context
}

func newLentViewRig(t *testing.T) lentViewRig {
	t.Helper()
	ctrl, events, provider, target := sourceTestFixture(t, func(p *scriptedSourceProvider) {
		p.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return inlineSchemaBinding(lentViewSchema), nil
		}
	})
	host := newHostWindowRealm()
	manifests := &lentManifests{owner: config.PluginMeta{ID: "p1"}, borrower: config.PluginMeta{ID: "p2"}}
	manifests.exports("*")
	manifests.asks([]string{"get", "enumerate"}, "native::Pod")
	ctrl.SetLending(access.New(nil, access.WithWindows(host.AuthenticatedWindows), access.WithLending(NewLenders(manifests.of, ctrl))))
	// As the data plane's service admits a call of a window.
	transport := host.Context(t.Context())
	_, scope, err := host.AdmitCaller(transport)
	require.NoError(t, err)
	ctx := scope.Context(transport)
	t.Cleanup(func() { ctrl.RetireSourceOwner(scope.Principal().Owner()) })
	return lentViewRig{ctrl: ctrl, events: events, provider: provider, target: target, manifests: manifests, ctx: ctx}
}

// refusalCode is the code of a refusal of the lending, as the window is told it.
func refusalCode(t *testing.T, err error) string {
	t.Helper()
	var refusal *apperror.AppError
	require.ErrorAs(t, err, &refusal)
	return refusal.Code
}

// secretObservation is a row whose body holds a write-only value, and a copy of it kept as a text.
func secretObservation(target resourcev2.ReadTarget, id, mark string) resourcev2.SourceObservation {
	record := sourceTestRecord(target, id, "")
	record.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"name": {Kind: "string", String: id},
		"note": {Kind: "string", String: `{"spec":{"token":"canary-copy-` + mark + `"}}`},
		"spec": {Kind: "map", Map: map[string]resourcev2.Value{"token": {Kind: "string", String: "canary-token-" + mark}}},
	}}
	return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
}

func secretSnapshot(open scriptedSourceOpen, ids ...string) {
	observations := make([]resourcev2.SourceObservation, len(ids))
	for i, id := range ids {
		observations[i] = secretObservation(open.request.Target, id, id)
	}
	sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
}

// open opens a view of the binding for p2, or for the person's own panel when contributor is empty, and listens to it.
func (r lentViewRig) open(t *testing.T, contributor string) viewdata.Opened {
	t.Helper()
	arm := r.ctrl.ViewArm()
	opened, err := arm.Open(r.ctx, resourcesBindingOf(r.target), viewdata.Reader{Contributor: contributor})
	require.NoError(t, err)
	require.NoError(t, arm.Sync(r.ctx, opened.ViewID))
	return opened
}

// told is every event of the view, as the text the window is told.
func (r lentViewRig) told(t *testing.T, view viewdata.Opened) string {
	t.Helper()
	var text strings.Builder
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		encoded, err := json.Marshal(requireSourceViewEvent(t, emitted)) //nolint:musttag // The event is the wire type, whose members are tagged.
		require.NoError(t, err)
		text.Write(encoded)
		text.WriteByte('\n')
	}
	return text.String()
}

func (r lentViewRig) resets(t *testing.T, view viewdata.Opened, reason string) []viewdata.Event {
	t.Helper()
	var found []viewdata.Event
	for _, emitted := range r.events.EventsWithKey(view.ViewID) {
		if event := requireSourceViewEvent(t, emitted); event.Kind == viewdata.KindReset && event.Reset.Reason == reason {
			found = append(found, event)
		}
	}
	return found
}

func TestALentViewReadsTheOwnersSessionAndIsToldNothingThatItMarks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		own := rig.open(t, "")
		lent := rig.open(t, "p2")
		open := sourceNextOpen(t, rig.provider)
		secretSnapshot(open, "a")
		synctest.Wait()
		upserted(open, secretObservation(open.request.Target, "b", "b"))
		synctest.Wait()

		assert.Empty(t, rig.provider.opens, "the owner's view and the contributor's read one source")
		assert.Contains(t, rig.told(t, own), "canary-token-a", "the owner's own view is not changed")
		assert.Contains(t, rig.told(t, own), "canary-token-b")

		told := rig.told(t, lent)
		assert.NotContains(t, told, "canary", "no write-only value, in a row, a change or a text that is a copy")
		assert.Contains(t, told, `"name"`)
		assert.Contains(t, told, "[withheld]")
		assert.NotContains(t, told, `"connection":"conn-1"`, "the view names no connection of the owner")
		assert.Empty(t, lent.Target.Route.Connection)
	})
}

// One code for what is not lent, and two sentences: what the owner does not offer, and what this plugin was not allowed.
func TestALentViewIsRefusedInOneWordForWhatIsNotLent(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*lentManifests)
		says   string
	}{
		"not exported": {func(m *lentManifests) { m.exports("native::Node") }, lentNotOffered},
		"not asked":    {func(m *lentManifests) { m.asks([]string{"get", "enumerate"}, "native::Node") }, lentNotLent},
		"get alone":    {func(m *lentManifests) { m.asks([]string{"get"}, "native::Pod") }, lentNotLent},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newLentViewRig(t)
			c.change(rig.manifests)

			opened, err := rig.ctrl.ViewArm().Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "p2"})

			require.Zero(t, opened)
			require.Equal(t, "GRANT_DENIED", refusalCode(t, err))
			assert.Contains(t, err.Error(), c.says)
			assert.Empty(t, rig.provider.opens, "nothing is listed for what is refused")
		})
	}

	t.Run("not running", func(t *testing.T) {
		rig := newLentViewRig(t)
		rig.manifests.edit(func(m *lentManifests) { m.stopped = true })

		_, err := rig.ctrl.ViewArm().Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "p2"})

		require.Equal(t, "OWNER_UNAVAILABLE", refusalCode(t, err))
	})

	t.Run("a plugin id in another spelling", func(t *testing.T) {
		rig := newLentViewRig(t)

		_, err := rig.ctrl.ViewArm().Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "P2"})

		// No plugin of that id runs.
		require.Equal(t, "OWNER_UNAVAILABLE", refusalCode(t, err))
	})

	t.Run("an agent", func(t *testing.T) {
		rig := newLentViewRig(t)

		_, err := rig.ctrl.ViewArm().Open(testInvocationContext(), resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "p2"})

		require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	})
}

func TestASensitiveTypeIsNotLentToAViewByNameOrByReference(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		sensitive := canonicalTestCatalog("p1", "native::Pod")
		sensitive.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
		rig.provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return sensitive, nil }
		_, err := rig.ctrl.Catalog(rig.ctx, "p1", resourcev2.CatalogRequest{Route: rig.target.Target.Route, Refresh: true})
		require.NoError(t, err)

		object := viewdata.ObjectBinding{Plugin: "p1", Subject: resourcev2.Subject{
			Route: rig.target.Target.Route, Reference: &resourcev2.ResourceReference{Address: sourceTestRecord(rig.target.Target, "a", "").Reference.Address},
		}}
		for _, binding := range []viewdata.Binding{resourcesBindingOf(rig.target), object} {
			_, err = rig.ctrl.ViewArm().Open(rig.ctx, binding, viewdata.Reader{Contributor: "p2"})
			require.Equal(t, "GRANT_DENIED", refusalCode(t, err))
			assert.Contains(t, err.Error(), lentNotOffered, "the words of what is not exported")
		}
	})
}

func TestWhatTheOwnersPluginSaysOfAFailureDoesNotReachALentView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		lent := rig.open(t, "p2")
		open := sourceNextOpen(t, rig.provider)
		secretSnapshot(open, "a")
		synctest.Wait()

		sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "INVALID_REQUEST", Message: "the token canary-token-a was refused"}})
		synctest.Wait()

		assert.NotContains(t, rig.told(t, lent), "canary")
	})

	err := lentError(resourcev2.NewError("INVALID_REQUEST", "canary-token in a text"))
	assert.NotContains(t, err.Error(), "canary")
}

func TestTheDataLeavesALentViewWhenTheGrantGoes(t *testing.T) {
	for name, tc := range map[string]struct {
		end    func(lentViewRig)
		reason string
	}{
		// The plugin manager says it at each end of a plugin.
		"the contributor stops": {end: func(r lentViewRig) { r.ctrl.RevokeLent("p2") }, reason: lentReasonNotLent},
		"the owner stops":       {end: func(r lentViewRig) { r.ctrl.RevokeLent("p1") }, reason: lentReasonNotRunning},
		// With nobody to say it, the next rows are asked about before they leave.
		"the requirement is gone": {end: func(r lentViewRig) { r.manifests.asks([]string{"get", "enumerate"}, "native::Node") }, reason: lentReasonNotLent},
		"the export is gone":      {end: func(r lentViewRig) { r.manifests.exports("native::Node") }, reason: lentReasonNotLent},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newLentViewRig(t)
				own := rig.open(t, "")
				lent := rig.open(t, "p2")
				open := sourceNextOpen(t, rig.provider)
				secretSnapshot(open, "a")
				synctest.Wait()

				tc.end(rig)
				upserted(open, secretObservation(open.request.Target, "late", "late"))
				synctest.Wait()

				assert.NotContains(t, rig.told(t, lent), "late", "nothing read after the grant went reaches the view")
				ends := rig.resets(t, lent, lentResetRevoked)
				require.Len(t, ends, 1)
				require.NotNil(t, ends[0].State)
				require.NotNil(t, ends[0].State.Error)
				assert.Equal(t, tc.reason, ends[0].State.Error.Reason)
				assert.Nil(t, viewOf(rig.ctrl, lent.ViewID), "the contributor's part of the session ends")
				assert.NotNil(t, viewOf(rig.ctrl, own.ViewID), "and the owner's does not")
				assert.Contains(t, rig.told(t, own), "canary-token-late")
			})
		})
	}
}

func TestAContributorHoldsABoundedNumberOfLentViewsInAWindow(t *testing.T) {
	rig := newLentViewRig(t)
	arm := rig.ctrl.ViewArm()
	var last viewdata.Opened
	for range maxLentViews {
		var err error
		last, err = arm.Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "p2"})
		require.NoError(t, err)
	}

	_, err := arm.Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "p2"})
	var limit *apperror.AppError
	require.ErrorAs(t, err, &limit)
	require.Equal(t, "RESOURCE_LIMIT", limit.Code)
	require.Contains(t, limit.Error(), "This plugin has 16 reads open here, the most it may.")

	_, err = arm.Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{})
	require.NoError(t, err, "the owner's own panels do not count")

	require.NoError(t, arm.Close(rig.ctx, last.ViewID))
	_, err = arm.Open(rig.ctx, resourcesBindingOf(rig.target), viewdata.Reader{Contributor: "p2"})
	require.NoError(t, err)
}

func TestAnObjectThatOwnerAndContributorReadIsReadOnceAndClosedApart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		arm := rig.ctrl.ViewArm()
		address := sourceTestRecord(rig.target.Target, "a", "").Reference.Address
		object := viewdata.ObjectBinding{
			Plugin: "p1", Representation: rig.target.Target.Representation,
			Subject: resourcev2.Subject{Route: rig.target.Target.Route, Reference: &resourcev2.ResourceReference{Address: address}},
		}
		open := func(contributor string) viewdata.Opened {
			opened, err := arm.Open(rig.ctx, object, viewdata.Reader{Contributor: contributor})
			require.NoError(t, err)
			require.NoError(t, arm.Sync(rig.ctx, opened.ViewID))
			return opened
		}
		own, lent := open(""), open("p2")
		source := sourceNextOpen(t, rig.provider)
		secretSnapshot(source, "a")
		synctest.Wait()

		assert.Empty(t, rig.provider.opens, "the owner's view and the contributor's read one source")
		assert.Contains(t, rig.told(t, own), "canary-token-a")
		assert.NotContains(t, rig.told(t, lent), "canary")
		assert.Contains(t, rig.told(t, lent), "[withheld]")

		// The object is gone: the lent view says so, as the owner's does.
		gone := sourceTestRecord(source.request.Target, "a", "").Reference
		sourceSend(source.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{Kind: resourcev2.SourceChangeRemove, Reference: &gone}}}})
		synctest.Wait()
		var phase viewdata.Phase
		for _, emitted := range rig.events.EventsWithKey(lent.ViewID) {
			if event := requireSourceViewEvent(t, emitted); event.State != nil {
				phase = event.State.Phase
			}
		}
		assert.Equal(t, viewdata.PhaseNotFound, phase)

		require.NoError(t, arm.Close(rig.ctx, lent.ViewID))
		upserted(source, secretObservation(source.request.Target, "a", "after"))
		synctest.Wait()
		assert.Contains(t, rig.told(t, own), "canary-token-after", "the contributor's end is not the owner's")
		assert.NotContains(t, rig.told(t, lent), "after")
	})
}

func TestACommittedCatalogThatMarksTheTypeSensitiveEndsALentView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		lent := rig.open(t, "p2")
		secretSnapshot(sourceNextOpen(t, rig.provider), "a")
		synctest.Wait()
		sensitive := canonicalTestCatalog("p1", "native::Pod")
		sensitive.Revision = "r2"
		sensitive.Types[0].History = &resourcev2.HistoryPolicy{Sensitive: true}
		rig.provider.CatalogFunc = func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) { return sensitive, nil }

		admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "native::Pod")
		synctest.Wait()

		assert.Len(t, rig.resets(t, lent, lentResetRevoked), 1)
		assert.Nil(t, viewOf(rig.ctrl, lent.ViewID))
	})
}

// A page of a browser is told nothing that it does not pull: the end of a lending reaches it too.
func TestAPageOfABrowserPullsThatItsLentViewEnded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		page := &deliveredPage{deliveredWindow: newDeliveredWindow()}
		realm := invocation.NewWindowRealm(rig.ctrl.RetireSourceOwner, invocation.WithPageSweep(func(client string) application.Window {
			if client == page.ClientID() {
				return page
			}
			return nil
		}, time.Second))
		rig.ctrl.sources.delivery = viewdata.NewDelivery(rig.ctrl.sources.resyncOwner, rig.ctrl.sources.announceOwner)
		rig.ctrl.SetViewWindows(realm)
		windows := invocation.NewAuthenticatedWindows(realm)
		rig.ctrl.SetLending(access.New(nil, access.WithWindows(windows), access.WithLending(NewLenders(rig.manifests.of, rig.ctrl))))
		arm := rig.ctrl.ViewArm()
		service := viewdata.NewService(windows, arm, arm)
		ctx := invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), page.ClientID())
		defer func() { rig.ctrl.RetireSourceOwner(realm.ScopeForWindow(page).Principal().Owner()) }()
		binding, err := json.Marshal(resourcesBindingOf(rig.target))
		require.NoError(t, err)

		view, err := service.Open(ctx, viewdata.OpenRequest{Binding: string(binding), Contributor: "p2"})
		require.NoError(t, err)
		require.NoError(t, service.Sync(ctx, view.ViewID))
		secretSnapshot(sourceNextOpen(t, rig.provider), "a")
		time.Sleep(time.Second)
		synctest.Wait()
		ids, since := []string{view.ViewID}, map[string]string{view.ViewID: view.PullCursor}
		first, err := service.Pull(ctx, ids, since)
		require.NoError(t, err)
		require.NotEmpty(t, first.Events)

		rig.ctrl.RevokeLent("p2")
		time.Sleep(time.Second)
		synctest.Wait()
		after, err := service.Pull(ctx, ids, first.Cursors)
		require.NoError(t, err)

		reasons := []string{}
		for _, event := range after.Events {
			if event.Reset != nil {
				reasons = append(reasons, event.Reset.Reason)
			}
		}
		assert.Equal(t, []string{lentResetRevoked}, reasons)
	})
}

func TestTheChangesOfALentViewAskTheOwnersPluginNothingMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		var catalogs, schemas atomic.Int32
		catalog := rig.provider.CatalogFunc
		rig.provider.CatalogFunc = func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalogs.Add(1)
			return catalog(ctx, request)
		}
		resolve := rig.provider.ResolveSchemaFunc
		rig.provider.ResolveSchemaFunc = func(ctx context.Context, request resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			schemas.Add(1)
			return resolve(ctx, request)
		}
		lent := rig.open(t, "p2")
		open := sourceNextOpen(t, rig.provider)
		secretSnapshot(open, "a")
		synctest.Wait()
		catalogsOpened, schemasOpened := catalogs.Load(), schemas.Load()

		for _, id := range []string{"b", "c", "d"} {
			upserted(open, secretObservation(open.request.Target, id, id))
			synctest.Wait()
		}

		assert.Contains(t, rig.told(t, lent), `"d"`)
		assert.NotContains(t, rig.told(t, lent), "canary")
		assert.Equal(t, catalogsOpened, catalogs.Load())
		assert.Equal(t, schemasOpened, schemas.Load())
	})
}

// A root is the proof by which an action is run on a row of a person's own view: a lent view gives none.
func TestNoExtensionRootIsMadeOfARowOfALentView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		rig.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
			return rootTestGet(request), nil
		}
		own := rig.open(t, "")
		lent := rig.open(t, "p2")
		open := sourceNextOpen(t, rig.provider)
		record := sourceTestRecord(open.request.Target, "a", "uid-a")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		proofOf := func(view viewdata.Opened) ExtensionRootProof {
			t.Helper()
			for _, emitted := range rig.events.EventsWithKey(view.ViewID) {
				if event := requireSourceViewEvent(t, emitted); event.Kind == "snapshot" && len(event.Records) == 1 {
					row := event.Records[0]
					return ExtensionRootProof{
						Owner: "p1", Connection: rig.target.Target.Route.Connection, Reference: row.Record.Reference, ViewID: view.ViewID,
						ViewGeneration: event.ViewGeneration + ":" + event.MemberRevisions[0], RowKey: row.Key,
					}
				}
			}
			require.Fail(t, "the view told no row")
			return ExtensionRootProof{}
		}

		_, _, _, err := rig.ctrl.AdmitExtensionRoot(rig.ctx, "p1", proofOf(own))
		require.NoError(t, err)
		_, _, _, err = rig.ctrl.AdmitExtensionRoot(rig.ctx, "p1", proofOf(lent))
		require.Error(t, err)
	})
}

// What a page of the owner masks by the host's rule of what may be secret, a lent view does not hold, whatever the schema of the type marks.
func TestALentViewHoldsNothingThatAPageWouldCover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		// A schema that marks nothing: the rule of names and shapes is all that there is.
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return inlineSchemaBinding(`{"type":"object"}`), nil
		}
		own := rig.open(t, "")
		lent := rig.open(t, "p2")
		open := sourceNextOpen(t, rig.provider)
		record := sourceTestRecord(open.request.Target, "a", "")
		record.Body = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"name":     {Kind: "string", String: "a"},
			"password": {Kind: "string", String: "canary-named"},
			"annotations": {Kind: "map", Map: map[string]resourcev2.Value{
				"acme.example/applied": {Kind: "string", String: `{"spec":{"mode":"canary-copy"}}`},
			}},
		}}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		assert.Contains(t, rig.told(t, own), "canary-named")
		told := rig.told(t, lent)
		assert.NotContains(t, told, "canary")
		assert.Contains(t, told, `"/password"`, "the record names what it covers")
		assert.Contains(t, told, `"/annotations/acme.example~1applied"`)
	})
}

func TestARecordWithMoreToCoverThanTheHostListsIsEmptyAndTheOthersAreTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newLentViewRig(t)
		rig.provider.ResolveSchemaFunc = func(context.Context, resourcev2.SchemaRequest) (resourcev2.SchemaBinding, error) {
			return inlineSchemaBinding(`{"type":"object"}`), nil
		}
		lent := rig.open(t, "p2")
		open := sourceNextOpen(t, rig.provider)
		many := map[string]resourcev2.Value{}
		for i := range maxCovered + 1 {
			many["token-"+strconv.Itoa(i)] = resourcev2.Value{Kind: "string", String: "canary-many"}
		}
		record := func(id string, body map[string]resourcev2.Value) resourcev2.SourceObservation {
			record := sourceTestRecord(open.request.Target, id, "")
			record.Body = resourcev2.Value{Kind: "map", Map: body}
			return resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)}
		}
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
			record("a", many), record("b", map[string]resourcev2.Value{"name": {Kind: "string", String: "plain-b"}}),
		}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		told := rig.told(t, lent)
		assert.NotContains(t, told, "canary")
		assert.Contains(t, told, "plain-b")
		assert.Empty(t, rig.resets(t, lent, "resync"))
	})
}
