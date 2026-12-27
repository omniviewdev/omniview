package actions

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	registryTestPlugin     = "plugin"
	registryTestConnection = "route"
)

type registryTestProvider struct {
	calls atomic.Int64
	// catalogs counts the catalog reads, and onCatalog runs in each.
	catalogs  atomic.Int64
	onCatalog func()
	list      func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error)
	catalog   resourcev2.Catalog
}

func (p *registryTestProvider) Catalog(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
	p.catalogs.Add(1)
	if p.onCatalog != nil {
		p.onCatalog()
	}
	return p.catalog, nil
}

func (p *registryTestProvider) GetActions(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
	p.calls.Add(1)
	return p.list(ctx, route, typ)
}

func (*registryTestProvider) Action(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
	panic("registry dispatched a finite action")
}

func (*registryTestProvider) StreamAction(context.Context, resourcev2.ActionRequest, chan<- sdkaction.Event[resourcev2.Value, resourcev2.ResourceOperationError, resourcev2.ActivityPresentation]) error {
	panic("registry dispatched a streaming action")
}

func (*registryTestProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions, resourcev2.FeatureStreamingActions}}, nil
}

func (*registryTestProvider) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	panic("registry dispatched a finite action")
}

func (*registryTestProvider) StreamActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType, chan<- actionStreamEvent) error {
	panic("registry dispatched a streaming action")
}

type registryFeatureProvider struct {
	*registryTestProvider
	negotiations atomic.Int64
	features     resourcev2.FeatureSet
}

func (p *registryFeatureProvider) Features(context.Context) (resourcev2.FeatureSet, error) {
	p.negotiations.Add(1)
	return p.features, nil
}

func (*registryFeatureProvider) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	panic("registry dispatched a prepared action")
}

func (*registryFeatureProvider) CancelAction(context.Context, string) (bool, error) {
	panic("registry requested cancellation")
}

type registryFixture struct {
	catalog Catalog
	list    []sdkaction.Descriptor
	loads   atomic.Int64
	load    func(context.Context, string) (Catalog, error)
	p       registryTestProvider
}

func newRegistryFixture(t testing.TB, types, actions int) *registryFixture {
	t.Helper()
	generation, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	f := &registryFixture{
		catalog: Catalog{
			Resource:    resourcev2.Catalog{Provider: "provider", Revision: "revision", Coverage: resourcev2.Coverage{Kind: "complete"}},
			Authorities: make(map[string]string, types),
			Stamp:       Stamp{Generation: generation, Epoch: 1, Changes: 1, Revision: "revision", Binding: "native-binding"},
		},
	}
	for i := range types {
		typ := fmt.Sprintf("type-%04d", i)
		f.catalog.Resource.Types = append(f.catalog.Resource.Types, resourcev2.ResourceType{
			Type: typ, DisplayName: typ,
			IdentityDimensions: []resourcev2.Dimension{{Name: "namespace"}},
			QueryDimensions:    []resourcev2.Dimension{{Name: "namespace"}},
			Capabilities: []resourcev2.Capability{{
				Operation: resourcev2.OperationAction,
				Scope:     resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"default"})}},
			}},
			History: &resourcev2.HistoryPolicy{WithholdLabelValues: []string{"private-label"}},
		})
		f.catalog.Authorities[typ] = "host-authority"
	}
	for i := range actions {
		f.list = append(f.list, sdkaction.Descriptor{
			ID: fmt.Sprintf("action-%04d", i), Label: "Inspect", Scope: sdkaction.ScopeType, Effect: sdkaction.EffectRead,
			ParamsSchema: &sdkaction.Schema{
				Properties: map[string]sdkaction.SchemaProperty{"name": {Type: "string"}},
				Required:   []string{"name"},
			},
			Presentation: &sdkaction.Presentation{Agent: new(false)},
		})
	}
	f.p.catalog = f.catalog.Resource
	f.load = func(context.Context, string) (Catalog, error) { return f.catalog, nil }
	f.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
		return f.list, nil
	}
	return f
}

func (f *registryFixture) source(ctx context.Context) Source {
	return Source{
		Context: ctx, Lifetime: f.catalog.Stamp.Generation, Provider: &f.p,
		Stamp: func(context.Context) (Stamp, error) { return f.catalog.Stamp, nil },
		Load: func(ctx context.Context, typ string) (Catalog, error) {
			f.loads.Add(1)
			return f.load(ctx, typ)
		},
		Verify: func(_ context.Context, observed Catalog) error {
			if observed.Stamp != f.catalog.Stamp {
				return errRegistryChanged
			}
			return nil
		},
	}
}

func (f *registryFixture) request() resourcev2.ActionRequest {
	return resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: registryTestConnection}, Action: f.list[len(f.list)-1].ID,
		TypeTarget: &resourcev2.TypeActionTarget{
			Type: f.catalog.Resource.Types[len(f.catalog.Resource.Types)-1].Type, Provider: "provider", Authority: "host-authority",
			Scope: resourcev2.QueryScope{{Dimension: "namespace", Match: resourcev2.ScopeOneOf, Values: new([]string{"default"})}},
		},
		Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: "example"}}},
	}
}

// A cached catalog owns the search metadata and the presentation of its types: a change to what a caller holds never reaches it.
func TestACachedCatalogOwnsSearchMetadataAndPresentation(t *testing.T) {
	declared := resourcev2.ResourceType{
		Type: "t", ShortNames: []string{"po"}, Categories: []string{"all"}, Keywords: []string{"pod"},
		Presentation: &resourcev2.TypePresentation{StatusField: resourcev2.FieldPath{"status", "phase"}},
	}
	owned := ownResourceType(declared)
	owned.ShortNames[0], owned.Categories[0], owned.Keywords[0] = "x", "x", "x"
	owned.Presentation.StatusField[0] = "x"

	require.Equal(t, []string{"po"}, declared.ShortNames)
	require.Equal(t, []string{"all"}, declared.Categories)
	require.Equal(t, []string{"pod"}, declared.Keywords)
	require.Equal(t, resourcev2.FieldPath{"status", "phase"}, declared.Presentation.StatusField)
}

func TestRegistryOwnsObservationsAndPlan(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 2)
	r := NewRegistry()
	source := fixture.source(ctx)
	request := fixture.request()
	request.Input.Map["nested"] = resourcev2.Value{Kind: "list", List: []resourcev2.Value{{Kind: "uint64", Uint: "18446744073709551615"}}}
	request.ExpectedDescriptor = new(fixture.list[1].Clone())

	list, err := r.List(ctx, source, registryTestPlugin, request.Route, request.TypeTarget.Type)
	require.NoError(t, err)
	list[1].ParamsSchema.Required[0] = "changed"
	list[1].Presentation.Agent = new(true)
	fixture.list[1].Effect = sdkaction.EffectWrite
	fixture.catalog.Authorities[request.TypeTarget.Type] = "injected"
	(*fixture.catalog.Resource.Types[0].Capabilities[0].Scope[0].Values)[0] = "different"
	fixture.catalog.Resource.Types[0].History.WithholdLabelValues[0] = "different"

	plan, err := r.Resolve(ctx, source, registryTestPlugin, request, new(false))
	require.NoError(t, err)
	revision, ok := resourcev2.CatalogRevisionFromContext(plan.Context)
	require.True(t, ok)
	require.Equal(t, fixture.catalog.Stamp.Revision, revision)
	require.Equal(t, sdkaction.EffectRead, plan.Request.ExpectedDescriptor.Effect)
	require.False(t, *plan.Request.ExpectedDescriptor.Presentation.Agent)
	request.Input.Map["nested"].List[0].Uint = "0"
	delete(request.Input.Map, "name")
	(*request.TypeTarget.Scope[0].Values)[0] = "changed"
	request.ExpectedDescriptor.ParamsSchema.Required[0] = "changed"
	require.Equal(t, "18446744073709551615", plan.Request.Input.Map["nested"].List[0].Uint)
	require.Equal(t, "example", plan.Request.Input.Map["name"].String)
	require.Equal(t, []string{"default"}, *plan.Request.TypeTarget.Scope[0].Values)
	require.Equal(t, []string{"name"}, plan.Request.ExpectedDescriptor.ParamsSchema.Required)
	require.Equal(t, []string{"private-label"}, plan.Type.History.WithholdLabelValues)

	(*plan.Type.Capabilities[0].Scope[0].Values)[0] = "changed"
	plan.Type.History.WithholdLabelValues[0] = "changed"
	plan.Request.ExpectedDescriptor.ParamsSchema.Required[0] = "changed"
	next, err := r.Resolve(ctx, source, registryTestPlugin, fixture.request(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"private-label"}, next.Type.History.WithholdLabelValues)
	require.Equal(t, []string{"name"}, next.Request.ExpectedDescriptor.ParamsSchema.Required)
	require.EqualValues(t, 1, fixture.loads.Load())
	require.EqualValues(t, 1, fixture.p.calls.Load())
}

func TestRegistryAdmissionRejectsInvalidRuns(t *testing.T) {
	cases := []struct {
		name, code string
		prepare    func(*registryFixture, *resourcev2.ActionRequest, *Source)
	}{
		{"provider", "INVALID_REQUEST", func(_ *registryFixture, in *resourcev2.ActionRequest, _ *Source) { in.TypeTarget.Provider = "other" }},
		{"authority", "RESET_REQUIRED", func(_ *registryFixture, in *resourcev2.ActionRequest, _ *Source) {
			in.TypeTarget.Authority = "old-authority"
		}},
		{"capability", "UNSUPPORTED", func(f *registryFixture, _ *resourcev2.ActionRequest, _ *Source) {
			f.catalog.Resource.Types[0].Capabilities = nil
		}},
		{"scope", "UNSUPPORTED", func(_ *registryFixture, in *resourcev2.ActionRequest, _ *Source) {
			(*in.TypeTarget.Scope[0].Values)[0] = "another-namespace"
		}},
		{"params", "INVALID_REQUEST", func(_ *registryFixture, in *resourcev2.ActionRequest, _ *Source) { delete(in.Input.Map, "name") }},
		{"lane", "UNSUPPORTED", func(f *registryFixture, _ *resourcev2.ActionRequest, _ *Source) { f.list[0].Streaming = true }},
		{"handler", "UNSUPPORTED", func(f *registryFixture, _ *resourcev2.ActionRequest, source *Source) {
			source.Provider = localActionCatalog(f.list)
		}},
		{"open-ui", "UNSUPPORTED", func(f *registryFixture, _ *resourcev2.ActionRequest, _ *Source) {
			f.list[0].Effect = sdkaction.EffectOpenUI
		}},
		{"undeclared effect", "INVALID_REQUEST", func(f *registryFixture, _ *resourcev2.ActionRequest, _ *Source) { f.list[0].Effect = "" }},
		{"no descriptors", "UNSUPPORTED", func(f *registryFixture, _ *resourcev2.ActionRequest, _ *Source) { f.list = nil }},
		{"empty descriptors", "UNSUPPORTED", func(f *registryFixture, _ *resourcev2.ActionRequest, _ *Source) { f.list = []sdkaction.Descriptor{} }},
		{"missing ID", "UNSUPPORTED", func(_ *registryFixture, in *resourcev2.ActionRequest, _ *Source) { in.Action = "not-advertised" }},
		{"stale descriptor", "RESET_REQUIRED", func(f *registryFixture, in *resourcev2.ActionRequest, _ *Source) {
			in.ExpectedDescriptor = new(f.list[0].Clone())
			in.ExpectedDescriptor.Effect = sdkaction.EffectWrite
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			fixture := newRegistryFixture(t, 1, 1)
			input, source := fixture.request(), fixture.source(ctx)
			tc.prepare(fixture, &input, &source)
			_, err := NewRegistry().Resolve(ctx, source, registryTestPlugin, input, new(false))
			require.Equal(t, tc.code, resourcev2.ErrorCode(err), "%v", err)
		})
	}
}

func TestRegistryResolvesScopesWithoutInventingTargets(t *testing.T) {
	for _, scope := range []sdkaction.Scope{sdkaction.ScopeInstance, sdkaction.ScopeType, sdkaction.ScopeConnection} {
		t.Run(string(scope), func(t *testing.T) {
			ctx := t.Context()
			fixture := newRegistryFixture(t, 1, 1)
			fixture.list[0].Scope = scope
			fixture.list[0].Streaming = true
			request := fixture.request()
			wantType := request.TypeTarget.Type
			if scope != sdkaction.ScopeType {
				request.TypeTarget = nil
			}
			if scope == sdkaction.ScopeConnection {
				wantType = ""
			}
			if scope == sdkaction.ScopeInstance {
				request.Reference = resourcev2.ResourceReference{
					Address: resourcev2.ResourceAddress{
						Provider: "provider", Authority: "host-authority", Type: wantType, ID: "object",
						Scope: []resourcev2.ScopeEntry{{Dimension: "namespace", Value: "default"}},
					}, Incarnation: new("uid"),
				}
			}
			fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
				require.Equal(t, request.Route, route)
				require.Equal(t, wantType, typ)
				_, pinned := resourcev2.CatalogRevisionFromContext(ctx)
				require.True(t, pinned)
				return fixture.list, nil
			}
			plan, err := NewRegistry().Resolve(ctx, fixture.source(ctx), registryTestPlugin, request, nil)
			require.NoError(t, err)
			require.Equal(t, scope, plan.Request.Scope())
			require.True(t, plan.Request.ExpectedDescriptor.Streaming)
			if scope == sdkaction.ScopeInstance {
				*request.Reference.Incarnation = "recreated"
				request.Reference.Address.Scope[0].Value = "elsewhere"
				require.Equal(t, "uid", *plan.Request.Reference.Incarnation)
				require.Equal(t, "default", plan.Request.Reference.Address.Scope[0].Value)
			}
		})
	}
}

func TestRegistryPluginScopeHasNoRouteCatalog(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 1)
	source := fixture.source(ctx)
	fixture.list[0].Scope = sdkaction.ScopePlugin
	fixture.list[0].Streaming = true
	request := fixture.request()
	request.Route = resourcev2.AccessRoute{}
	request.TypeTarget = nil
	fixture.load = func(context.Context, string) (Catalog, error) {
		return Catalog{}, resourcev2.NewError("INVALID_REQUEST", "A resource catalog requires a route.")
	}
	source.Stamp = func(context.Context) (Stamp, error) {
		return Stamp{}, resourcev2.NewError("INVALID_REQUEST", "A route stamp requires a route.")
	}
	fixture.p.list = func(ctx context.Context, route resourcev2.AccessRoute, typ string) ([]sdkaction.Descriptor, error) {
		require.Equal(t, request.Route, route)
		require.Empty(t, typ)
		_, pinned := resourcev2.CatalogRevisionFromContext(ctx)
		require.False(t, pinned)
		return fixture.list, nil
	}
	r := NewRegistry()
	plan, err := r.Resolve(ctx, source, registryTestPlugin, request, nil)
	require.NoError(t, err)
	require.Equal(t, sdkaction.ScopePlugin, plan.Request.Scope())
	require.True(t, plan.Request.ExpectedDescriptor.Streaming)
	list, err := r.List(ctx, source, registryTestPlugin, request.Route, "")
	require.NoError(t, err)
	require.Equal(t, request.Action, list[0].ID)
	require.NoError(t, plan.Check(plan.Context))
	require.NoError(t, plan.Verify(plan.Context))
	require.Zero(t, fixture.loads.Load(), "plugin discovery has no route catalog")
}

func TestRegistrySharesLoadsAndLetsWaitersCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fixture := newRegistryFixture(t, 1, 1)
		catalogGate, descriptorGate := make(chan struct{}), make(chan struct{})
		releaseCatalog := sync.OnceFunc(func() { close(catalogGate) })
		releaseDescriptors := sync.OnceFunc(func() { close(descriptorGate) })
		defer releaseCatalog()
		defer releaseDescriptors()
		fixture.load = func(context.Context, string) (Catalog, error) {
			<-catalogGate
			return fixture.catalog, nil
		}
		fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			<-descriptorGate
			return fixture.list, nil
		}
		r := NewRegistry()
		input := fixture.request()
		lookup := func(ctx context.Context, reply chan<- error) {
			_, err := r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, input, nil)
			reply <- err
		}
		const size = 10
		results := make(chan error, size)
		for range size {
			go lookup(ctx, results)
		}
		synctest.Wait()
		require.EqualValues(t, 1, fixture.loads.Load())
		releaseCatalog()
		synctest.Wait()
		require.EqualValues(t, 1, fixture.p.calls.Load())

		waiter, cancel := context.WithCancel(ctx)
		cancelled := make(chan error, 1)
		go lookup(waiter, cancelled)
		synctest.Wait()
		cancel()
		require.ErrorIs(t, <-cancelled, context.Canceled)
		releaseDescriptors()
		for range size {
			require.NoError(t, <-results)
		}
		require.EqualValues(t, 1, fixture.loads.Load())
		require.EqualValues(t, 1, fixture.p.calls.Load())
	})
}

func TestRegistryWaiterDoesNotInheritLeaderCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fixture := newRegistryFixture(t, 1, 1)
		fixture.load = func(ctx context.Context, _ string) (Catalog, error) {
			if fixture.loads.Load() == 1 {
				<-ctx.Done()
				return Catalog{}, resourcev2.NewError("CANCELLED", "Catalog fetch stopped.")
			}
			return fixture.catalog, nil
		}
		r := NewRegistry()
		input := fixture.request()
		lookup := func(ctx context.Context, result chan<- error) {
			_, err := r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, input, nil)
			result <- err
		}
		leader, cancel := context.WithCancel(ctx)
		defer cancel()
		first, second := make(chan error, 1), make(chan error, 1)
		go lookup(leader, first)
		synctest.Wait()
		go lookup(ctx, second)
		synctest.Wait()
		cancel()
		require.Equal(t, "CANCELLED", resourcev2.ErrorCode(<-first))
		require.NoError(t, <-second)
		require.EqualValues(t, 2, fixture.loads.Load())
		require.EqualValues(t, 1, fixture.p.calls.Load())
	})
}

func TestRegistryCallerConflictDoesNotFailOtherWaiters(t *testing.T) {
	for _, sourceChecks := range []bool{false, true} {
		t.Run(fmt.Sprintf("source-checks=%t", sourceChecks), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				fixture := newRegistryFixture(t, 1, 1)
				input := fixture.request()
				gate := make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				defer release()
				fixture.load = func(ctx context.Context, _ string) (Catalog, error) {
					if fixture.loads.Load() == 1 {
						<-gate
					}
					if sourceChecks {
						if _, pinned := resourcev2.QualifiedCatalogRevisionFromContext(ctx, "provider", input.Route); pinned {
							return Catalog{}, CatalogCallerError(resourcev2.NewError("RESET_REQUIRED", "Caller observation is stale."))
						}
					}
					return fixture.catalog, nil
				}
				r := NewRegistry()
				lookup := func(ctx context.Context, result chan<- error) {
					_, err := r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, input, nil)
					result <- err
				}
				pinned := resourcev2.WithCatalogRevisionForRoute(ctx, "provider", input.Route, "old-revision")
				leader, waiter := make(chan error, 1), make(chan error, 1)
				go lookup(pinned, leader)
				synctest.Wait()
				go lookup(ctx, waiter)
				synctest.Wait()
				release()
				require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(<-leader))
				require.NoError(t, <-waiter)
				require.EqualValues(t, 2, fixture.loads.Load())
				require.EqualValues(t, 1, fixture.p.calls.Load())
			})
		})
	}
}

func TestRegistrySharesAcquisitionDeadline(t *testing.T) {
	for _, descriptors := range []bool{false, true} {
		t.Run(fmt.Sprintf("descriptors=%t", descriptors), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				fixture := newRegistryFixture(t, 1, 1)
				if descriptors {
					fixture.p.list = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
						<-ctx.Done()
						return nil, ctx.Err()
					}
				} else {
					fixture.load = func(ctx context.Context, _ string) (Catalog, error) {
						<-ctx.Done()
						return Catalog{}, ctx.Err()
					}
				}
				r := NewRegistry()
				input := fixture.request()
				const callers = 3
				results := make(chan error, callers)
				for range callers {
					go func() {
						_, err := r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, input, nil)
						results <- err
					}()
				}
				synctest.Wait()
				for range callers {
					require.ErrorIs(t, <-results, context.DeadlineExceeded)
				}
				require.EqualValues(t, 1, fixture.loads.Load())
				if descriptors {
					require.EqualValues(t, 1, fixture.p.calls.Load(), "waiters must not restart timed out discovery")
				}
			})
		})
	}
}

func TestRegistryNewStampDoesNotJoinOldFlight(t *testing.T) {
	for _, descriptors := range []bool{false, true} {
		t.Run(fmt.Sprintf("descriptors=%t", descriptors), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				fixture, r := newRegistryFixture(t, 2, 1), NewRegistry()
				input, source := fixture.request(), fixture.source(ctx)
				gate, freshGate := make(chan struct{}), make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				releaseFresh := sync.OnceFunc(func() { close(freshGate) })
				defer release()
				defer releaseFresh()
				var previous Plan
				if descriptors {
					sibling := fixture.request()
					sibling.TypeTarget.Type = fixture.catalog.Resource.Types[0].Type
					var err error
					previous, err = r.Resolve(ctx, source, registryTestPlugin, sibling, nil)
					require.NoError(t, err)
					fixture.gateDescriptorsByRevision(gate, freshGate)
				} else {
					fixture.gateCatalogsByRevision(gate, freshGate)
				}
				type outcome struct {
					plan Plan
					err  error
				}
				lookup := func(result chan<- outcome) {
					plan, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
					result <- outcome{plan: plan, err: err}
				}
				old, fresh := make(chan outcome, 1), make(chan outcome, 1)
				go lookup(old)
				synctest.Wait()
				fixture.catalog.Resource.Revision = "new-revision"
				fixture.catalog.Stamp.Revision = "new-revision"
				fixture.catalog.Stamp.Changes++
				go lookup(fresh)
				synctest.Wait()
				if descriptors {
					previous.Invalidate()
				}
				releaseFresh()
				synctest.Wait()
				var current outcome
				select {
				case current = <-fresh:
					require.NoError(t, current.err)
				default:
					t.Fatal("lookup for a new observation waited for the old flight")
				}
				release()
				require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode((<-old).err))
				require.NoError(t, current.plan.Check(current.plan.Context), "an old reset must preserve the new observation")
			})
		})
	}
}

func (f *registryFixture) gateDescriptorsByRevision(old, current <-chan struct{}) {
	oldRevision := f.catalog.Stamp.Revision
	f.p.list = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
		revision, _ := resourcev2.CatalogRevisionFromContext(ctx)
		if revision == oldRevision {
			<-old
			return nil, resourcev2.NewError("RESET_REQUIRED", "Old provider revision.")
		}
		<-current
		return f.list, nil
	}
}

func (f *registryFixture) gateCatalogsByRevision(old, current <-chan struct{}) {
	oldRevision := f.catalog.Stamp.Revision
	f.load = func(context.Context, string) (Catalog, error) {
		observed := f.catalog
		if observed.Stamp.Revision == oldRevision {
			<-old
		} else {
			<-current
		}
		return observed, nil
	}
}

func TestRegistryBlockedLoadCannotPublishAfterInvalidation(t *testing.T) {
	for _, descriptors := range []bool{false, true} {
		t.Run(fmt.Sprintf("descriptors=%t", descriptors), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				fixture := newRegistryFixture(t, 1, 1)
				gate := make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				defer release()
				if descriptors {
					fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
						if fixture.p.calls.Load() == 1 {
							stale := []sdkaction.Descriptor{fixture.list[0].Clone()}
							<-gate
							return stale, nil
						}
						return fixture.list, nil
					}
				} else {
					fixture.load = func(context.Context, string) (Catalog, error) {
						if fixture.loads.Load() == 1 {
							stale := fixture.catalog
							<-gate
							return stale, nil
						}
						return fixture.catalog, nil
					}
				}
				r := NewRegistry()
				input := fixture.request()
				source := fixture.source(ctx)
				old := make(chan error, 1)
				go func() {
					_, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
					old <- err
				}()
				synctest.Wait()
				r.Invalidate(registryTestPlugin, input.Route.Connection)
				fixture.list[0].Label = "new label"
				current, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
				require.NoError(t, err)
				release()
				require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(<-old))
				require.NoError(t, current.Check(current.Context))
				require.Equal(t, "new label", current.Request.ExpectedDescriptor.Label)
				r.Clear()
				require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(current.Check(current.Context)))
			})
		})
	}
}

func TestRegistryProviderResetReloadsRouteEvidence(t *testing.T) {
	for _, discover := range []bool{false, true} {
		t.Run(fmt.Sprintf("discovery=%t", discover), func(t *testing.T) {
			ctx := t.Context()
			fixture := newRegistryFixture(t, 3, 1)
			input, source := fixture.request(), fixture.source(ctx)
			nativeRevision := fixture.catalog.Resource.Revision
			fixture.load = func(context.Context, string) (Catalog, error) {
				if fixture.catalog.Stamp.Revision != nativeRevision {
					fixture.catalog.Resource.Revision = nativeRevision
					fixture.catalog.Stamp.Revision = nativeRevision
					fixture.catalog.Stamp.Changes++
				}
				return fixture.catalog, nil
			}
			fixture.p.list = func(ctx context.Context, _ resourcev2.AccessRoute, _ string) ([]sdkaction.Descriptor, error) {
				if revision, _ := resourcev2.CatalogRevisionFromContext(ctx); revision != nativeRevision {
					return nil, resourcev2.NewError("RESET_REQUIRED", "Provider catalog revision changed.")
				}
				return fixture.list, nil
			}
			r := NewRegistry()
			first, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
			require.NoError(t, err)

			sibling := fixture.request()
			sibling.TypeTarget.Type = fixture.catalog.Resource.Types[0].Type
			other, err := r.Resolve(ctx, source, registryTestPlugin, sibling, nil)
			require.NoError(t, err)
			coldType := fixture.catalog.Resource.Types[1].Type
			staleCaller := resourcev2.WithCatalogRevision(ctx, "conflicting-revision")
			_, err = r.List(staleCaller, source, registryTestPlugin, input.Route, coldType)
			require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
			require.NoError(t, other.Check(other.Context), "a caller conflict must not retire the route")

			nativeRevision = "new-revision"
			if discover {
				_, err = r.List(ctx, source, registryTestPlugin, input.Route, coldType)
				require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
			} else {
				first.Invalidate()
			}
			require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(other.Check(other.Context)))
			current, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
			require.NoError(t, err)
			revision, _ := resourcev2.CatalogRevisionFromContext(current.Context)
			require.Equal(t, nativeRevision, revision)
			require.EqualValues(t, 2, fixture.loads.Load())
			first.Invalidate()
			require.NoError(t, current.Check(current.Context), "late reset must not evict the replacement")
		})
	}
}

func TestRegistryConcurrentOwnerResetsRetireBothRouteCatalogs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture, r := newRegistryFixture(t, 2, 1), NewRegistry()
		input := fixture.request()
		typ := input.TypeTarget.Type
		boundary := invocation.NewBoundary(nil)
		owner := func() context.Context {
			ctx, err := boundary.Admit(invocation.NewScope(invocation.KindWindow).Context(t.Context()), "resource.GetActions", invocation.Target{})
			require.NoError(t, err)
			return ctx
		}
		first, second := owner(), owner()
		firstRequest, _ := invocation.FromContext(first)
		for _, ctx := range []context.Context{first, second} {
			_, err := r.List(ctx, fixture.source(ctx), registryTestPlugin, input.Route, fixture.catalog.Resource.Types[0].Type)
			require.NoError(t, err)
		}

		oldRevision := fixture.catalog.Stamp.Revision
		const newRevision = "replacement-revision"
		firstGate, secondGate := make(chan struct{}), make(chan struct{})
		releaseFirst := sync.OnceFunc(func() { close(firstGate) })
		releaseSecond := sync.OnceFunc(func() { close(secondGate) })
		defer releaseFirst()
		defer releaseSecond()
		fixture.load = func(context.Context, string) (Catalog, error) {
			if fixture.catalog.Stamp.Revision == oldRevision {
				fixture.catalog.Resource.Revision = newRevision
				fixture.catalog.Stamp.Revision = newRevision
				fixture.catalog.Stamp.Changes++
			}
			return fixture.catalog, nil
		}
		fixture.p.list = func(ctx context.Context, _ resourcev2.AccessRoute, gotType string) ([]sdkaction.Descriptor, error) {
			revision, _ := resourcev2.CatalogRevisionFromContext(ctx)
			if gotType == typ && revision == oldRevision {
				request, _ := invocation.FromContext(ctx)
				if request.Principal() == firstRequest.Principal() {
					<-firstGate
				} else {
					<-secondGate
				}
				return nil, resourcev2.NewError(actionResetRequired, "Provider rejected the old revision.")
			}
			return fixture.list, nil
		}
		discover := func(ctx context.Context, result chan<- error) {
			_, err := r.List(ctx, fixture.source(ctx), registryTestPlugin, input.Route, typ)
			result <- err
		}
		firstReset, secondReset := make(chan error, 1), make(chan error, 1)
		go discover(first, firstReset)
		go discover(second, secondReset)
		synctest.Wait()
		releaseFirst()
		require.Equal(t, actionResetRequired, resourcev2.ErrorCode(<-firstReset))
		releaseSecond()
		require.Equal(t, actionResetRequired, resourcev2.ErrorCode(<-secondReset))

		// The first owner's refresh must not hide a failure to retire the
		// second owner's route. Refresh through the second owner first.
		for _, ctx := range []context.Context{second, first} {
			list, err := r.List(ctx, fixture.source(ctx), registryTestPlugin, input.Route, typ)
			require.NoError(t, err)
			require.Len(t, list, 1)
		}
	})
}

func TestRegistryResetFencesSiblingDiscoveryStillInFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fixture := newRegistryFixture(t, 2, 1)
		source := fixture.source(ctx)
		input := fixture.request()
		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			if fixture.p.calls.Load() == 2 {
				<-gate
				return nil, resourcev2.NewError("RESET_REQUIRED", "Provider rejected stale discovery.")
			}
			return fixture.list, nil
		}
		r := NewRegistry()
		first, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
		require.NoError(t, err)

		sibling := fixture.request()
		sibling.TypeTarget.Type = fixture.catalog.Resource.Types[0].Type
		late := make(chan error, 1)
		go func() {
			_, listErr := r.List(ctx, source, registryTestPlugin, sibling.Route, sibling.TypeTarget.Type)
			late <- listErr
		}()
		synctest.Wait()
		first.Invalidate()
		replacement, err := r.Resolve(ctx, source, registryTestPlugin, sibling, nil)
		require.NoError(t, err)
		release()
		require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(<-late))
		require.NoError(t, replacement.Check(replacement.Context))
	})
}

func TestRegistryFreshnessStampAndLateInvalidation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	fixture := newRegistryFixture(t, 1, 1)
	r := NewRegistry()
	now := time.Now()
	r.now = func() time.Time { return now }
	input, source := fixture.request(), fixture.source(ctx)
	initial, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)

	// The same revision and binding can return after an intervening catalog.
	fixture.catalog.Stamp.Changes += 2
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(initial.Check(initial.Context)))
	require.NoError(t, initial.Verify(initial.Context), "a terminal result only requires native currentness")
	fixture.list[0].Effect = sdkaction.EffectWrite
	current, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)
	initial.Invalidate()
	require.NoError(t, current.Check(current.Context), "a retired plan cannot evict its replacement")
	require.Equal(t, sdkaction.EffectWrite, current.Request.ExpectedDescriptor.Effect)

	stale := input
	stale.ExpectedDescriptor = initial.Request.ExpectedDescriptor
	_, err = r.Resolve(ctx, source, registryTestPlugin, stale, nil)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	_, err = r.Resolve(resourcev2.WithCatalogRevision(ctx, "stale"), source, registryTestPlugin, input, nil)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.NoError(t, current.Check(current.Context), "stale caller expectations cannot poison the cache")
	require.EqualValues(t, 2, fixture.p.calls.Load())

	now = now.Add(registryFreshness)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(current.Check(current.Context)))
	require.NoError(t, current.Verify(current.Context))
	fixture.list[0].Effect = sdkaction.EffectRead
	next, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)
	require.Equal(t, sdkaction.EffectRead, next.Request.ExpectedDescriptor.Effect)
	cancel()
	require.NoError(t, next.Verify(context.WithoutCancel(next.Context)))
	fixture.catalog.Stamp.Epoch++
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(next.Verify(context.WithoutCancel(next.Context))))
}

func TestRegistryFirstObservationAndGenerationReplacement(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 1)
	lifetime, retire := context.WithCancel(ctx)
	defer retire()
	fixture.catalog.Stamp.Generation = lifetime
	fixture.catalog.Stamp.Changes = 0
	fixture.catalog.Stamp.Revision = ""
	fixture.load = func(context.Context, string) (Catalog, error) {
		fixture.catalog.Stamp.Revision = fixture.catalog.Resource.Revision
		fixture.catalog.Stamp.Changes++
		return fixture.catalog, nil
	}
	r := NewRegistry()
	first, err := r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, fixture.request(), nil)
	require.NoError(t, err, "a cold load may establish the first observed revision")
	retire()

	replacement := newRegistryFixture(t, 1, 1)
	replacement.list[0].Label = "replacement"
	next, err := r.Resolve(ctx, replacement.source(ctx), registryTestPlugin, replacement.request(), nil)
	require.NoError(t, err)
	require.Equal(t, "replacement", next.Request.ExpectedDescriptor.Label)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(first.Verify(first.Context)))
	first.Invalidate()
	require.NoError(t, next.Check(next.Context))
}

func TestRegistryRejectsABAObservedDuringCatalogLoad(t *testing.T) {
	for _, authority := range []bool{false, true} {
		t.Run(fmt.Sprintf("authority=%t", authority), func(t *testing.T) {
			ctx := t.Context()
			fixture := newRegistryFixture(t, 1, 1)
			fixture.load = func(context.Context, string) (Catalog, error) {
				if authority {
					fixture.catalog.Stamp.AuthorityChanges += 2
				} else {
					fixture.catalog.Stamp.Changes += 2
				}
				return fixture.catalog, nil
			}
			r := NewRegistry()
			_, err := r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, fixture.request(), nil)
			require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
			require.Zero(t, fixture.p.calls.Load(), "ABA load must not proceed to action discovery")
			fixture.load = func(context.Context, string) (Catalog, error) { return fixture.catalog, nil }
			_, err = r.Resolve(ctx, fixture.source(ctx), registryTestPlugin, fixture.request(), nil)
			require.NoError(t, err)
		})
	}
}

func TestRegistryFencesAuthorityReassignmentAtSameRevision(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 1)
	r := NewRegistry()
	input, source := fixture.request(), fixture.source(ctx)
	first, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)

	typ := input.TypeTarget.Type
	fixture.catalog.Authorities[typ] = "reassigned"
	fixture.catalog.Stamp.AuthorityChanges++
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(first.Check(first.Context)))

	fixture.load = func(context.Context, string) (Catalog, error) {
		fixture.catalog.Authorities[typ] = "current"
		fixture.catalog.Stamp.AuthorityChanges++
		return fixture.catalog, nil
	}
	_, err = r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	input.TypeTarget.Authority = "current"
	next, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err, "a load can publish a same-revision authority assignment")
	require.NoError(t, next.Check(next.Context))
	require.EqualValues(t, 2, fixture.loads.Load())
}

func TestRegistryWarmsExecutionFeaturesOnlyForNormalDiscovery(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 1)
	provider := &registryFeatureProvider{
		registryTestProvider: &fixture.p,
		features: resourcev2.FeatureSet{Traits: []resourcev2.Feature{
			resourcev2.FeaturePreparedActions, resourcev2.FeatureActionCancellation,
		}},
	}
	input, source := fixture.request(), fixture.source(ctx)
	source.Provider = provider
	retained := source
	retained.Discovery = true
	r := NewRegistry()
	_, err := r.List(ctx, retained, registryTestPlugin, input.Route, input.TypeTarget.Type)
	require.NoError(t, err)
	// A retained listing negotiates to leave out what cannot run, and keeps none of it for a run.
	require.EqualValues(t, 1, provider.negotiations.Load())

	_, err = r.List(ctx, source, registryTestPlugin, input.Route, input.TypeTarget.Type)
	require.NoError(t, err)
	initial, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)
	require.True(t, initial.PreparedActions)
	require.True(t, initial.ActionCancellation)
	require.EqualValues(t, 2, provider.negotiations.Load())

	initial.Invalidate()
	provider.features = resourcev2.FeatureSet{}
	_, err = r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), "the new catalog's plugin stated no prepared dispatch")
	require.EqualValues(t, 3, provider.negotiations.Load())
}

func TestRegistryRequiresNegotiatedStreamingSupport(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Streaming = true
	fixture.list[0].Effect = sdkaction.EffectWrite
	provider := &registryFeatureProvider{
		registryTestProvider: &fixture.p,
		features: resourcev2.FeatureSet{Traits: []resourcev2.Feature{
			resourcev2.FeaturePreparedActions, resourcev2.FeatureActionCancellation,
		}},
	}
	input, source := fixture.request(), fixture.source(ctx)
	source.Provider = provider
	r := NewRegistry()
	for _, lane := range []*bool{nil, new(true)} {
		_, err := r.Resolve(ctx, source, registryTestPlugin, input, lane)
		require.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err), "a transport method is not a negotiated capability")
	}
	require.EqualValues(t, 1, provider.negotiations.Load())
	r.Invalidate(registryTestPlugin, input.Route.Connection)
	provider.features.Traits = append(provider.features.Traits, resourcev2.FeatureStreamingActions)
	plan, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)
	require.True(t, plan.Request.ExpectedDescriptor.Streaming)
}

// preparedList is a catalog of descriptors of a plugin that stated prepared dispatch.
type preparedList struct{ localActionCatalog }

func (preparedList) Features(context.Context) (resourcev2.FeatureSet, error) {
	return resourcev2.FeatureSet{Traits: []resourcev2.Feature{resourcev2.FeaturePreparedActions}}, nil
}

func (preparedList) ActionPrepared(context.Context, resourcev2.ActionRequest, resourcev2.ResourceType) (resourcev2.Value, error) {
	panic("registry dispatched a finite action")
}

func TestRegistryDiscoveryCannotWarmExecutionOrReplaceOtherOwners(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 1)
	r := NewRegistry()
	input := fixture.request()
	fixture.catalog.Digest[0] = 1
	retained := fixture.source(ctx)
	retained.Discovery = true
	retainedList := localActionCatalog{fixture.list[0].Clone()}
	retainedList[0].Label = "retained view"
	retained.Provider = preparedList{retainedList}
	retained.Load = func(context.Context, string) (Catalog, error) {
		catalog := fixture.catalog
		catalog.Authorities = nil
		return catalog, nil
	}
	list, err := r.List(ctx, retained, registryTestPlugin, input.Route, input.TypeTarget.Type)
	require.NoError(t, err)
	require.Equal(t, "retained view", list[0].Label)
	_, err = r.Resolve(ctx, retained, registryTestPlugin, input, nil)
	require.Error(t, err)

	boundary := invocation.NewBoundary(nil)
	owner := func() context.Context {
		out, admitErr := boundary.Admit(invocation.NewScope(invocation.KindWindow).Context(ctx), "resource.Action", invocation.Target{})
		require.NoError(t, admitErr)
		return out
	}
	first, second := owner(), owner()
	initial, err := r.Resolve(first, fixture.source(first), registryTestPlugin, input, nil)
	require.NoError(t, err)
	require.Equal(t, "Inspect", initial.Request.ExpectedDescriptor.Label)
	fixture.list[0].Label = "second owner view"
	next, err := r.Resolve(second, fixture.source(second), registryTestPlugin, input, nil)
	require.NoError(t, err)
	require.Equal(t, "second owner view", next.Request.ExpectedDescriptor.Label)
	require.NoError(t, initial.Check(initial.Context))

	conflict := fixture.source(first)
	conflict.Verify = func(_ context.Context, catalog Catalog) error {
		require.Empty(t, catalog.Resource.Types, "verification cannot mutate the cached type data")
		require.Nil(t, catalog.Authorities, "verification cannot mutate cache authority")
		if catalog.Digest[0] != 2 {
			return errRegistryChanged
		}
		return nil
	}
	_, err = r.Resolve(first, conflict, registryTestPlugin, input, nil)
	require.Equal(t, "RESET_REQUIRED", resourcev2.ErrorCode(err))
	require.NoError(t, initial.Check(initial.Context))
	require.EqualValues(t, 2, fixture.p.calls.Load())
}

func TestRegistryObservationPinsOnlyTheApprovedDescriptor(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, 1, 2)
	input, source := fixture.request(), fixture.source(ctx)
	retained := source
	retained.Discovery = true
	r := NewRegistry()
	now := time.Now()
	r.now = func() time.Time { return now }
	observe := func() ActionObservation {
		descriptors, observation, err := r.list(ctx, retained, registryTestPlugin, input.Route, input.TypeTarget.Type)
		require.NoError(t, err)
		require.Equal(t, input.Action, descriptors[1].ID)
		return observation
	}
	first := observe()
	input.ExpectedDescriptor = new(fixture.list[1].Clone())

	approved := WithActionObservation(ctx, first)
	plan, err := r.Resolve(approved, source, registryTestPlugin, input, nil)
	require.NoError(t, err)

	fixture.list[0].Label = "Only a sibling changed"
	observe()
	require.NoError(t, plan.Check(plan.Context))
	now = now.Add(registryFreshness)
	plan, err = r.Resolve(approved, source, registryTestPlugin, input, nil)
	require.NoError(t, err, "expiry with identical approved evidence permits refresh")

	fixture.list[1].Label = "Different description of the approved action"
	observe()
	fixture.list[1].Label = input.ExpectedDescriptor.Label
	current := observe()
	require.Equal(t, actionResetRequired, resourcev2.ErrorCode(plan.Check(plan.Context)))
	_, err = r.Resolve(approved, source, registryTestPlugin, input, nil)
	require.Equal(t, actionResetRequired, resourcev2.ErrorCode(err), "A→B→A does not revive the old observation")

	next, err := r.Resolve(WithActionObservation(ctx, current), source, registryTestPlugin, input, nil)
	require.NoError(t, err, "the fresh approval can replace a stale owner cache")
	require.NoError(t, next.Check(next.Context))
	next.Invalidate()
	observe()
	_, err = r.Resolve(WithActionObservation(ctx, current), source, registryTestPlugin, input, nil)
	require.Equal(t, actionResetRequired, resourcev2.ErrorCode(err), "same-descriptor rediscovery after retirement needs a new approval")
}

func TestRegistryListRefreshesChangedPinsAndStaysWarm(t *testing.T) {
	ctx := t.Context()
	fixture, r := newRegistryFixture(t, 1, 2), NewRegistry()
	input, source := fixture.request(), fixture.source(ctx)
	typ := input.TypeTarget.Type
	list, err := r.List(ctx, source, registryTestPlugin, input.Route, typ)
	require.NoError(t, err)
	require.Equal(t, "Inspect", list[1].Label)
	old, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(t, err)
	require.EqualValues(t, 1, fixture.p.calls.Load())

	retained := source
	retained.Discovery = true
	fixture.list[1].Label = "New declaration"
	_, err = r.List(ctx, retained, registryTestPlugin, input.Route, typ)
	require.NoError(t, err)
	list, err = r.List(ctx, source, registryTestPlugin, input.Route, typ)
	require.NoError(t, err)
	require.Equal(t, "New declaration", list[1].Label)
	require.EqualValues(t, 3, fixture.p.calls.Load())

	// A late reset of the older declaration is a reset all the same: it retires the route's evidence, so the replacement is
	// read again, once, and keeps the route's catalog.
	old.Invalidate()
	for range 3 {
		list, err = r.List(ctx, source, registryTestPlugin, input.Route, typ)
		require.NoError(t, err)
		require.Equal(t, "New declaration", list[1].Label)
	}
	require.EqualValues(t, 2, fixture.loads.Load(), "only the original load and the uncached retained discovery read the route")
	require.EqualValues(t, 4, fixture.p.calls.Load())
}

func TestRegistryListDoesNotReturnPinsRetiredDuringVerification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fixture, r := newRegistryFixture(t, 1, 1), NewRegistry()
		input, source := fixture.request(), fixture.source(ctx)
		typ := input.TypeTarget.Type
		_, err := r.List(ctx, source, registryTestPlugin, input.Route, typ)
		require.NoError(t, err)

		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		stalled := source
		stalled.Verify = func(ctx context.Context, catalog Catalog) error {
			<-gate
			return source.Verify(ctx, catalog)
		}
		type result struct {
			list []sdkaction.Descriptor
			err  error
		}
		late := make(chan result, 1)
		go func() {
			list, listErr := r.List(ctx, stalled, registryTestPlugin, input.Route, typ)
			late <- result{list: list, err: listErr}
		}()
		synctest.Wait()

		retained := source
		retained.Discovery = true
		fixture.list = nil
		_, err = r.List(ctx, retained, registryTestPlugin, input.Route, typ)
		require.NoError(t, err)
		release()
		old := <-late
		require.Empty(t, old.list)
		require.Equal(t, actionResetRequired, resourcev2.ErrorCode(old.err))

		for range 2 {
			list, listErr := r.List(ctx, source, registryTestPlugin, input.Route, typ)
			require.NoError(t, listErr)
			require.Empty(t, list)
		}
		require.EqualValues(t, 3, fixture.p.calls.Load(), "a fresh empty list is warm")
	})
}

func TestRegistryLateDiscoveryThatDiffersEndsBothAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		fixture := newRegistryFixture(t, 1, 1)
		input, source := fixture.request(), fixture.source(ctx)
		retained := source
		retained.Discovery = true
		gate := make(chan struct{})
		release := sync.OnceFunc(func() { close(gate) })
		defer release()
		fixture.p.list = func(context.Context, resourcev2.AccessRoute, string) ([]sdkaction.Descriptor, error) {
			if fixture.p.calls.Load() == 1 {
				previous := []sdkaction.Descriptor{fixture.list[0].Clone()}
				<-gate
				return previous, nil
			}
			return fixture.list, nil
		}
		r := NewRegistry()
		late := make(chan error, 1)
		go func() {
			_, _, listErr := r.list(ctx, retained, registryTestPlugin, input.Route, input.TypeTarget.Type)
			late <- listErr
		}()
		synctest.Wait()
		fixture.list[0].Label = "Current advertisement"
		descriptors, observed, err := r.list(ctx, retained, registryTestPlugin, input.Route, input.TypeTarget.Type)
		require.NoError(t, err)
		release()
		require.Equal(t, actionResetRequired, resourcev2.ErrorCode(<-late))

		// Nothing says which of the two answers is the newer: what rests on the other is observed and approved again.
		input.ExpectedDescriptor = &descriptors[0]
		_, err = r.Resolve(WithActionObservation(ctx, observed), source, registryTestPlugin, input, nil)
		require.Equal(t, actionResetRequired, resourcev2.ErrorCode(err))
		_, observed, err = r.list(ctx, retained, registryTestPlugin, input.Route, input.TypeTarget.Type)
		require.NoError(t, err)
		plan, err := r.Resolve(WithActionObservation(ctx, observed), source, registryTestPlugin, input, nil)
		require.NoError(t, err)
		require.Equal(t, "Current advertisement", plan.Request.ExpectedDescriptor.Label)
	})
}

func TestHumanConsentDoesNotSurviveDescriptorABA(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectDestructive)
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	service := usePipelineGuardRecorder(t, hub)
	presented, approve := holdActionConsent(hub)
	input := pipelineGuardRequest(fixture)
	done := make(chan error, 1)
	go func() {
		_, err := hub.Action(ctx, pipelineGuardPlugin, input)
		done <- err
	}()
	receiveConsentTest(t, presented)

	// Another native discovery consumer observes both declarations while
	// the human's original cached descriptor remains unchanged.
	retained := fixture.source(ctx)
	retained.Discovery = true
	firstLabel := fixture.list[0].Label
	for _, label := range []string{"Replacement declaration", firstLabel} {
		fixture.list[0].Label = label
		_, err := hub.registry.List(ctx, retained, pipelineGuardPlugin, input.Route, input.TypeTarget.Type)
		require.NoError(t, err)
	}
	close(approve)
	requirePipelineCode(t, receiveConsentTest(t, done), actionResetRequired)
	require.Zero(t, provider.dispatches.Load())
	require.Len(t, service.Snapshot().Records, 1)
}

func TestRegistryBoundsAndReusesRouteCatalogs(t *testing.T) {
	ctx := t.Context()
	fixture := newRegistryFixture(t, registryTypeLimit+1, 1)
	source := fixture.source(ctx)
	r := NewRegistry()
	now := time.Now()
	r.now = func() time.Time { return now }
	list := func(route resourcev2.AccessRoute, typ string) {
		now = now.Add(time.Nanosecond)
		_, err := r.List(ctx, source, registryTestPlugin, route, typ)
		require.NoError(t, err)
	}
	types := fixture.catalog.Resource.Types
	route := resourcev2.AccessRoute{Connection: registryTestConnection}
	for _, typ := range types {
		list(route, typ.Type)
	}
	require.EqualValues(t, 1, fixture.loads.Load(), "catalog load must be shared across types")
	list(route, types[len(types)-1].Type)
	require.EqualValues(t, len(types), fixture.p.calls.Load(), "newest descriptor list remains warm")
	list(route, types[0].Type)
	require.EqualValues(t, len(types)+1, fixture.p.calls.Load(), "descriptor capacity evicts oldest")

	for i := range registryCatalogLimit {
		list(resourcev2.AccessRoute{Connection: fmt.Sprintf("other-%d", i)}, types[0].Type)
	}
	require.EqualValues(t, registryCatalogLimit+1, fixture.loads.Load())
	list(route, types[0].Type)
	require.EqualValues(t, registryCatalogLimit+2, fixture.loads.Load(), "route capacity evicts oldest")
}

func BenchmarkRegistryLookup(b *testing.B) {
	ctx := b.Context()
	fixture := newRegistryFixture(b, 64, 500)
	input, source := fixture.request(), fixture.source(ctx)
	r := NewRegistry()
	now := time.Now()
	r.now = func() time.Time { return now }
	_, err := r.Resolve(ctx, source, registryTestPlugin, input, nil)
	require.NoError(b, err)
	b.ReportAllocs()
	for b.Loop() {
		if _, err = r.Resolve(ctx, source, registryTestPlugin, input, nil); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(fixture.loads.Load()-1)/float64(b.N), "catalogs/op")
	b.ReportMetric(float64(fixture.p.calls.Load()-1)/float64(b.N), "action-catalogs/op")
}

func BenchmarkRegistryList(b *testing.B) {
	ctx := b.Context()
	fixture := newRegistryFixture(b, 64, 500)
	input, source := fixture.request(), fixture.source(ctx)
	r := NewRegistry()
	now := time.Now()
	r.now = func() time.Time { return now }
	typ := input.TypeTarget.Type
	_, err := r.List(ctx, source, registryTestPlugin, input.Route, typ)
	require.NoError(b, err)
	b.ReportAllocs()
	for b.Loop() {
		if _, err = r.List(ctx, source, registryTestPlugin, input.Route, typ); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(fixture.loads.Load()-1)/float64(b.N), "catalogs/op")
	b.ReportMetric(float64(fixture.p.calls.Load()-1)/float64(b.N), "action-catalogs/op")
}

func BenchmarkCatalogAdmit(b *testing.B) {
	for _, n := range []int{64, 512} {
		b.Run(fmt.Sprintf("%d-types", n), func(b *testing.B) {
			ctx := b.Context()
			fixture := newRegistryFixture(b, n, 12)
			fixture.load = func(context.Context, string) (Catalog, error) {
				return fixture.catalog, resourcev2.ValidateCatalog(fixture.catalog.Resource)
			}
			input, source := fixture.request(), fixture.source(ctx)
			r := NewRegistry()
			b.ReportAllocs()
			for b.Loop() {
				r.Clear()
				if _, err := r.Resolve(ctx, source, registryTestPlugin, input, nil); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(fixture.loads.Load())/float64(b.N), "catalogs/op")
			b.ReportMetric(float64(fixture.p.calls.Load())/float64(b.N), "action-catalogs/op")
		})
	}
}

// A warm lookup of a type's action does not read every type of the catalog: only a question about it says the type's name, and only then does it matter whether another type is shown under it.
func TestAWarmLookupDoesNotReadEveryTypeOfTheCatalog(t *testing.T) {
	warm := func(types int) float64 {
		fixture := newRegistryFixture(t, types, 1)
		input, source := fixture.request(), fixture.source(t.Context())
		r := NewRegistry()
		now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
		r.now = func() time.Time { return now }
		_, err := r.Resolve(t.Context(), source, registryTestPlugin, input, nil)
		require.NoError(t, err)
		return testing.AllocsPerRun(20, func() {
			_, err = r.Resolve(t.Context(), source, registryTestPlugin, input, nil)
			require.NoError(t, err)
		})
	}

	// What a lookup allocates is a count of its work that no load on the machine changes.
	require.InDelta(t, warm(4), warm(256), 100, "a lookup among 256 types does the work of a lookup among 4")
}
