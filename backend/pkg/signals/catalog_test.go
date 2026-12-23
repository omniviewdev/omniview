package signals_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
	"github.com/omniviewdev/plugin-sdk/pkg/signals/unit"
)

func host() invocation.Principal { return invocation.NewScope(invocation.KindHost).Principal() }

func route(plugin, id string) access.Key { return access.Key{Plugin: plugin, Connection: id} }

func descriptor(plugin, id string) signals.Descriptor {
	return signals.Descriptor{
		ID: id, Kind: signals.KindSeries, Unit: unit.None, Source: hubtest.Source(plugin),
		Applies: signals.Applies{Targets: []signals.Target{{Provider: hubtest.Alpha, Type: "*"}}},
	}
}

func catalogOf(plugin string, ids ...string) signals.Catalog {
	var catalog signals.Catalog
	for _, id := range ids {
		catalog.Descriptors = append(catalog.Descriptors, descriptor(plugin, id))
	}
	return catalog
}

func configured(t *testing.T, config hub.Config) *hub.Hub {
	t.Helper()
	if config.Policy == nil {
		config.Policy = hubtest.Policy(nil)
	}
	h, err := hub.New(config)
	require.NoError(t, err)
	t.Cleanup(h.Close)
	return h
}

func setup(t *testing.T, ids ...string) (*hub.Hub, *hubtest.Fake) {
	t.Helper()
	fake := hubtest.NewFake()
	fake.SetCatalog(catalogOf(hubtest.Alpha, ids...))
	fake.OnQuery(echo)
	return configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}}), fake
}

func echo(_ context.Context, request signals.QueryRequest) (signals.QueryResponse, error) {
	var response signals.QueryResponse
	for _, id := range request.Signals {
		response.Frames = append(response.Frames, numeric(hubtest.Source(hubtest.Alpha), id, request.Subjects, time.Now().UnixMicro()))
	}
	return response, nil
}

func advance(by time.Duration) {
	<-time.After(by)
	synctest.Wait()
}

func catalogRequest(id string) hub.CatalogRequest {
	return hub.CatalogRequest{Subject: hubtest.Subject(hubtest.Alpha, id, "pods", "a")}
}

func warm(t *testing.T, h *hub.Hub) hub.Catalog {
	t.Helper()
	catalog, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
	require.NoError(t, err)
	advance(hub.DispatchInterval)
	return catalog
}

type catalogReply struct {
	catalog hub.Catalog
	err     error
}

func discover(ctx context.Context, h *hub.Hub, id string) <-chan catalogReply {
	ch := make(chan catalogReply, 1)
	go func() {
		catalog, err := h.Catalog(ctx, host(), catalogRequest(id))
		ch <- catalogReply{catalog, err}
	}()
	return ch
}

func TestCatalogJoinsReadersAndExpiresFromReceipt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		release := fake.Hold()
		ctx, cancel := context.WithCancel(t.Context())
		one, two := discover(ctx, h, connection), discover(t.Context(), h, connection)
		synctest.Wait()
		advance(hub.CoalesceDelay - time.Nanosecond)
		require.Empty(t, fake.Describes())
		advance(time.Nanosecond)
		require.Equal(t, []signals.DescribeRequest{{Connection: connection}}, fake.Describes())
		cancel()
		require.ErrorIs(t, (<-one).err, context.Canceled)
		release()
		got := <-two
		require.NoError(t, got.err)
		require.Len(t, got.catalog.Descriptors, 1)
		got.catalog.Descriptors[0].Selected.Descriptor.Applies.Targets[0].Type = "changed"
		advance(hub.CatalogTTL - time.Nanosecond)
		hit, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
		require.NoError(t, err)
		require.Equal(t, "*", hit.Descriptors[0].Selected.Descriptor.Applies.Targets[0].Type)
		require.Len(t, fake.Describes(), 1)
		advance(time.Nanosecond)
		fake.SetCatalog(catalogOf(hubtest.Alpha, "memory"))
		require.Equal(t, "memory", warm(t, h).Descriptors[0].Selected.Descriptor.ID)
		require.Len(t, fake.Describes(), 2)
	})
}

type choosePlugin string

func (pick choosePlugin) Prefer(_ access.Key, _ string, sources []signals.Source) int {
	for i, source := range sources {
		if source.PluginID == string(pick) {
			return i
		}
	}
	return -1
}

func withSources(a, b *hubtest.Fake) hub.Config {
	return hub.Config{
		Providers: hubtest.Providers{hubtest.Alpha: a, hubtest.Beta: b},
		Sources: func(access.Key) []access.Key {
			return []access.Key{route(hubtest.Beta, "provider-route")}
		},
	}
}

func TestCatalogSelectsApplicableClaimsAndQueryUsesTrustedRoute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := hubtest.NewFake(), hubtest.NewFake()
		local := catalogOf(hubtest.Alpha, "cpu", "other", "connection")
		local.Descriptors[1].Applies.Targets[0].Type = "group/*"
		local.Descriptors[2].Applies = signals.Applies{Connection: true}
		a.SetCatalog(local)
		remote := catalogOf(hubtest.Beta, "cpu")
		remote.Descriptors[0].Source.Native = false
		remote.Descriptors[0].Source.ConnectionID = "provider-route"
		remote.Descriptors[0].Recipe = &signals.Recipe{ID: "cpu", Unit: unit.None, Evaluator: "eval", Expression: "opaque", Params: []signals.RecipeParam{{Name: "p", Value: "value"}}}
		b.SetCatalog(remote)
		config := withSources(a, b)
		h := configured(t, config)
		catalog := warm(t, h)
		require.Len(t, catalog.Descriptors, 1)
		cpu := catalog.Descriptors[0]
		require.Equal(t, hubtest.Alpha, cpu.Selected.Provider.Plugin)
		require.Len(t, cpu.Alternatives, 1)
		require.Equal(t, hubtest.Beta, cpu.Alternatives[0].Provider.Plugin)
		require.Nil(t, cpu.Alternatives[0].Descriptor.Recipe)
		request := catalogRequest(connection)
		request.Subject.Subject.Reference = nil
		wide, err := h.Catalog(t.Context(), host(), request)
		require.NoError(t, err)
		require.Equal(t, "connection", wide.Descriptors[0].Selected.Descriptor.ID)
		config.Preferences = choosePlugin(hubtest.Beta)
		preferred := configured(t, config)
		require.Equal(t, hubtest.Beta, warm(t, preferred).Descriptors[0].Selected.Provider.Plugin)
		b.OnQuery(func(_ context.Context, q signals.QueryRequest) (signals.QueryResponse, error) {
			return respond(numeric(remote.Descriptors[0].Source, "cpu", q.Subjects, 1)), nil
		})
		answer := mustQuery(t, preferred, current("a", "cpu"))
		require.Empty(t, a.Queries())
		require.Equal(t, "provider-route", b.Describes()[0].Connection)
		q := b.Queries()[0]
		require.Equal(t, "provider-route", q.Connection)
		require.Equal(t, q.Connection, q.Subjects[0].Subject.Route.Connection)
		require.NoError(t, q.Validate())
		require.Equal(t, []signals.Recipe{*remote.Descriptors[0].Recipe}, q.Recipes)
		require.Equal(t, connection, answer.Frames[0].Meta.Subjects[0].Subject.Route.Connection)
		require.Equal(t, q.Subjects[0].Subject.Reference, answer.Frames[0].Meta.Subjects[0].Subject.Reference)
	})
}

func TestCatalogFailureIsLocalAndUsesHostWords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := hubtest.NewFake(), hubtest.NewFake()
		a.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		a.OnQuery(echo)
		b.SetCatalog(catalogOf(hubtest.Beta, "memory"))
		h := configured(t, withSources(a, b))
		require.Len(t, warm(t, h).Descriptors, 2)
		b.FailDescribe(errors.New("private diagnostic"))
		advance(hub.CatalogTTL)
		catalog := warm(t, h)
		require.Len(t, catalog.Descriptors, 2)
		require.Len(t, catalog.Failures, 1)
		require.Equal(t, signals.StatusOK, catalog.Descriptors[0].Selected.Status)
		require.Equal(t, signals.StatusFailed, catalog.Descriptors[1].Selected.Status)
		require.Equal(t, hub.NewError(hub.ClassFailed).GRPCStatus().Message(), catalog.Descriptors[1].Selected.Message)
		require.NotContains(t, catalog.Failures[0].Message, "private")
		require.Equal(t, signals.StatusOK, mustQuery(t, h, current("a", "cpu")).Frames[0].Meta.Status)
		require.Empty(t, b.Queries())
	})
}

func TestCatalogRejectsInvalidDescriptorAndForeignSourceBeforeQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, corrupt := range []func(*signals.Descriptor){
			func(d *signals.Descriptor) { d.Unit = "" },
			func(d *signals.Descriptor) { d.Source.PluginID = hubtest.Beta },
			func(d *signals.Descriptor) { d.Source.ConnectionID = "other" },
		} {
			h, fake := setup(t)
			catalog := catalogOf(hubtest.Alpha, "cpu")
			corrupt(&catalog.Descriptors[0])
			fake.SetCatalog(catalog)
			got := warm(t, h)
			require.Empty(t, got.Descriptors)
			require.Equal(t, hub.ClassInvalid, got.Failures[0].Class)
			require.Equal(t, signals.StatusInvalidContext, mustQuery(t, h, current("a", "cpu")).Frames[0].Meta.Status)
			require.Empty(t, fake.Queries())
		}
	})
}

func TestCatalogBoundsDescriptorsAndBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, count := range []int{signals.MaxDescriptors, signals.MaxDescriptors + 1} {
			h, fake := setup(t)
			var catalog signals.Catalog
			for i := range count {
				desc := descriptor(hubtest.Alpha, strconv.Itoa(i))
				if count == signals.MaxDescriptors {
					desc.Display = strings.Repeat("x", signals.MaxDisplayBytes)
				}
				catalog.Descriptors = append(catalog.Descriptors, desc)
			}
			fake.SetCatalog(catalog)
			_, err := h.Catalog(t.Context(), host(), catalogRequest(connection))
			require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		}
	})
}

func TestCatalogBoundAndQueuedCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		warm(t, h)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		firstCtx, cancelFirst := context.WithCancel(ctx)
		first := discover(firstCtx, h, "removed")
		var waiting []<-chan catalogReply
		for i := range hub.CatalogEntries - 1 {
			waiting = append(waiting, discover(ctx, h, strconv.Itoa(i)))
		}
		synctest.Wait()
		_, err := h.Catalog(t.Context(), host(), catalogRequest("overflow"))
		require.ErrorIs(t, err, hub.NewError(hub.ClassTooLarge))
		cancelFirst()
		require.ErrorIs(t, (<-first).err, context.Canceled)
		replacement := discover(t.Context(), h, "replacement")
		synctest.Wait()
		cancel()
		for _, reply := range waiting {
			require.ErrorIs(t, (<-reply).err, context.Canceled)
		}
		require.NoError(t, (<-replacement).err)
		require.Equal(t, []signals.DescribeRequest{{Connection: connection}, {Connection: "replacement"}}, fake.Describes())
	})
}

func TestCatalogEvictsLeastRecentlyUsedIdleKeyBeforeTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		read := func(id string) {
			got, err := h.Catalog(t.Context(), host(), catalogRequest(id))
			require.NoError(t, err)
			require.Equal(t, "cpu", got.Descriptors[0].Selected.Descriptor.ID)
		}
		for i := range hub.CatalogEntries {
			read(strconv.Itoa(i))
		}
		read("0") // Touch the oldest entry. The second oldest must leave instead.
		read("new")
		read("0")
		require.Len(t, fake.Describes(), hub.CatalogEntries+1)
		read("1")
		require.Len(t, fake.Describes(), hub.CatalogEntries+2)
	})
}

type pausedLookup struct {
	current hubtest.Providers
	plugin  string
	entered chan struct{}
	resume  chan struct{}
}

func (p *pausedLookup) Provider(plugin string) (signals.Provider, bool) {
	provider, ok := p.current[plugin]
	if plugin == p.plugin && p.entered != nil {
		close(p.entered)
		<-p.resume
		p.entered = nil
	}
	return provider, ok
}

func TestRetireWhileLookingUpProviderFencesBothRoutes(t *testing.T) {
	for _, plugin := range []string{hubtest.Alpha, hubtest.Beta} {
		t.Run(plugin, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a, b := hubtest.NewFake(), hubtest.NewFake()
				config := withSources(a, b)
				lookup := &pausedLookup{
					current: hubtest.Providers{hubtest.Alpha: a, hubtest.Beta: b},
					plugin:  plugin, entered: make(chan struct{}), resume: make(chan struct{}),
				}
				config.Providers = lookup
				h := configured(t, config)
				reading := discover(t.Context(), h, connection)
				<-lookup.entered
				id := connection
				if plugin == hubtest.Beta {
					id = "provider-route"
				}
				fresh := hubtest.NewFake()
				fresh.SetCatalog(catalogOf(plugin, "fresh"))
				lookup.current[plugin] = fresh
				h.Retire(plugin, id)
				close(lookup.resume)
				require.ErrorIs(t, (<-reading).err, hub.NewError(hub.ClassUnavailable))
				require.Empty(t, a.Calls())
				require.Empty(t, b.Calls())
				require.Equal(t, "fresh", warm(t, h).Descriptors[0].Selected.Descriptor.ID)
			})
		})
	}
}

func TestCatalogRetireReleasesQueuedAndRunningReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, fake := setup(t, "cpu")
		release := fake.Hold()
		defer release()
		first := discover(t.Context(), h, connection)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		second := discover(t.Context(), h, "queued")
		synctest.Wait()
		h.Retire(hubtest.Alpha, "queued")
		require.ErrorIs(t, (<-second).err, hub.NewError(hub.ClassUnavailable))
		require.Empty(t, first)
		h.Retire(hubtest.Alpha, connection)
		require.ErrorIs(t, (<-first).err, hub.NewError(hub.ClassUnavailable))
		require.Len(t, fake.Describes(), 1)
		release()
		warm(t, h)
		require.Len(t, fake.Describes(), 2)
	})
}

func TestCatalogAndQueryNeverReachAnUnauthorizedSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := hubtest.NewFake(), hubtest.NewFake()
		a.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		a.OnQuery(echo)
		b.SetCatalog(catalogOf(hubtest.Beta, "cpu"))
		h := configured(t, withSources(a, b))
		grant := invocation.ForAutomation(invocation.NewGrantHandle("grant-0001", hubtest.Alpha, connection)).Principal()
		catalog, err := h.Catalog(t.Context(), grant, catalogRequest(connection))
		require.NoError(t, err)
		require.Empty(t, catalog.Descriptors[0].Alternatives)
		require.Empty(t, catalog.Failures)
		_, err = h.Catalog(t.Context(), grant, catalogRequest("other"))
		require.ErrorIs(t, err, access.ErrNotPermitted)
		_, err = h.Query(t.Context(), invocation.ForAgent("no-policy").Principal(), current("a", "cpu"))
		require.ErrorIs(t, err, access.ErrNotPermitted)
		q := current("a", "cpu")
		q.Subjects = append(q.Subjects, hubtest.Subject(hubtest.Alpha, "other", "pods", "a"))
		answer, err := h.Query(t.Context(), grant, q)
		require.NoError(t, err)
		require.Len(t, answer.NoData, 1)
		require.Equal(t, 1, answer.NoData[0].Subject)
		require.Equal(t, signals.StatusDenied, answer.Frames[answer.NoData[0].Frame].Meta.Status)
		require.Len(t, a.Queries(), 1)
		require.Len(t, a.Queries()[0].Subjects, 1)
		require.Equal(t, connection, a.Queries()[0].Connection)
		require.Equal(t, []signals.DescribeRequest{{Connection: connection}}, a.Describes())
		require.Empty(t, b.Calls())
	})
}

type revokingPreference struct{ revoked atomic.Bool }

func (p *revokingPreference) Prefer(key access.Key, id string, sources []signals.Source) int {
	p.revoked.Store(true)
	return choosePlugin(hubtest.Beta).Prefer(key, id, sources)
}

func (p *revokingPreference) Permits(_ invocation.Principal, key access.Key) bool {
	return key.Plugin == hubtest.Alpha || !p.revoked.Load()
}

func TestCatalogHidesRevokedSourceAfterPreferences(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := hubtest.NewFake(), hubtest.NewFake()
		a.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		b.SetCatalog(catalogOf(hubtest.Beta, "cpu", "private"))
		preference := new(revokingPreference)
		config := withSources(a, b)
		config.Preferences, config.Policy = preference, preference
		catalog := warm(t, configured(t, config))
		require.True(t, preference.revoked.Load())
		require.Len(t, catalog.Descriptors, 1)
		require.Equal(t, hubtest.Alpha, catalog.Descriptors[0].Selected.Provider.Plugin)
		require.Empty(t, catalog.Descriptors[0].Alternatives)
		require.Empty(t, catalog.Descriptors[len(catalog.Descriptors):cap(catalog.Descriptors)])
		require.Zero(t, cap(catalog.Descriptors[0].Alternatives))
	})
}

func TestRetireDuringSourceResolutionFencesOldSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a, b := hubtest.NewFake(), hubtest.NewFake()
		config := withSources(a, b)
		sources := config.Sources
		gate := make(chan struct{})
		config.Sources = func(owner access.Key) []access.Key {
			<-gate
			return sources(owner)
		}
		h := configured(t, config)
		read := discover(t.Context(), h, connection)
		synctest.Wait()
		h.Retire(hubtest.Alpha, connection)
		close(gate)
		require.ErrorIs(t, (<-read).err, hub.NewError(hub.ClassUnavailable))
		require.Empty(t, a.Calls())
		require.Empty(t, b.Calls())
	})
}

type switchPolicy struct{ denied atomic.Bool }

func (p *switchPolicy) Permits(invocation.Principal, access.Key) bool { return !p.denied.Load() }

func TestCatalogRechecksBeforeReturning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake, policy := hubtest.NewFake(), new(switchPolicy)
		fake.SetCatalog(catalogOf(hubtest.Alpha, "cpu"))
		h := configured(t, hub.Config{Providers: hubtest.Providers{hubtest.Alpha: fake}, Policy: policy})
		release := fake.Hold()
		result := discover(t.Context(), h, connection)
		synctest.Wait()
		advance(hub.CoalesceDelay)
		policy.denied.Store(true)
		release()
		denied := <-result
		require.ErrorIs(t, denied.err, access.ErrNotPermitted)
		require.Empty(t, denied.catalog)
	})
}
