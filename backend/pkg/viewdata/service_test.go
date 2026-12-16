package viewdata

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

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

type realmKey struct{}

// realmScope is a realm that marks the context of each call that it issues a principal for.
type realmScope struct{}

func (realmScope) Context(ctx context.Context) context.Context {
	return context.WithValue(ctx, realmKey{}, true)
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
	return ResourcesBinding{Plugin: "acme", Connection: "main", Type: "widgets", Updates: UpdatesIfSupported, First: FirstNone}
}

func schemaBinding() SchemaBinding {
	return SchemaBinding{Plugin: "acme", Connection: "main", Type: "widgets"}
}

func graphBinding() GraphBinding {
	return GraphBinding{Read: "find", Request: json.RawMessage(`{}`)}
}

func TestOpenHandsTheDecodedBindingAndTheReadersChoicesToTheArmThatServesTheSource(t *testing.T) {
	resources, schemas := newFakeArm(SourceResources, SourceObject), newFakeArm(SourceSchema)
	service := NewViewDataService(realmScope{}, invocation.AuthenticatedWindows{}, &fakePuller{}, resources, schemas)

	opened, err := service.Open(t.Context(), OpenRequest{
		Binding: encode(t, resourcesBinding()), Projection: `{"fields":["/spec/replicas"],"displayName":true}`, TargetID: "label-1",
	})
	require.NoError(t, err)
	require.Equal(t, Opened{ViewID: "resources-view", Mode: "snapshot", PullCursor: "cursor"}, opened)
	require.Equal(t, []Binding{resourcesBinding()}, resources.opened)
	require.Equal(t, []Reader{{Projection: Projection{Fields: []string{"/spec/replicas"}, DisplayName: true}, TargetID: "label-1"}}, resources.readers)
	require.Empty(t, schemas.calls, "an arm is asked only for the sources it serves")

	_, err = service.Open(t.Context(), OpenRequest{Binding: encode(t, schemaBinding())})
	require.NoError(t, err)
	require.Equal(t, []Binding{schemaBinding()}, schemas.opened)
	require.Equal(t, []Reader{{}}, schemas.readers, "a reader that names nothing takes the whole of a record, and the host makes the label")
	require.Len(t, resources.opened, 1)
	for _, seen := range append(slices.Clone(resources.seen), schemas.seen...) {
		require.Equal(t, true, seen.Value(realmKey{}), "every call is made with the principal that the realm issues")
	}
}

func TestOpenRefusesWhatNoArmReadsAndWhatTheFormatRefusesBeforeAnyArmIsAsked(t *testing.T) {
	resources := newFakeArm(SourceResources, SourceObject)
	service := NewViewDataService(realmScope{}, invocation.AuthenticatedWindows{}, &fakePuller{}, resources)
	reservedGraph := encode(t, graphBinding())
	cases := map[string]struct {
		request OpenRequest
		code    string
		field   string
	}{
		"text that is not a binding":         {OpenRequest{Binding: `[]`}, "INVALID_REQUEST", "binding"},
		"a member the source does not have":  {OpenRequest{Binding: `{"binding":"omniview.binding/v1","source":"schema","plugin":"acme","connection":"main","type":"widgets","updates":"none"}`}, "INVALID_REQUEST", "updates"},
		"a source the format reserves":       {OpenRequest{Binding: `{"binding":"omniview.binding/v1","source":"problems"}`}, "UNSUPPORTED", "source"},
		"a source that no arm reads yet":     {OpenRequest{Binding: reservedGraph}, "UNSUPPORTED", "source"},
		"a projection that is not a value":   {OpenRequest{Binding: encode(t, resourcesBinding()), Projection: `{"fields":"all"}`}, "INVALID_REQUEST", "fields"},
		"a projection naming a member twice": {OpenRequest{Binding: encode(t, resourcesBinding()), Projection: `{"fields":[],"fields":[]}`}, "INVALID_REQUEST", "projection"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := service.Open(t.Context(), test.request)
			require.Error(t, err)
			require.Equal(t, test.code, resourcev2.ErrorCode(err))
			require.Contains(t, err.Error(), test.field, "a refusal names the field")
			require.Empty(t, resources.calls)
		})
	}

	graphs := newFakeArm(SourceGraph)
	withGraphs := NewViewDataService(realmScope{}, invocation.AuthenticatedWindows{}, &fakePuller{}, resources, graphs)
	_, err := withGraphs.Open(t.Context(), OpenRequest{Binding: reservedGraph, Projection: `{"fields":["/spec"]}`})
	require.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "a source that delivers no records is not given a projection")
	require.Empty(t, graphs.calls)
}

func TestAViewCallGoesToTheArmThatHoldsTheViewAndNotFoundIsOnlyWhatNoArmHolds(t *testing.T) {
	resources, schemas := newFakeArm(SourceResources), newFakeArm(SourceSchema)
	service := NewViewDataService(realmScope{}, invocation.AuthenticatedWindows{}, &fakePuller{}, resources, schemas)
	_, err := service.Open(t.Context(), OpenRequest{Binding: encode(t, schemaBinding())})
	require.NoError(t, err)

	require.NoError(t, service.Sync(t.Context(), "schema-view"))
	require.NoError(t, service.Refresh(t.Context(), "schema-view"))
	require.NoError(t, service.Visible(t.Context(), "schema-view", false))
	require.Equal(t, []string{"sync schema-view", "refresh schema-view", "visible schema-view"}, resources.calls, "the arm that does not hold the view says so, and the next is asked")
	require.Equal(t, []string{"open", "sync schema-view", "refresh schema-view", "visible schema-view"}, schemas.calls)

	for name, call := range map[string]func() error{
		"sync":    func() error { return service.Sync(t.Context(), "gone") },
		"refresh": func() error { return service.Refresh(t.Context(), "gone") },
		"visible": func() error { return service.Visible(t.Context(), "gone", true) },
	} {
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(call()), name)
	}

	require.NoError(t, service.Close(t.Context(), "gone"), "closing a view that no one holds is no error and no effect")
	require.NoError(t, service.Close(t.Context(), "schema-view"))
	require.Contains(t, schemas.calls, "close schema-view")
}

func TestARefusalThatIsNotNotFoundEndsTheSearchForTheView(t *testing.T) {
	refusing, owner := newFakeArm(SourceResources), newFakeArm(SourceSchema)
	refusing.err = resourcev2.NewError("FORBIDDEN", "Access denied.")
	service := NewViewDataService(realmScope{}, invocation.AuthenticatedWindows{}, &fakePuller{}, refusing, owner)
	owner.owns["schema-view"] = true

	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(service.Sync(t.Context(), "schema-view")))
	require.Empty(t, owner.calls, "a view is not handed to another arm because one refused the caller")
}

func TestPullIsAnsweredOnlyForAnAuthenticatedWindow(t *testing.T) {
	puller := &fakePuller{}
	service := NewViewDataService(realmScope{}, invocation.AuthenticatedWindows{}, puller)

	_, err := service.Pull(t.Context(), []string{"view"}, map[string]string{"view": "cursor"})
	require.Error(t, err)
	require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err))
	require.Empty(t, puller.asked, "a call that no authenticated window made reads no events")
}
