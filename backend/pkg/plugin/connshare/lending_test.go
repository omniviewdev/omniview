package connshare

import (
	"context"
	"errors"
	"maps"
	"net"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	v2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/hostconnections"
)

// lendingResources is an owner with a secret type, a type hidden from agents, a type with a write-only field and one
// with none.
type lendingResources struct {
	fixtureResources
	record v2.Record
	// mutate, when set, is what a write comes to.
	mutate func(context.Context) error
	// unread says that no schema can be read any more.
	unread bool
}

func (f *lendingResources) Mutate(ctx context.Context, owner string, request v2.MutationRequest) (v2.Record, error) {
	if f.mutate != nil {
		return v2.Record{}, f.mutate(ctx)
	}
	return f.fixtureResources.Mutate(ctx, owner, request)
}

func (f *lendingResources) ResolveTarget(_ context.Context, _ string, request resource.ResolveTargetRequest) (resource.ResolvedTarget, error) {
	return resource.ResolvedTarget{TargetID: request.Type, Target: lendingTarget(request.Type)}, nil
}

func (f *lendingResources) Get(context.Context, string, resource.HostGetRequest) (viewdata.HostRecord, error) {
	return viewdata.HostRecord{Record: f.record}, nil
}

func (f *lendingResources) Enumerate(context.Context, string, resource.HostEnumerateRequest) (resource.HostSourcePage, error) {
	next := "cursor-2"
	return resource.HostSourcePage{
		SourcePage: resource.SourcePageMetadata{NextCursor: &next},
		Records:    []viewdata.HostRecord{{Record: f.record}},
	}, nil
}

// Withheld stands for the host's withholding by the schema: it takes the "password" of a "guarded" object out, and
// cannot say yet for a type it has not read.
func (f *lendingResources) Withheld(_ context.Context, _ string, _ v2.AccessRoute, typ, _ string, records []v2.Record) ([]v2.Record, bool, error) {
	if f.unread {
		return nil, false, v2.NewError("UNAVAILABLE", "The schema is not read yet.")
	}
	switch typ {
	case "guarded":
		for i := range records {
			body := maps.Clone(records[i].Body.Map)
			delete(body, "password")
			records[i].Body.Map = body
		}
		return records, true, nil
	case "unread-schema":
		return nil, false, v2.NewError("UNAVAILABLE", "The schema is not read yet.")
	}
	return records, false, nil
}

func lendingTarget(typ string) v2.ReadTarget {
	return v2.ReadTarget{Route: v2.AccessRoute{Connection: "cluster"}, Provider: "owner", Authority: "a", Type: typ, Representation: "json"}
}

func targetRequest(typ string) hostconnections.ResolveTargetRequest {
	return hostconnections.ResolveTargetRequest{Route: v2.AccessRoute{Connection: "cluster"}, Type: typ, Representation: "json"}
}

func borrow(t *testing.T) (*Service, []byte, *lendingResources) {
	t.Helper()
	names := []string{"open", "guarded", "secret", "hidden", "unread-schema"}
	catalog := v2.Catalog{Provider: "owner", Revision: "1", Coverage: v2.Coverage{Kind: "complete"}, Unread: []string{"hidden-group/*", "other/*"}}
	for _, name := range names {
		typ := v2.ResourceType{Type: name}
		if name == "secret" {
			typ.History = &v2.HistoryPolicy{Sensitive: true}
		}
		if name == "hidden" {
			typ.AgentValues = v2.AgentValuesHidden
		}
		catalog.Types = append(catalog.Types, typ)
	}
	resources := &lendingResources{record: v2.Record{
		Reference: v2.ResourceReference{Address: v2.ResourceAddress{Provider: "owner", Authority: "a", Type: "open", ID: "x"}},
		Body: v2.Value{Kind: "map", Map: map[string]v2.Value{
			"name": {Kind: "string", String: "kept"}, "password": {Kind: "string", String: "canary-secret"},
		}},
	}}
	resources.catalog = catalog
	types := append(slices.Clone(names), "hidden-group/*")
	consumer := config.PluginMeta{ID: "guest", Requires: &config.RequiresSpec{Connections: []config.ConnectionRequirement{
		{Plugin: "owner", Operations: []string{"catalog", "get", "enumerate", "update"}, ResourceTypes: types},
	}}}
	owner := config.PluginMeta{ID: "owner", Exports: &config.ExportsSpec{Connections: &config.ConnectionExport{
		Operations: []string{"catalog", "get", "enumerate", "update"}, ResourceTypes: types,
	}}}
	grant, err := config.GrantConnections(consumer, owner, config.LendEveryType())
	require.NoError(t, err)
	boundary := invocation.NewBoundary(fixtureRegistrar{})
	ctx, err := boundary.Admit(invocation.HostContext(context.Background()), "tools.call", invocation.Target{Provider: "guest", Connection: "cluster"})
	require.NoError(t, err)
	service := New("guest", resources, boundary)
	token, stop, err := service.Begin(ctx, "owner", v2.AccessRoute{Connection: "cluster"}, grant, false, nil, func() error { return nil }, types...)
	require.NoError(t, err)
	t.Cleanup(stop)
	return service, token, resources
}

func resolve(t *testing.T, s *Service, token []byte, typ string) (string, error) {
	t.Helper()
	out, err := s.ResolveTarget(context.Background(), token, "owner", targetRequest(typ))
	return out.TargetID, err
}

func TestABorrowersCatalogHoldsNoTypeThatIsNeverLent(t *testing.T) {
	s, token, _ := borrow(t)

	catalog, err := s.Catalog(context.Background(), token, "owner", v2.CatalogRequest{Route: v2.AccessRoute{Connection: "cluster"}})

	require.NoError(t, err)
	var names []string
	for _, typ := range catalog.Types {
		names = append(names, typ.Type)
	}
	require.Equal(t, []string{"open", "guarded", "unread-schema"}, names)
	require.Equal(t, []string{"hidden-group/*"}, catalog.Unread, "an unread group that was not asked for is not told")
	for _, typ := range []string{"secret", "hidden"} {
		_, err = resolve(t, s, token, typ)
		require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err), typ)
	}
}

func TestALentReadHoldsNoWriteOnlyValue(t *testing.T) {
	s, token, _ := borrow(t)
	id, err := resolve(t, s, token, "guarded")
	require.NoError(t, err)
	reference := v2.ResourceReference{Address: v2.ResourceAddress{Provider: "owner", Authority: "a", Type: "guarded", ID: "x"}}

	record, err := s.Get(context.Background(), token, "owner", id, v2.GetRequest{Route: v2.AccessRoute{Connection: "cluster"}, Reference: reference, Representation: "json"})
	require.NoError(t, err)
	require.NotContains(t, record.Body.Map, "password")
	require.Contains(t, record.Body.Map, "name")

	page, err := s.Enumerate(context.Background(), token, "owner", id, v2.EnumerateRequest{Target: lendingTarget("guarded")})
	require.NoError(t, err)
	require.NotContains(t, page.Records[0].Body.Map, "password")
	require.Equal(t, "cursor-2", *page.NextCursor, "a page that was withheld from goes on")

	revision := "r"
	_, err = s.Update(context.Background(), token, "owner", id, v2.MutationRequest{Route: v2.AccessRoute{Connection: "cluster"}, Reference: reference, Operation: "update", ExpectedRevision: &revision})
	require.Equal(t, "GRANT_DENIED", v2.ErrorCode(err), "a whole object written back without what was withheld would erase it")
	require.ErrorContains(t, err, actions.ApplyWriteOnlyRefusal, "the borrower is told why")
}

// throughTheHostServer is the client that a borrower's process holds of a service, over the real host connections server.
func throughTheHostServer(t *testing.T, service *Service, token []byte) (context.Context, hostconnections.Client) {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	hostconnections.RegisterServer(server, service)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///callback", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, conn.Close()) })
	binding := new(hostconnections.Binding)
	require.NoError(t, binding.Bind(conn))
	ctx, err := binding.Context(t.Context(), "owner", v2.AccessRoute{Connection: "cluster"}, token)
	require.NoError(t, err)
	client, err := hostconnections.FromContext(ctx)
	require.NoError(t, err)
	return ctx, client
}

// A write that is cut while the owner makes it may have been made. The host's controller marks every error of a write that it sent; what the owner's plugin refused in words of its own stays that refusal.
func TestAWriteThatIsCutWhileItRunsIsNotKnown(t *testing.T) {
	for name, c := range map[string]struct {
		cut  bool
		fail error
		code string
		// unknown says that the borrower is told the outcome is not known.
		unknown bool
	}{
		"the owner is retired":        {cut: true, fail: status.Error(codes.Canceled, "resource call cancelled"), code: "INTERNAL", unknown: true},
		"the transport is lost":       {fail: status.Error(codes.Unavailable, "resource transport failed"), code: "INTERNAL", unknown: true},
		"the owner refuses the write": {fail: v2.NewError("CONFLICT", "The object changed."), code: "CONFLICT", unknown: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, token, resources := borrow(t)
			resources.mutate = func(ctx context.Context) error {
				if c.cut {
					go s.RetireOwner("owner")
					<-ctx.Done()
				}
				// As the controller answers a write that it sent.
				failed := apperror.ForResource(c.fail, "request")
				failed.Err = actions.MarkOutcomeUnknown(failed.Err)
				return failed
			}
			ctx, client := throughTheHostServer(t, s, token)
			resolved, err := client.ResolveTarget(ctx, "owner", targetRequest("open"))
			require.NoError(t, err)
			revision := "r"

			_, err = client.Update(ctx, "owner", resolved.TargetID, v2.MutationRequest{
				Route: v2.AccessRoute{Connection: "cluster"}, Operation: "update", ExpectedRevision: &revision, Input: v2.Value{Kind: "map", Map: map[string]v2.Value{}},
				Reference: v2.ResourceReference{Address: v2.ResourceAddress{Provider: "owner", Authority: "a", Type: "open", ID: "x"}},
			})

			require.Equal(t, c.code, v2.ErrorCode(err), "%v", err)
			var unknown interface{ ActionOutcomeUnknown() bool }
			require.Equal(t, c.unknown, errors.As(err, &unknown) && unknown.ActionOutcomeUnknown(), "%v", err)
		})
	}
}

// A write that was made is not reported as failed because the schema could not be read a second time.
func TestAWriteThatWasMadeIsAnswered(t *testing.T) {
	s, token, resources := borrow(t)
	id, err := resolve(t, s, token, "open")
	require.NoError(t, err)
	resources.onMutate = func() { resources.unread = true }
	reference := v2.ResourceReference{Address: v2.ResourceAddress{Provider: "owner", Authority: "a", Type: "open", ID: "x"}}
	revision := "r"

	_, err = s.Update(context.Background(), token, "owner", id, v2.MutationRequest{
		Route: v2.AccessRoute{Connection: "cluster"}, Reference: reference, Operation: "update", ExpectedRevision: &revision,
	})

	require.NoError(t, err)
	require.EqualValues(t, 1, resources.writes.Load())
}

func TestATypeWhoseSchemaIsNotReadGivesNoBody(t *testing.T) {
	s, token, _ := borrow(t)
	id, err := resolve(t, s, token, "unread-schema")
	require.NoError(t, err)
	reference := v2.ResourceReference{Address: v2.ResourceAddress{Provider: "owner", Authority: "a", Type: "unread-schema", ID: "x"}}

	record, err := s.Get(context.Background(), token, "owner", id, v2.GetRequest{Route: v2.AccessRoute{Connection: "cluster"}, Reference: reference, Representation: "json"})

	require.Equal(t, "UNAVAILABLE", v2.ErrorCode(err))
	require.Empty(t, record.Body.Map)
}
