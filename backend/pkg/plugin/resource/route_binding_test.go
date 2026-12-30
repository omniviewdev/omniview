package resource

import (
	"context"
	"fmt"
	"maps"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a read of the graph history asks of the plugin. A reference is checked against the catalog and the authority of its route,
// which are the same for every resource of a route, so the host asks the plugin for the catalog once and keeps what it says
// (see [routeBinding]) while nothing changes it. These tests hold that to what a read is allowed to reach: what the sources observe,
// the plan, the settings and the connection are read from the host at every call, and what the plugin says of the route is ended by
// each event that the host learns it changes by.

func smallReadBench(t testing.TB) *readBench {
	t.Helper()
	return newReadBench(t, readBenchSize{nodes: 4, kinds: 2, namespaces: 2})
}

func (b *readBench) route() resourcev2.AccessRoute {
	return resourcev2.AccessRoute{Connection: reachFull}
}

// binding takes the binding of the route of the connection, and tries again when the plugin's catalog was just seen to be of
// another revision, which the host tells the first read that sees it.
func (b *readBench) binding(t testing.TB) *routeBinding {
	t.Helper()
	var err error
	for range 3 {
		var bound *routeBinding
		if bound, err = b.ctrl.bindingOf(testInvocationContext(), "p1", b.route()); err == nil {
			return bound
		}
	}
	require.NoError(t, err)
	return nil
}

// forgetBinding drops the binding the generation of the plugin keeps, as a change that the host did not tell would.
func (b *readBench) forgetBinding() {
	b.ctrl.pluginsMu.Lock()
	defer b.ctrl.pluginsMu.Unlock()
	clear(b.ctrl.plugins["p1"].routeBindings)
}

func (b *readBench) generation() *pluginState {
	b.ctrl.pluginsMu.RLock()
	defer b.ctrl.pluginsMu.RUnlock()
	return b.ctrl.plugins["p1"]
}

func TestGraphHistoryAWarmReadAsksThePluginNothing(t *testing.T) {
	bench := smallReadBench(t)
	ctx := context.Background()
	reads := bench.reads()
	for _, name := range slices.Sorted(maps.Keys(reads)) {
		t.Run(name, func(t *testing.T) {
			_, err := reads[name](ctx)
			require.NoError(t, err)
			assert.Zero(t, bench.catalogReads.Load(), "the catalog of the route was read before, and nothing has changed since")
		})
	}
}

func TestGraphHistoryAReadWithNothingToReachAsksThePluginNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bench := smallReadBench(t)
		// A plan that the connection was still asked for would take the place of the outdated one.
		synctest.Wait()
		bench.forgetBinding()
		held := bench.ingest.connection("p1", reachFull)
		require.NotNil(t, held)
		held.mu.Lock()
		revision := held.revision
		held.mu.Unlock()
		require.True(t, held.revisionChanged(revision+"-newer"), "the plan is outdated: the sources observe nothing")

		_, err := bench.reads()["find"](context.Background())

		assert.Equal(t, "UNAVAILABLE", codeOf(t, err))
		assert.Zero(t, bench.catalogReads.Load(), "a read that reaches nothing is refused before the plugin is asked for a catalog")
	})
}

// Everything but what the plugin says of the route is read at every call: a read after one of these events reaches what it reaches
// after it, and the host never asks the plugin to know it.
func TestGraphHistoryAWarmReadFollowsEveryEventThatChangesWhatItMayReach(t *testing.T) {
	ended := func(code ...string) func(*testing.T, int, error) {
		return func(t *testing.T, _ int, err error) {
			t.Helper()
			require.Error(t, err)
			assert.Contains(t, code, codeOf(t, err))
		}
	}
	for name, test := range map[string]struct {
		event        func(*testing.T, *readBench)
		check        func(*testing.T, int, error)
		endsSessions bool
		// populations are what the call allowed the history to read after the event, and nil when it reached nothing.
		populations []graphhistory.Population
	}{
		"the history asks for the pods to be listed again": {
			event: func(t *testing.T, b *readBench) {
				t.Cleanup(b.history.hold("pods"))
				b.history.sink.emit(graphhistory.Event{
					Kind: graphhistory.EventRelist, Relist: graphhistory.RelistStale,
					Population: graphhistory.Population{Environment: "env-1", Type: "pods", Scope: graphhistory.ScopeKey([]graphhistory.ScopeEntry{{Dimension: "namespace", Value: "ns-0"}})},
				})
			},
			check: func(t *testing.T, nodes int, err error) {
				t.Helper()
				require.NoError(t, err)
				assert.Equal(t, 1, nodes, "the node is read alone: the pods are not observed until they are listed again")
			},
			populations: []graphhistory.Population{{Environment: "env-1", Type: "nodes", Scope: ""}},
		},
		"a catalog of another revision was read": {
			event: func(_ *testing.T, b *readBench) {
				held := b.ingest.connection("p1", reachFull)
				held.mu.Lock()
				revision := held.revision
				held.mu.Unlock()
				held.revisionChanged(revision + "-newer")
			},
			check: ended("UNAVAILABLE"),
		},
		"recording was turned off for the connection": {
			event: func(_ *testing.T, b *readBench) { b.settings.enabled.Store(false) },
			check: ended("UNAVAILABLE"),
		},
		"the connection stopped": {
			event:        func(_ *testing.T, b *readBench) { b.ingest.connectionStopped("p1", reachFull) },
			check:        ended("UNAVAILABLE", "NOT_FOUND"),
			endsSessions: true,
		},
		"the connection was cancelled": {
			event:        func(_ *testing.T, b *readBench) { b.ingest.connection("p1", reachFull).cancel() },
			check:        ended("UNAVAILABLE", "NOT_FOUND"),
			endsSessions: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				bench := smallReadBench(t)
				synctest.Wait() // Finish the connection's initial planning before changing what it observes.
				ctx := t.Context()
				nodes, err := bench.reads()["neighbourhood"](ctx)
				require.NoError(t, err)
				require.Equal(t, 4, nodes, "the node and the pods that run on it are read while they are observed")
				require.Zero(t, bench.catalogReads.Load(), "and the plugin is not asked for anything")
				before := bench.history.allowOf("neighbourhood")

				if test.endsSessions {
					// A stop ends the reach immediately. Hold the sink's resets, which also invalidate the binding, until after the warm read.
					bench.history.sink.mu.Lock()
					defer bench.history.sink.mu.Unlock()
				}
				test.event(t, bench)
				require.NotNil(t, bench.ctrl.currentRouteBinding("p1", reachFull), "the binding is still warm")

				nodes, err = bench.reads()["neighbourhood"](ctx)
				test.check(t, nodes, err)
				assert.Zero(t, bench.catalogReads.Load(), "the read after the event did not ask the plugin")
				if test.populations != nil {
					assert.Equal(t, test.populations, bench.history.allowOf("neighbourhood"), "the allow list of the read is what is observed after the event")
					assert.NotEqual(t, before, bench.history.allowOf("neighbourhood"))
				}
			})
		})
	}
}

// What the plugin says of the route is kept while nothing the host learns of changes it, and each event ends it: the next read
// takes the catalog again, and what it says now.
func TestRouteBindingEndsWithEveryEventThatChangesWhatThePluginSaysOfTheRoute(t *testing.T) {
	// The events that end the sessions of the connection's sources, which end the binding as they end.
	endsSessions := map[string]bool{"the configuration of the connection changed": true}
	for name, test := range map[string]struct {
		event func(*testing.T, *readBench)
		// changed says what the binding taken after the event differs by.
		changed func(*testing.T, *routeBinding, *routeBinding)
	}{
		"a catalog of another revision was seen by another operation": {
			event: func(t *testing.T, b *readBench) {
				t.Helper()
				b.provider.set("r2", map[string][]resourcev2.RelationshipDescriptor{})
				err := b.ctrl.validateReference(testInvocationContext(), "p1", b.route(), *b.root.Reference)
				require.NoError(t, err)
			},
			changed: func(t *testing.T, first, next *routeBinding) {
				t.Helper()
				assert.NotEqual(t, first.revision, next.revision, "the binding is of the revision the host has seen")
				assert.Equal(t, first.active, next.active, "of the same native client: only what it says changed")
			},
		},
		"the configuration of the connection changed": {
			event: func(t *testing.T, b *readBench) {
				t.Helper()
				require.NoError(t, b.ctrl.invalidateProfileRoutes("p1", []string{reachFull}))
			},
			changed: func(t *testing.T, first, next *routeBinding) {
				t.Helper()
				assert.Greater(t, next.epoch, first.epoch)
				assert.NotEqual(t, first.types["pods"].authority, next.types["pods"].authority, "the host assigns the types of the connection new authorities")
			},
		},
		"the plugin started again": {
			event: func(_ *testing.T, b *readBench) { registerMockPlugin(b.ctrl, "p1", b.provider) },
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				bench := smallReadBench(t)
				synctest.Wait() // Finish the connection's initial planning before changing what it observes.
				first := bench.binding(t)
				assert.Same(t, first, bench.binding(t), "the binding is kept while nothing changed")
				assert.Zero(t, bench.catalogReads.Load())

				test.event(t, bench)
				// The ingest plans again from a catalog of another revision that the event read, and the sources it starts anew drop
				// the binding: it has done so before the next one is taken.
				synctest.Wait()
				if endsSessions[name] {
					bench.sessionsEnded(t)
				}

				next := bench.binding(t)
				assert.NotSame(t, first, next, "the binding that was kept before the event is not used after it")
				assert.Same(t, next, bench.binding(t), "and the one taken after it is kept")
				if test.changed != nil {
					test.changed(t, first, next)
				}
			})
		})
	}
}

func TestRouteBindingIsNotUsedWhileTheConnectionChangesOrTheGenerationEnds(t *testing.T) {
	for name, test := range map[string]struct {
		begin func(*pluginState)
		end   func(*pluginState)
	}{
		"the plugin is changing the connection": {
			begin: func(g *pluginState) { g.sourceChanging = map[string]bool{reachFull: true} },
			end:   func(g *pluginState) { g.sourceChanging = nil },
		},
		"the generation of the plugin ended": {
			begin: func(g *pluginState) { g.cancel() },
		},
	} {
		t.Run(name, func(t *testing.T) {
			bench := smallReadBench(t)
			kept := bench.binding(t)
			generation := bench.generation()
			bench.ctrl.pluginsMu.Lock()
			test.begin(generation)
			bench.ctrl.pluginsMu.Unlock()

			bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())

			require.Error(t, err, "what the plugin said before is not what it says while the connection changes")
			assert.Nil(t, bound)
			if test.end != nil {
				bench.ctrl.pluginsMu.Lock()
				test.end(generation)
				bench.ctrl.pluginsMu.Unlock()
				assert.Same(t, kept, bench.binding(t), "and the binding is current again once the plugin is done changing it")
			}
		})
	}
}

// Reads that ask for the binding of a route while the catalog is being read wait for that one fetch, and one that is given up does
// not take it from the others.
func TestRouteBindingReadsShareOneFetchOfTheCatalog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bench := smallReadBench(t)
		bench.forgetBinding()
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		inner := bench.provider.currentCatalog()
		bench.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			once.Do(func() { close(entered) })
			<-release
			return inner(ctx, request)
		})
		given, giveUp := context.WithCancel(testInvocationContext())
		type taken struct {
			bound *routeBinding
			err   error
		}
		leader, followers := make(chan taken, 1), make(chan taken, 4)
		go func() {
			bound, err := bench.ctrl.bindingOf(given, "p1", bench.route())
			leader <- taken{bound, err}
		}()
		<-entered
		for range 4 {
			go func() {
				bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
				followers <- taken{bound, err}
			}()
		}
		synctest.Wait()
		require.Empty(t, followers, "all four followers are waiting for the fetch")

		giveUp()
		left := <-leader
		require.ErrorIs(t, left.err, context.Canceled, "a read that is given up leaves at once")

		// Split another read at bindingOf's cache miss. It resumes in bindRoute only after the shared flight has ended.
		require.Nil(t, bench.ctrl.currentRouteBinding("p1", bench.route().Connection))
		close(release)
		var bound *routeBinding
		for range 4 {
			got := <-followers
			require.NoError(t, got.err, "and the reads that came after it get the binding the fetch took")
			if bound == nil {
				bound = got.bound
			}
			assert.Same(t, bound, got.bound)
		}
		late, err := bench.ctrl.bindRoute(testInvocationContext(), "p1", bench.route())
		require.NoError(t, err)
		assert.Same(t, bound, late, "the delayed read reuses the binding the flight kept")
		assert.Equal(t, int64(1), bench.catalogReads.Load(), "the plugin was asked for its catalog once for all of them")
		assert.Same(t, bound, bench.binding(t), "and what it said is kept")
	})
}

// waitUntilBlockedIn waits until count goroutines are waiting in a select inside a function.
func waitUntilBlockedIn(t testing.TB, function string, count int) {
	t.Helper()
	require.Eventually(t, func() bool {
		var dump strings.Builder
		if err := pprof.Lookup("goroutine").WriteTo(&dump, 2); err != nil {
			return false
		}
		waiting := 0
		for _, goroutine := range strings.Split(dump.String(), "\n\n") {
			if strings.Contains(goroutine, function) && strings.Contains(goroutine, "[select") {
				waiting++
			}
		}
		return waiting >= count
	}, 10*time.Second, time.Millisecond, "%d goroutines wait in %s", count, function)
}

// A read that waits for a fetch of the catalog that began before an event is handed what the fetch read before it. It does not use
// that: it takes the binding again.
func TestRouteBindingAReadThatWaitedForAFetchFromBeforeAnEventDoesNotUseWhatItReturned(t *testing.T) {
	bench := smallReadBench(t)
	old := bench.binding(t)
	require.NoError(t, bench.ctrl.invalidateProfileRoutes("p1", []string{reachFull}), "the configuration of the connection changed")
	began, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _, _ = bench.ctrl.bindingFlights.Do("p1\x00"+reachFull, func() (any, error) {
			close(began)
			<-release
			return old, nil
		})
	}()
	<-began
	taken := make(chan *routeBinding, 1)
	go func() {
		bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		if err != nil {
			t.Error(err)
		}
		taken <- bound
	}()
	waitUntilBlockedIn(t, "(*controller).fetchBinding", 1)
	bench.catalogReads.Store(0)

	close(release)

	bound := <-taken
	require.NotNil(t, bound)
	assert.NotSame(t, old, bound, "what the fetch returned was read before the change")
	assert.Greater(t, bound.epoch, old.epoch, "the binding the read uses was taken after it")
	assert.Positive(t, bench.catalogReads.Load(), "and the plugin was asked for its catalog again")
}

func TestRouteBindingRetriesCatalogAuthorityConflict(t *testing.T) {
	bench := smallReadBench(t)
	old := bench.binding(t)
	before := bench.catalogReads.Load()
	bench.forgetBinding()
	started, release := make(chan struct{}), make(chan struct{})
	first := bench.ctrl.bindingFlights.DoChan("p1\x00"+reachFull, func() (any, error) {
		close(started)
		<-release
		return nil, errCatalogRevisionChanged
	})
	<-started
	type result struct {
		bound *routeBinding
		err   error
	}
	results := make(chan result, 1)
	go func() {
		bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		results <- result{bound: bound, err: err}
	}()
	waitUntilBlockedIn(t, "(*controller).fetchBinding", 1)
	close(release)
	<-first
	taken := <-results
	require.NoError(t, taken.err)
	require.NotSame(t, old, taken.bound)
	require.Equal(t, old.revision, taken.bound.revision)
	require.Equal(t, before+1, bench.catalogReads.Load(), "the conflict triggers one fresh provider acquisition")
}

// A binding belongs to the generation of the plugin that gave it, whatever else it says: one that a fetch from before the plugin
// started again returns is not used, though its epoch, its native client and its revision are those of the generation that runs.
func TestRouteBindingOfAnotherGenerationIsNotUsedWhateverItSays(t *testing.T) {
	bench := smallReadBench(t)
	old := bench.binding(t)
	registerMockPlugin(bench.ctrl, "p1", bench.provider)
	current := bench.binding(t)
	require.NotSame(t, old.generation, current.generation)
	forged := *current
	forged.generation = old.generation
	bench.forgetBinding()
	began, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _, _ = bench.ctrl.bindingFlights.Do("p1\x00"+reachFull, func() (any, error) {
			close(began)
			<-release
			return &forged, nil
		})
	}()
	<-began
	taken := make(chan *routeBinding, 1)
	go func() {
		bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		if err != nil {
			t.Error(err)
		}
		taken <- bound
	}()
	waitUntilBlockedIn(t, "(*controller).fetchBinding", 1)

	close(release)

	bound := <-taken
	require.NotNil(t, bound)
	assert.Same(t, current.generation, bound.generation)
}

func TestRouteBindingsOfAGenerationAreBounded(t *testing.T) {
	bench := smallReadBench(t)
	generation := bench.generation()
	bench.ctrl.pluginsMu.Lock()
	clear(generation.routeBindings)
	for i := range maxRouteBindings {
		generation.routeBindings[fmt.Sprintf("other-%d", i)] = &routeBinding{generation: generation}
	}
	held := len(generation.routeBindings)
	bench.ctrl.pluginsMu.Unlock()
	require.Equal(t, maxRouteBindings, held)
	bench.catalogReads.Store(0)

	for range 2 {
		bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		require.NoError(t, err, "a read is answered when the generation keeps as many bindings as it may")
		assert.Equal(t, "p1", bound.provider)
	}

	bench.ctrl.pluginsMu.RLock()
	defer bench.ctrl.pluginsMu.RUnlock()
	assert.Len(t, generation.routeBindings, maxRouteBindings, "and keeps no more")
	assert.Equal(t, int64(2), bench.catalogReads.Load(), "so the next read takes the catalog again")
}

// The binding answers as the catalog and the authority of the route do: it is the same check, made against the one catalog the
// plugin was asked for, and a reference is refused for the same reason in the same words.
func TestValidateBoundReferenceAnswersAsTheCatalogDoes(t *testing.T) {
	bench := smallReadBench(t)
	ctx := testInvocationContext()
	pod := *bench.pod.Reference
	node := *bench.root.Reference
	empty := ""
	for name, reference := range map[string]resourcev2.ResourceReference{
		"a node":                              node,
		"a pod":                               pod,
		"a pod with an incarnation":           func() resourcev2.ResourceReference { r := pod; r.Incarnation = new("uid-p1"); return r }(),
		"an empty incarnation":                func() resourcev2.ResourceReference { r := pod; r.Incarnation = &empty; return r }(),
		"another provider":                    func() resourcev2.ResourceReference { r := pod; r.Address.Provider = "other"; return r }(),
		"another authority":                   func() resourcev2.ResourceReference { r := pod; r.Address.Authority = "local:not-this-one"; return r }(),
		"a type the catalog does not declare": func() resourcev2.ResourceReference { r := pod; r.Address.Type = "nothing"; return r }(),
		"a pod without its namespace":         func() resourcev2.ResourceReference { r := pod; r.Address.Scope = nil; return r }(),
		"a node with a namespace":             func() resourcev2.ResourceReference { r := node; r.Address.Scope = pod.Address.Scope; return r }(),
		"a pod in a dimension the type does not declare": func() resourcev2.ResourceReference {
			r := pod
			r.Address.Scope = []resourcev2.ScopeEntry{{Dimension: "zone", Value: "z"}}
			return r
		}(),
		"an address without a name": func() resourcev2.ResourceReference { r := pod; r.Address.ID = ""; return r }(),
	} {
		t.Run(name, func(t *testing.T) {
			want := bench.ctrl.validateReference(ctx, "p1", bench.route(), reference)
			bench.catalogReads.Store(0)

			got := bench.ingest.ValidateReference(ctx, "p1", bench.route(), reference)

			assert.Zero(t, bench.catalogReads.Load(), "the plugin is not asked")
			if want == nil {
				require.NoError(t, got)
				return
			}
			require.Error(t, got)
			assert.Equal(t, ingestErrorCode(want), ingestErrorCode(got))
			assert.Equal(t, want.Error(), got.Error())
		})
	}
}

// A read that begins after an event never has a binding from before it, whatever else is reading.
func TestRouteBindingIsNeverOlderThanTheLastEventToARead(t *testing.T) {
	bench := smallReadBench(t)
	generation := bench.generation()
	stop := make(chan struct{})
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route()); err == nil && bound.provider != "p1" {
					t.Error("a binding of another route")
					return
				}
			}
		}()
	}
	for range 20 {
		require.NoError(t, bench.ctrl.invalidateProfileRoutes("p1", []string{reachFull}))
		bench.ctrl.pluginsMu.RLock()
		epoch := generation.sourceEpoch[reachFull]
		bench.ctrl.pluginsMu.RUnlock()

		bound := bench.binding(t)

		assert.GreaterOrEqual(t, bound.epoch, epoch, "the binding a read gets after the event was taken after it")
	}
	close(stop)
	readers.Wait()
}

// replaceClient makes the plugin answer as if it had replaced its native client: with a catalog bound to a client the host has not seen.
func (b *readBench) replaceClient(t testing.TB) {
	t.Helper()
	epoch, err := resourcev2.NewCatalogBindingEpoch()
	require.NoError(t, err)
	revision, err := resourcev2.BindCatalogRevision(epoch, "r1")
	require.NoError(t, err)
	inner := b.provider.currentCatalog()
	b.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		read, readErr := inner(ctx, request)
		if readErr == nil {
			read.Revision = revision
		}
		return read, readErr
	})
}

// podsLeaveAndReturn makes the catalog of the plugin lose the pods, which another operation of the host sees, and then get them back as
// they were: the revision of a catalog is a hash of its content, so it is the one it was, and the host gives the pods an authority they
// did not have.
func (b *readBench) podsLeaveAndReturn(t testing.TB) {
	t.Helper()
	ctx := testInvocationContext()
	podsLeft := &atomic.Bool{}
	inner := b.provider.currentCatalog()
	b.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		read, err := inner(ctx, request)
		if err == nil && podsLeft.Load() {
			read.Types = slices.DeleteFunc(slices.Clone(read.Types), func(descriptor resourcev2.ResourceType) bool { return descriptor.Type == "pods" })
		}
		return read, err
	})
	declared := map[string][]resourcev2.RelationshipDescriptor{}
	observe := func() {
		require.NoError(t, b.ctrl.validateReference(ctx, "p1", b.route(), *b.root.Reference), "an operation of the host sees the catalog")
	}
	podsLeft.Store(true)
	b.provider.set("r2", declared)
	observe()
	podsLeft.Store(false)
	b.provider.set("r1", declared)
	observe()
}

// A revision is a hash of the content of the catalog, so a catalog can return to an earlier one: a type that left comes back, and the
// host gives it an authority it did not have. The binding that was taken before it left is not current again when it returns.
func TestRouteBindingOfACatalogThatReturnedToAnEarlierRevisionIsNotCurrentAgain(t *testing.T) {
	bench := smallReadBench(t)
	ctx := testInvocationContext()
	first := bench.binding(t)

	bench.podsLeaveAndReturn(t)

	next := bench.binding(t)
	assert.NotSame(t, first, next, "the binding of the catalog before it changed and changed back is not current")
	assert.NotEqual(t, first.types["pods"].authority, next.types["pods"].authority, "the host gave the pods an authority when they came back")
	pod := *bench.pod.Reference
	pod.Address.Authority = next.types["pods"].authority
	require.NoError(t, bench.ingest.ValidateReference(ctx, "p1", bench.route(), pod), "a pod is named with the authority the host assigns it")
	pod.Address.Authority = first.types["pods"].authority
	err := bench.ingest.ValidateReference(ctx, "p1", bench.route(), pod)
	require.Error(t, err)
	assert.Equal(t, "RESET_REQUIRED", ingestErrorCode(err), "and not with the one it had before")
}

// A fetch that began before the catalog changed and changed back returns what it read before: the revision it names is the one the host
// observes again, but the host has seen the catalog change since, and the binding is not used.
func TestRouteBindingAFetchFromBeforeACatalogChangedAndChangedBackIsNotUsed(t *testing.T) {
	bench := smallReadBench(t)
	first := bench.binding(t)
	bench.forgetBinding()
	began, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _, _ = bench.ctrl.bindingFlights.Do("p1\x00"+reachFull, func() (any, error) {
			close(began)
			<-release
			return first, nil
		})
	}()
	<-began
	taken := make(chan *routeBinding, 1)
	go func() {
		bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		if err != nil {
			t.Error(err)
		}
		taken <- bound
	}()
	waitUntilBlockedIn(t, "(*controller).fetchBinding", 1)
	bench.podsLeaveAndReturn(t)

	close(release)

	bound := <-taken
	require.NotNil(t, bound)
	assert.NotSame(t, first, bound)
	assert.NotEqual(t, first.types["pods"].authority, bound.types["pods"].authority, "the pods have the authority the host gave them when they came back")
}

// A fetch whose catalog was read before another operation saw a newer revision writes the older back when it is done. What it took is
// not kept, and the fetch is made again.
func TestRouteBindingAFetchOfAnOlderCatalogDoesNotOutlastTheObservationOfANewerOne(t *testing.T) {
	bench := smallReadBench(t)
	first := bench.binding(t)
	bench.forgetBinding()
	entered, release := make(chan struct{}), make(chan struct{})
	stalled := &atomic.Bool{}
	inner := bench.provider.currentCatalog()
	bench.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		read, err := inner(ctx, request)
		if stalled.CompareAndSwap(false, true) {
			close(entered)
			<-release
		}
		return read, err
	})
	taken := make(chan *routeBinding, 1)
	go func() {
		bound, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		if err != nil {
			t.Error(err)
		}
		taken <- bound
	}()
	<-entered
	bench.provider.set("r2", map[string][]resourcev2.RelationshipDescriptor{})
	require.NoError(t, bench.ctrl.validateReference(testInvocationContext(), "p1", bench.route(), *bench.root.Reference), "another operation sees the newer revision")

	close(release)

	bound := <-taken
	require.NotNil(t, bound)
	assert.NotEqual(t, first.revision, bound.revision, "the binding is of the revision the plugin has, not of the catalog that was held up")
	bench.ctrl.pluginsMu.RLock()
	defer bench.ctrl.pluginsMu.RUnlock()
	assert.Equal(t, bound.revision, bench.ctrl.plugins["p1"].catalogBindings[reachFull].revision)
}

// A plugin that replaces its native client ends the sessions that followed the old one. The host does not see the new client until
// something asks the plugin; the sources stopping is that, and the next read is told what the next operation is told.
func TestRouteBindingEndsWhenTheSessionsThatFollowedTheNativeClientEnd(t *testing.T) {
	bench := smallReadBench(t)
	first := bench.binding(t)
	bench.replaceClient(t)

	_, err := bench.reads()["history"](context.Background())
	require.NoError(t, err, "nothing of the host has seen the new client: the read answers from the binding it holds")
	assert.Zero(t, bench.catalogReads.Load())

	for _, open := range bench.open {
		open.stream.once.Do(func() { close(open.stream.closed) })
	}

	require.Eventually(t, func() bool {
		bench.ctrl.pluginsMu.RLock()
		defer bench.ctrl.pluginsMu.RUnlock()
		_, kept := bench.ctrl.plugins["p1"].routeBindings[reachFull]
		return !kept
	}, 10*time.Second, time.Millisecond, "the binding ends when the sessions end")
	_, err = bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
	require.Error(t, err)
	assert.Equal(t, "RESET_REQUIRED", ingestErrorCode(err), "the first read that sees a native client the host has not seen is told to acquire the catalog again")
	assert.NotEqual(t, first.active, bench.binding(t).active, "and the next takes a binding of the new client")
}

// A fetch that fails fails the reads that wait for it, and is not kept: a read after it asks the plugin again.
func TestRouteBindingAFetchThatFailsFailsTheReadsWaitingForItAndIsNotKept(t *testing.T) {
	bench := smallReadBench(t)
	bench.forgetBinding()
	entered, release := make(chan struct{}), make(chan struct{})
	failing := &atomic.Bool{}
	failing.Store(true)
	inner := bench.provider.currentCatalog()
	bench.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		if failing.CompareAndSwap(true, false) {
			close(entered)
			<-release
			return resourcev2.Catalog{}, resourcev2.NewError("UNAVAILABLE", "The plugin is busy.")
		}
		return inner(ctx, request)
	})
	failed := make(chan error, 2)
	read := func() {
		_, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		failed <- err
	}
	go read()
	<-entered
	go read()
	waitUntilBlockedIn(t, "(*controller).fetchBinding", 2)

	close(release)

	for range 2 {
		err := <-failed
		require.Error(t, err)
		assert.Equal(t, "UNAVAILABLE", ingestErrorCode(err), "both reads that waited for the fetch have its error")
	}
	bench.ctrl.pluginsMu.RLock()
	_, kept := bench.ctrl.plugins["p1"].routeBindings[reachFull]
	bench.ctrl.pluginsMu.RUnlock()
	assert.False(t, kept, "an error is not kept")
	assert.NotNil(t, bench.binding(t), "and the read after it takes the binding")
}

func TestRouteBindingEndsWhenTheConnectionOrThePluginStops(t *testing.T) {
	t.Run("the connection stops", func(t *testing.T) {
		bench := smallReadBench(t)
		first := bench.binding(t)
		release, err := bench.ctrl.fenceStoppedRoute(nil, "p1", reachFull, nil)
		require.NoError(t, err)
		_, err = bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())
		require.Error(t, err, "the binding of a connection that is stopping is not used")
		release()

		next := bench.binding(t)

		assert.NotSame(t, first, next)
		assert.Greater(t, next.epoch, first.epoch)
	})
	t.Run("the plugin stops", func(t *testing.T) {
		bench := smallReadBench(t)
		bench.binding(t)
		require.NoError(t, bench.ctrl.OnPluginStop("p1", config.PluginMeta{}))

		_, err := bench.ctrl.bindingOf(testInvocationContext(), "p1", bench.route())

		require.Error(t, err, "a plugin that stopped has no binding")
	})
}

// The service takes the real validation here, which the rigs of the other tests of the reach do not. After each event that can change
// the authority of a type, a read about a pod that is named with the authority it had is refused exactly when the host assigns
// another.
func TestGraphHistoryTheRealValidationRefusesExactlyTheReferencesAnEventMadeStale(t *testing.T) {
	// The events that end the sessions of the connection's sources, which end the binding as they end.
	endsSessions := map[string]bool{"the connection was configured again": true, "the native client was replaced and seen": true}
	for name, event := range map[string]func(*testing.T, *readBench){
		"the plugin started again": func(_ *testing.T, b *readBench) { registerMockPlugin(b.ctrl, "p1", b.provider) },
		"the connection was configured again": func(t *testing.T, b *readBench) {
			require.NoError(t, b.ctrl.invalidateProfileRoutes("p1", []string{reachFull}))
		},
		"the native client was replaced and seen": func(t *testing.T, b *readBench) {
			b.replaceClient(t)
			require.Error(t, b.ctrl.validateReference(testInvocationContext(), "p1", b.route(), *b.root.Reference), "the first operation that sees it is told to acquire the catalog again")
		},
	} {
		t.Run(name, func(t *testing.T) {
			bench := smallReadBench(t)
			before := bench.binding(t).types["pods"].authority
			event(t, bench)
			if endsSessions[name] {
				bench.sessionsEnded(t)
			}
			after := bench.binding(t).types["pods"].authority

			_, err := bench.service.History(context.Background(), graphquery.HistoryRequest{Target: bench.pod})

			refused := err != nil && codeOf(t, err) == "RESET_REQUIRED"
			assert.Equal(t, before != after, refused, "refused when the host assigns another authority, and not otherwise")
		})
	}
}

func TestRouteBindingsThatAreNoLongerCurrentAreDroppedWhenAGenerationKeepsAsManyAsItMay(t *testing.T) {
	bench := smallReadBench(t)
	generation := bench.generation()
	bench.ctrl.pluginsMu.Lock()
	clear(generation.routeBindings)
	for i := range maxRouteBindings {
		generation.routeBindings[fmt.Sprintf("gone-%d", i)] = &routeBinding{}
	}
	bench.ctrl.pluginsMu.Unlock()
	bench.catalogReads.Store(0)

	bound := bench.binding(t)

	assert.Same(t, bound, bench.binding(t), "the binding of the connection is kept: every other one was no longer current")
	assert.Equal(t, int64(1), bench.catalogReads.Load())
	bench.ctrl.pluginsMu.RLock()
	defer bench.ctrl.pluginsMu.RUnlock()
	assert.Len(t, generation.routeBindings, 1)
}

// sessionsEnded waits until no source of the connection follows its type: the sessions that an event ended have ended, and each of
// them has dropped the binding as it ended.
func (b *readBench) sessionsEnded(t testing.TB) {
	t.Helper()
	require.Eventually(t, func() bool { return !b.reaches(reachFull, "nodes") && !b.reaches(reachFull, "pods") }, 10*time.Second, time.Millisecond, "the sessions end")
}
