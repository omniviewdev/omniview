package viewdata

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// fakeArm is an arm that owns the views it opens, and says what it was asked.
type fakeArm struct {
	sources []Source
	owns    map[string]bool
	err     error
	calls   []string
	opened  []Binding
	readers []Reader
	seen    []context.Context
}

func newFakeArm(sources ...Source) *fakeArm {
	return &fakeArm{sources: sources, owns: map[string]bool{}}
}

type serviceWindow struct {
	application.Window
	onClose func(*application.WindowEvent)
}

func (*serviceWindow) ID() uint { return 7 }

func (w *serviceWindow) OnWindowEvent(_ events.WindowEventType, closeWindow func(*application.WindowEvent)) func() {
	w.onClose = closeWindow
	return func() { w.onClose = nil }
}

func serviceCaller(t *testing.T) (invocation.AuthenticatedWindows, context.Context) {
	t.Helper()
	window := &serviceWindow{}
	ctx := context.WithValue(t.Context(), application.WindowKey, window)
	return invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil)), invocation.WithNativeWindowID(ctx, window.ID())
}

func TestViewServiceRefusesUnstampedFallbackForEveryMethod(t *testing.T) {
	windows, ctx := serviceCaller(t)
	arm, puller := newFakeArm(SourceResources), &fakePuller{}
	service := NewService(windows, puller, arm)
	request := OpenRequest{Binding: encode(t, resourcesBinding())}
	opened, err := service.Open(ctx, request)
	require.NoError(t, err)
	id := opened.ViewID

	// Wails selected exactly the right window, and the context even inherited its principal, but the transport did not authenticate this call.
	window, ok := ctx.Value(application.WindowKey).(application.Window)
	require.True(t, ok)
	fallback := windows.ScopeForWindow(window).Context(context.WithValue(t.Context(), application.WindowKey, window))
	got, err := service.Open(fallback, request)
	require.Zero(t, got)
	_, pullErr := service.Pull(fallback, []string{id}, map[string]string{id: opened.PullCursor})
	for name, refusal := range map[string]error{
		"open": err, "pull": pullErr, "sync": service.Sync(fallback, id), "refresh": refreshErr(service.Refresh(fallback, id)),
		"visible": service.Visible(fallback, id, false), "close": service.Close(fallback, id),
	} {
		require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(refusal), name)
	}
	require.Equal(t, []string{"open"}, arm.calls)
	require.Empty(t, puller.asked)
}

func (a *fakeArm) Sources() []Source { return a.sources }

func (a *fakeArm) Open(ctx context.Context, binding Binding, reader Reader) (Opened, error) {
	a.calls = append(a.calls, "open")
	a.seen = append(a.seen, ctx)
	if a.err != nil {
		return Opened{}, a.err
	}
	a.opened, a.readers = append(a.opened, binding), append(a.readers, reader)
	id := string(binding.Source()) + "-view"
	a.owns[id] = true
	return Opened{ViewID: id, Mode: "snapshot", PullCursor: "cursor"}, nil
}

func (a *fakeArm) ask(ctx context.Context, call, id string) error {
	a.calls = append(a.calls, call+" "+id)
	a.seen = append(a.seen, ctx)
	if a.err != nil {
		return a.err
	}
	if !a.owns[id] {
		return resourcev2.NewError(codeNotFound, "Source view not found.")
	}
	return nil
}

func (a *fakeArm) Sync(ctx context.Context, id string) error    { return a.ask(ctx, "sync", id) }
func (a *fakeArm) Refresh(ctx context.Context, id string) error { return a.ask(ctx, "refresh", id) }
func (a *fakeArm) Visible(ctx context.Context, id string, _ bool) error {
	return a.ask(ctx, "visible", id)
}

// Close is no error for a view that is not the arm's own.
func (a *fakeArm) Close(ctx context.Context, id string) error {
	if !a.owns[id] {
		a.calls = append(a.calls, "close-none "+id)
		return nil
	}
	return a.ask(ctx, "close", id)
}

type fakePuller struct{ asked []string }

func (p *fakePuller) Pull(_ context.Context, ids []string, _ map[string]string) (Batch, error) {
	p.asked = append(p.asked, ids...)
	return Batch{}, nil
}

func encode(t *testing.T, binding Binding) string {
	t.Helper()
	encoded, err := json.Marshal(binding)
	require.NoError(t, err)
	return string(encoded)
}

func resourcesBinding() ResourcesBinding {
	return ResourcesBinding{Plugin: "acme", Connection: "main", Type: "widgets", Updates: UpdatesIfSupported}
}

func schemaBinding() SchemaBinding {
	return SchemaBinding{Plugin: "acme", Connection: "main", Type: "widgets"}
}

func graphBinding() GraphBinding {
	return GraphBinding{Read: "find", Request: json.RawMessage(`{}`)}
}

func TestOpenHandsTheDecodedBindingAndTheReadersChoicesToTheArmThatServesTheSource(t *testing.T) {
	resources, schemas := newFakeArm(SourceResources, SourceObject), newFakeArm(SourceSchema)
	windows, ctx := serviceCaller(t)
	service := NewService(windows, &fakePuller{}, resources, schemas)

	provider, authority := "acme", "cluster-1"
	opened, err := service.Open(ctx, OpenRequest{
		Binding: encode(t, resourcesBinding()), Projection: `{"fields":["/spec/replicas"],"displayName":true}`, TargetID: "label-1",
		ExpectedProvider: &provider, ExpectedAuthority: &authority,
	})
	require.NoError(t, err)
	require.Equal(t, Opened{ViewID: "resources-view", Mode: "snapshot", PullCursor: "cursor"}, opened)
	require.Equal(t, []Binding{resourcesBinding()}, resources.opened)
	require.Equal(t, []Reader{{
		Projection: Projection{Fields: []string{"/spec/replicas"}, DisplayName: true}, TargetID: "label-1",
		ExpectedProvider: &provider, ExpectedAuthority: &authority,
	}}, resources.readers)
	require.Empty(t, schemas.calls, "an arm is asked only for the sources it serves")

	_, err = service.Open(ctx, OpenRequest{Binding: encode(t, schemaBinding())})
	require.NoError(t, err)
	require.Equal(t, []Binding{schemaBinding()}, schemas.opened)
	require.Equal(t, []Reader{{}}, schemas.readers, "a reader that names nothing takes the whole of a record, and the host makes the label")
	require.Len(t, resources.opened, 1)
	for _, seen := range append(slices.Clone(resources.seen), schemas.seen...) {
		admitted, admitErr := invocation.NewBoundary(nil).Admit(seen, OperationOpen, invocation.Target{})
		require.NoError(t, admitErr)
		request, ok := invocation.FromContext(admitted)
		require.True(t, ok)
		require.True(t, windows.CallerCurrent(ctx, request.Principal()))
	}
}

func TestOpenRefusesWhatNoArmReadsAndWhatTheFormatRefusesBeforeAnyArmIsAsked(t *testing.T) {
	resources := newFakeArm(SourceResources, SourceObject)
	windows, ctx := serviceCaller(t)
	service := NewService(windows, &fakePuller{}, resources)
	reservedGraph := encode(t, graphBinding())
	cases := map[string]struct {
		request OpenRequest
		code    string
		field   string
	}{
		"text that is not a binding":         {OpenRequest{Binding: `[]`}, "INVALID_REQUEST", "binding"},
		"a member the source does not have":  {OpenRequest{Binding: `{"binding":"omniview.binding/v1","source":"schema","plugin":"acme","connection":"main","type":"widgets","updates":"none"}`}, "INVALID_REQUEST", "updates"},
		"a source the format reserves":       {OpenRequest{Binding: `{"binding":"omniview.binding/v1","source":"telemetry"}`}, "UNSUPPORTED", "source"},
		"a source that no arm reads yet":     {OpenRequest{Binding: reservedGraph}, "UNSUPPORTED", "source"},
		"a projection that is not a value":   {OpenRequest{Binding: encode(t, resourcesBinding()), Projection: `{"fields":"all"}`}, "INVALID_REQUEST", "fields"},
		"a projection naming a member twice": {OpenRequest{Binding: encode(t, resourcesBinding()), Projection: `{"fields":[],"fields":[]}`}, "INVALID_REQUEST", "projection"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := service.Open(ctx, test.request)
			require.Error(t, err)
			require.Equal(t, test.code, resourcev2.ErrorCode(err))
			require.Contains(t, err.Error(), test.field, "a refusal names the field")
			require.Empty(t, resources.calls)
		})
	}

	graphs := newFakeArm(SourceGraph)
	withGraphs := NewService(windows, &fakePuller{}, resources, graphs)
	_, err := withGraphs.Open(ctx, OpenRequest{Binding: reservedGraph, Projection: `{"fields":["/spec"]}`})
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "a source that delivers no records is not given a projection")
	require.Empty(t, graphs.calls)
}

func TestAViewCallGoesToTheArmThatHoldsTheViewAndNotFoundIsOnlyWhatNoArmHolds(t *testing.T) {
	resources, schemas := newFakeArm(SourceResources), newFakeArm(SourceSchema)
	windows, ctx := serviceCaller(t)
	service := NewService(windows, &fakePuller{}, resources, schemas)
	_, err := service.Open(ctx, OpenRequest{Binding: encode(t, schemaBinding())})
	require.NoError(t, err)

	require.NoError(t, service.Sync(ctx, "schema-view"))
	require.NoError(t, refreshErr(service.Refresh(ctx, "schema-view")))
	require.NoError(t, service.Visible(ctx, "schema-view", false))
	require.Equal(t, []string{"sync schema-view", "refresh schema-view", "visible schema-view"}, resources.calls, "the arm that does not hold the view says so, and the next is asked")
	require.Equal(t, []string{"open", "sync schema-view", "refresh schema-view", "visible schema-view"}, schemas.calls)

	for name, call := range map[string]func() error{
		"sync":    func() error { return service.Sync(ctx, "gone") },
		"refresh": func() error { return refreshErr(service.Refresh(ctx, "gone")) },
		"visible": func() error { return service.Visible(ctx, "gone", true) },
	} {
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(call()), name)
	}

	require.NoError(t, service.Close(ctx, "gone"), "closing a view that no one holds is no error and no effect")
	require.NoError(t, service.Close(ctx, "schema-view"))
	require.Contains(t, schemas.calls, "close schema-view")
}

func TestARefusalThatIsNotNotFoundEndsTheSearchForTheView(t *testing.T) {
	refusing, owner := newFakeArm(SourceResources), newFakeArm(SourceSchema)
	refusing.err = resourcev2.NewError("FORBIDDEN", "Access denied.")
	windows, ctx := serviceCaller(t)
	service := NewService(windows, &fakePuller{}, refusing, owner)
	owner.owns["schema-view"] = true

	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(service.Sync(ctx, "schema-view")))
	require.Empty(t, owner.calls, "a view is not handed to another arm because one refused the caller")
}

func TestPullIsAnsweredOnlyForAnAuthenticatedWindow(t *testing.T) {
	puller := &fakePuller{}
	service := NewService(invocation.AuthenticatedWindows{}, puller)

	_, err := service.Pull(t.Context(), []string{"view"}, map[string]string{"view": "cursor"})
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	require.Empty(t, puller.asked, "a call that no authenticated window made reads no events")
}

// A window that cancels the open of a view when the answer is already on its way never learns the id to close, so the host closes the view itself.
func TestAViewThatItsWindowNeverAsksForIsClosedAfterThePause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		arm := newFakeArm(SourceResources)
		windows, ctx := serviceCaller(t)
		service := NewService(windows, &fakePuller{}, newFakeArm(SourceSchema), arm)
		open := func() string {
			opened, err := service.Open(ctx, OpenRequest{Binding: encode(t, resourcesBinding())})
			require.NoError(t, err)
			return opened.ViewID
		}

		id := open()
		time.Sleep(HiddenPause)
		synctest.Wait()
		require.Equal(t, []string{"open", "close " + id}, arm.calls)
		require.Empty(t, service.unasked)

		arm.calls = nil
		late := open()
		time.Sleep(HiddenPause - time.Millisecond)
		require.NoError(t, service.Sync(ctx, late))
		require.NoError(t, service.Close(ctx, open()))
		time.Sleep(2 * HiddenPause)
		synctest.Wait()
		require.Equal(t, []string{"open", "sync " + id, "open", "close " + id}, arm.calls, "a view that was asked for or closed is not closed again")
		require.Empty(t, service.unasked)
	})
}

// slowClose is an arm whose closes wait.
type slowClose struct {
	*fakeArm
	closing chan struct{}
}

func (a slowClose) Close(context.Context, string) error {
	<-a.closing
	return nil
}

func TestAViewWhosePauseEndedIsNotFoundThoughItsArmStillHoldsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		arm := slowClose{fakeArm: newFakeArm(SourceResources), closing: make(chan struct{})}
		windows, ctx := serviceCaller(t)
		service := NewService(windows, &fakePuller{}, newFakeArm(SourceSchema), arm)
		opened, err := service.Open(ctx, OpenRequest{Binding: encode(t, resourcesBinding())})
		require.NoError(t, err)
		time.Sleep(HiddenPause)
		synctest.Wait()
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(service.Sync(ctx, opened.ViewID)), "its window opens it again, and is not left on a view that is closing")
		require.Equal(t, []string{"open"}, arm.calls)
		close(arm.closing)
		synctest.Wait()
	})
}

// refreshErr is the failure of a refresh, for a test that asks nothing of its mark.
func refreshErr(_ uint64, err error) error { return err }
