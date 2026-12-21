package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	logging "github.com/omniviewdev/plugin-sdk/log"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// withDefaultRepresentation gives the types of the test catalog the default representation that a population is resolved by: a watch names a type and no representation.
func withDefaultRepresentation(provider *scriptedSourceProvider) {
	catalog := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		out, err := catalog(ctx, request)
		for i := range out.Types {
			out.Types[i].DefaultRepresentation = out.Types[i].Representations[0].ID
		}
		return out, err
	})
}

// withJobType adds a second type to the catalog of the test provider, a copy of its first.
func withJobType(provider *scriptedSourceProvider) {
	catalog := provider.currentCatalog()
	provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
		out, err := catalog(ctx, request)
		job := out.Types[0]
		job.Type, job.DisplayName = "native::Job", "Job"
		out.Types = append(out.Types, job)
		return out, err
	})
}

type tickResult struct {
	release func()
	err     error
}

func beginTick(ctx context.Context, ticks graphquery.Ticks, population graphquery.LivePopulation, changed, ended func()) <-chan tickResult {
	result := make(chan tickResult, 1)
	go func() {
		release, err := ticks.Follow(ctx, invocation.NewScope(invocation.KindHost).Principal(), population, changed, ended)
		result <- tickResult{release: release, err: err}
	}()
	return result
}

func tickPopulation(target ResolvedTarget) graphquery.LivePopulation {
	return graphquery.LivePopulation{Plugin: "p1", Connection: target.Target.Route.Connection, Type: target.Target.Type, Scope: nil}
}

// Only the connection's recording plan and the provider's stream are scripted.
// The service, native window transport, population admission and session are real.
type tickService struct {
	ctx      context.Context
	realm    hostWindowRealm
	events   *recordingEmitter
	service  *GraphQueryService
	reader   readWatcher
	upkeep   *graphquery.Upkeep
	request  GraphWatchRequest
	opens    <-chan scriptedSourceOpen
	nudges   chan graphquery.Nudge
	clock    *watchClock
	plan     access.Observation
	offline  bool
	pauseOne chan struct{}
}

func (r *tickService) Connected() []access.Key {
	return []access.Key{{Plugin: "p1", Connection: "conn-1"}}
}

func (r *tickService) Observe(ctx context.Context, _, _ string) (access.Observation, error) {
	plan, offline := r.plan, r.offline
	if resume := r.pauseOne; resume != nil {
		r.pauseOne = nil
		select {
		case <-resume:
		case <-ctx.Done():
			return access.Observation{}, ctx.Err()
		}
	}
	if offline {
		return access.Observation{}, access.ErrNotConnected
	}
	return plan, nil
}

// newTickService is the hub over the controller's sources, for a native window of the host. A test that needs more of the provider than its catalog says so in configure.
func newTickService(t *testing.T, configure ...func(*scriptedSourceProvider)) *tickService {
	t.Helper()
	return newTickServiceOver(t, newHostWindowRealm(), nil, configure...)
}

// newTickServiceOver is newTickService for the windows of a realm that the test made, over the policy of the host that it made: the caller of the service is the realm's window. A nil policy
// admits every window and certifies what the hub asks of it, as the host's does for a window.
func newTickServiceOver(t *testing.T, realm hostWindowRealm, authorizer invocation.Authorizer, configure ...func(*scriptedSourceProvider)) *tickService {
	t.Helper()
	ctrl, events, provider, target := sourceTestFixture(t, append([]func(*scriptedSourceProvider){withDefaultRepresentation, withJobType}, configure...)...)
	ctrl.boundary = invocation.NewBoundary(authorizer)
	settings := &historySettings{enabled: true, depth: 2}
	admission := NewGraphHistoryAdmission(nil, realm, ctrl.boundary, settings, nil, logging.NewNop())
	r := &tickService{
		ctx: realm.Context(t.Context()), realm: realm, events: events, opens: provider.opens, nudges: make(chan graphquery.Nudge, 64),
		request: watchOf(target.Target.Route.Connection, "page"), plan: access.Observation{Provider: "p1"},
		clock: &watchClock{now: time.Now()},
	}
	r.request.Changes.Connections[0].Types = []string{target.Target.Type}
	policy := access.New(r, access.WithWindows(realm), access.WithHostWindows(realm))
	hub, upkeep := graphquery.New(graphquery.Config{
		Reader: newHistoryBackend(), Policy: policy, Admit: admission.admitLocation, WholePopulation: admission.wholePopulation,
		Gate: graphQueryGate{settings: settings}, Depth: settings.NeighbourhoodDepth, Report: graphQueryReporter{log: admission.log},
		Clock: r.clock, Nudge: func(_ string, n graphquery.Nudge) { r.nudges <- n }, Ticks: newGraphWatchTicks(ctrl, realm),
	})
	t.Cleanup(upkeep.Close)
	r.service, r.reader, r.upkeep = NewGraphQueryService(admission, hub, policy), readWatcher{c: ctrl, hub: hub}, upkeep
	return r
}

func (r *tickService) open(t *testing.T) scriptedSourceOpen {
	t.Helper()
	synctest.Wait()
	require.NotEmpty(t, r.opens)
	return <-r.opens
}

func (r *tickService) interests() int {
	synctest.Wait()
	sc := r.reader.c.sources
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return len(sc.interests)
}

func (r *tickService) changed() {
	r.upkeep.ReachChanged("p1", "conn-1")
	synctest.Wait()
}

func (r *tickService) readNudge(t *testing.T, watch graphquery.Watch) {
	t.Helper()
	synctest.Wait()
	r.clock.advance(graphquery.WatchInterval)
	synctest.Wait()
	// Joining a warm session can also notify its other readers. Check the
	// intended token, not which reader the host happened to notify first.
	notices := make([]graphquery.Nudge, len(r.nudges))
	for i := range notices {
		notices[i] = <-r.nudges
	}
	require.Contains(t, notices, graphquery.Nudge{Token: watch.Token, Data: true})
	delta, err := r.service.WatchNext(r.ctx, watch.Token, watch.Cursor)
	require.NoError(t, err)
	require.NotNil(t, delta.Reset)
	require.Equal(t, graphquery.ResetLive, delta.Reset.Cause)
}

func tickChange(open scriptedSourceOpen, id string) {
	record := sourceTestRecord(open.request.Target, id, "")
	sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
		Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(record)},
	}}}})
}

func TestGraphWatchTicksNextReprovesWithItsOwnAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		watch, err := r.service.Watch(r.ctx, r.request)
		require.NoError(t, err)
		open := r.open(t)
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		for _, id := range []string{"first", "second"} {
			tickChange(open, id)
			r.readNudge(t, watch)
			require.Equal(t, 1, r.interests())
		}
	})
}

func TestGraphWatchTicksReachRefreshPreservesEligibleStreams(t *testing.T) {
	for _, phase := range []string{"opening", "active", "reconnected"} {
		t.Run(phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newTickService(t)
				watch, err := r.service.Watch(r.ctx, r.request)
				require.NoError(t, err)
				open := r.open(t)
				if phase == "opening" {
					r.changed()
					require.Equal(t, 1, r.interests(), "invalidation alone does not cancel the first snapshot")
				}
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				synctest.Wait()
				if phase == "reconnected" {
					r.offline = true
					r.changed()
					require.Zero(t, r.interests())
					r.offline = false
					r.changed()
					require.Zero(t, r.interests(), "the worker cannot renew the proof")
					r.readNudge(t, watch)
					require.Equal(t, 1, r.interests())
					return
				}
				r.plan.Unobserved = []access.Unobserved{{Type: "another", Reason: access.Pending}}
				r.changed()
				require.Equal(t, 1, r.interests(), "another type's state cannot interrupt this stream")
				tickChange(open, "changed")
				r.readNudge(t, watch)
			})
		})
	}
}

type tickWatchResult struct {
	watch graphquery.Watch
	err   error
}

func (r *tickService) follow(ctx context.Context) <-chan tickWatchResult {
	result := make(chan tickWatchResult, 1)
	go func() {
		watch, err := r.reader.Watch(ctx, *r.request.Changes)
		result <- tickWatchResult{watch: watch, err: err}
	}()
	return result
}

func TestGraphWatchTicksNextFollowDuringReachRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		result := r.follow(r.ctx)
		open := r.open(t)
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		held := <-result
		require.NoError(t, held.err)
		resume := make(chan struct{})
		r.pauseOne = resume
		r.changed()
		require.Nil(t, r.pauseOne)
		answer := make(chan error, 1)
		go func() {
			delta, err := r.reader.Next(r.ctx, held.watch.Token, held.watch.Cursor)
			if err == nil && assert.NotNil(t, delta.Reset) {
				assert.Equal(t, graphquery.ResetLive, delta.Reset.Cause)
			}
			answer <- err
		}()
		synctest.Wait()
		assert.Empty(t, answer, "a suspended entry still covers the read's live population")
		tickChange(open, "during")
		synctest.Wait()
		close(resume)
		synctest.Wait()
		require.NotEmpty(t, answer)
		require.NoError(t, <-answer)
	})
}

func TestGraphWatchTicksSharedFollowWaitsForOneSnapshot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		first := r.follow(r.ctx)
		open := r.open(t)
		second := r.follow(r.ctx)
		ctx, cancel := context.WithCancel(r.ctx)
		defer cancel()
		third := r.follow(ctx)
		synctest.Wait()
		require.Empty(t, second)
		require.Empty(t, third)
		cancel()
		synctest.Wait()
		require.NotEmpty(t, third)
		require.ErrorIs(t, (<-third).err, graphquery.ErrFollowNotCovered)
		require.Equal(t, 1, r.interests())
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		require.NoError(t, (<-first).err)
		require.NoError(t, (<-second).err)
		require.Equal(t, 1, r.interests())
	})
}

func TestGraphWatchTicksSlowSourceDoesNotBlockAnotherPopulation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		r.request.Changes.Connections[0].Types = []string{"native::Job", "native::Pod"}
		page, err := r.service.Watch(r.ctx, r.request)
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, r.opens, 2, "a stuck job listing cannot prevent the pod stream opening")
		pods, jobs := <-r.opens, <-r.opens
		if pods.request.Target.Type == "native::Job" {
			pods, jobs = jobs, pods
		}
		require.Equal(t, "native::Pod", pods.request.Target.Type)
		require.Equal(t, "native::Job", jobs.request.Target.Type)
		sourceSend(pods.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		tickChange(pods, "first")
		r.readNudge(t, page)

		// A follow needs both streams. Losing the wait does not release the
		// page's independent interest or turn an unfinished listing into coverage.
		ctx, cancel := context.WithCancel(r.ctx)
		defer cancel()
		answer := make(chan error, 1)
		go func() {
			_, nextErr := r.reader.Next(ctx, page.Token, page.Cursor)
			answer <- nextErr
		}()
		synctest.Wait()
		require.Empty(t, answer)
		cancel()
		synctest.Wait()
		require.NotEmpty(t, answer)
		require.ErrorIs(t, <-answer, graphquery.ErrFollowNotCovered)
		tickChange(pods, "second")
		r.readNudge(t, page)
	})
}

func TestGraphWatchTicksStaleReadCannotReopenAnOfflineSource(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		page, err := r.service.Watch(r.ctx, r.request)
		require.NoError(t, err)
		open := r.open(t)
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()

		// Hold the read's connected observation until the pump has applied
		// the disconnect, then hold a subsequent refresh to expose any stale open.
		read, refresh := make(chan struct{}), make(chan struct{})
		r.pauseOne = read
		done := make(chan error, 1)
		go func() {
			_, nextErr := r.service.WatchNext(r.ctx, page.Token, page.Cursor)
			done <- nextErr
		}()
		synctest.Wait()
		require.Nil(t, r.pauseOne)
		r.offline = true
		r.changed()
		require.Zero(t, r.interests())
		r.pauseOne = refresh
		close(read)
		synctest.Wait()
		assert.Zero(t, r.interests(), "an older read must not override the applied reach")
		close(refresh)
		synctest.Wait()
		require.NoError(t, <-done)
		require.Zero(t, r.interests())
	})
}

func TestGraphWatchTicksSlowInitialSnapshotIsNotAPumpRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		first := r.follow(r.ctx)
		open := r.open(t)
		r.clock.advance(6 * time.Second)
		synctest.Wait()
		require.Empty(t, first)
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		require.NoError(t, (<-first).err)
	})
}

// Distinct watch keys, each with two deduplicated populations, share the same two list sessions.
// This fills the window's 64 interests without exhausting its separate watch limit.
func (r *tickService) fillLiveWindow(t *testing.T) graphquery.Watch {
	t.Helper()
	var first graphquery.Watch
	for _, types := range [][]string{{"native::Job", "native::Pod"}, {"native::Pod", "native::Job"}} {
		for range 16 {
			request := watchOf("conn-1", "page")
			request.Changes.Connections[0].Types = types
			watch, err := r.service.Watch(r.ctx, request)
			require.NoError(t, err)
			if first.Token == "" {
				first = watch
				for range 2 {
					open := r.open(t)
					sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				}
			}
			synctest.Wait()
			types = append(types, types[0])
		}
	}
	require.Equal(t, 64, r.interests())
	return first
}

func TestGraphWatchTicksSlotReturnReopensCappedPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newTickService(t)
		first := r.fillLiveWindow(t)
		last, err := r.service.Watch(r.ctx, r.request)
		require.NoError(t, err)
		require.Equal(t, 64, r.interests())
		for range len(r.nudges) {
			require.NotEqual(t, last.Token, (<-r.nudges).Token, "the capped page has no interest yet")
		}
		require.NoError(t, r.service.Unwatch(r.ctx, first.Token))
		require.Equal(t, 63, r.interests(), "the waiting page took a returned slot without a reach change")
		r.readNudge(t, last)
	})
}

func TestGraphWatchTicksAChangeOfTheSharedSessionIsToldToTheFollower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t, withDefaultRepresentation)
		window, ctx := windowScope(t, ctrl)
		ticks := newGraphWatchTicks(ctrl, soleHostWindow{principal: window.Principal()})
		changed, ended := make(chan struct{}, 4), make(chan struct{})
		result := beginTick(ctx, ticks, tickPopulation(target), func() { changed <- struct{}{} }, func() { close(ended) })
		open := <-provider.opens
		synctest.Wait()
		require.Empty(t, result, "an opening session is not coverage")
		record := sourceTestRecord(target.Target, "pod", "")
		sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{{Record: resourcev2.CompactSourceRecord(record)}}}})
		sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		first := <-result
		require.NoError(t, first.err)
		defer first.release()
		second, err := ticks.Follow(ctx, window.Principal(), tickPopulation(target), func() {}, func() { t.Error("a released interest ended") })
		require.NoError(t, err)
		defer second()
		synctest.Wait()
		ctrl.sources.mu.Lock()
		assert.Len(t, ctrl.sources.sessions, 1)
		assert.Empty(t, ctrl.sources.views)
		for _, s := range ctrl.sources.sessions {
			assert.Len(t, s.ownerSet(), 1, "one owner for the person's audience")
			for _, owner := range s.ownerSet() {
				assert.Zero(t, owner.visualReaders, "ticks cannot open or refresh linked sources")
				assert.Zero(t, owner.views)
			}
		}
		ctrl.sources.mu.Unlock()
		arm := ctrl.ViewArm()
		opened, err := arm.Open(ctx, resourcesBindingOf(target), viewdata.Reader{
			TargetID: target.TargetID, ExpectedProvider: &target.Target.Provider, ExpectedAuthority: &target.Target.Authority,
		})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, opened.ViewID))
		synctest.Wait()
		require.Empty(t, provider.opens, "the list joins the same canonical resources binding")
		for len(changed) > 0 {
			<-changed
		}
		updated := record
		updated.Body.Map = map[string]resourcev2.Value{"name": {Kind: "string", String: "changed"}}
		sourceSend(open.stream, resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Changes: []resourcev2.SourceChange{{
			Kind: resourcev2.SourceChangeUpsert, Observation: &resourcev2.SourceObservation{Record: resourcev2.CompactSourceRecord(updated)},
		}}}})
		synctest.Wait()
		require.NotEmpty(t, changed)
		first.release()
		first.release()
		second()
		select {
		case <-ended:
			t.Fatal("an explicit release is not a terminal notice")
		default:
		}
		ctrl.sources.mu.Lock()
		assert.Len(t, ctrl.sources.interests, 1, "only the list remains")
		ctrl.sources.mu.Unlock()
	})
}

func TestGraphWatchTicksTerminalFailureAndInvalidationEndCoverage(t *testing.T) {
	for _, reason := range []string{"PROVIDER_ERROR", "FORBIDDEN", "connection", "plugin"} {
		t.Run(reason, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctrl, _, provider, target := sourceTestFixture(t, withDefaultRepresentation)
				ended := make(chan struct{})
				result := beginTick(t.Context(), newGraphWatchTicks(ctrl, nil), tickPopulation(target), func() {}, func() { close(ended) })
				open := <-provider.opens
				sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
				held := <-result
				require.NoError(t, held.err)
				defer held.release()
				switch reason {
				case "connection":
					ctrl.pluginsMu.Lock()
					ctrl.plugins["p1"].sourceEpoch = map[string]uint64{target.Target.Route.Connection: 1}
					ctrl.pluginsMu.Unlock()
					ctrl.sources.invalidate("p1", target.Target.Route.Connection)
				case "plugin":
					registerMockPlugin(ctrl, "p1", provider)
					ctrl.sources.invalidate("p1", "")
				default:
					ctrl.sources.mu.Lock()
					var session *sourceSession
					for _, session = range ctrl.sources.sessions {
						break
					}
					ctrl.sources.mu.Unlock()
					require.NotNil(t, session)
					session.mu.Lock()
					session.statusLocked(sourceStateFailed, resourcev2.NewError(reason, "terminal"))
					session.mu.Unlock()
				}
				synctest.Wait()
				select {
				case <-ended:
				default:
					t.Fatal("terminal session left the watch covered")
				}
				ctrl.sources.mu.Lock()
				assert.Empty(t, ctrl.sources.interests)
				ctrl.sources.mu.Unlock()
			})
		})
	}
}

func TestGraphWatchTicksFullConnectionDoesNotDiscloseAnExistingList(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t, withDefaultRepresentation)
		window, ctx := windowScope(t, ctrl)
		ticks := newGraphWatchTicks(ctrl, soleHostWindow{principal: window.Principal()})
		_, err := ctrl.ViewArm().Open(ctx, resourcesBindingOf(target), viewdata.Reader{
			TargetID: target.TargetID, ExpectedProvider: &target.Target.Provider, ExpectedAuthority: &target.Target.Authority,
		})
		require.NoError(t, err)
		sourceSend((<-provider.opens).stream, sourceBoundary(resourcev2.EnumerationExhausted))
		synctest.Wait()
		// Occupy the remaining places without involving other plugins or opening real streams.
		sc := ctrl.sources
		sc.mu.Lock()
		for i := range maxSourceSessions - 1 {
			sc.sessions[strconv.Itoa(i)] = &sourceSession{pluginID: "p1", target: target.Target}
		}
		sc.mu.Unlock()
		defer func() {
			sc.mu.Lock()
			defer sc.mu.Unlock()
			for i := range maxSourceSessions - 1 {
				delete(sc.sessions, strconv.Itoa(i))
			}
		}()
		_, err = ticks.Follow(ctx, window.Principal(), tickPopulation(target), func() {}, func() {})
		require.Error(t, err, "a full route rejects even an existing session")
	})
}

func TestGraphWatchTicksRefuseSnapshotOnlyBeforeOpening(t *testing.T) {
	ctrl, _, provider, target := sourceTestFixture(t, func(provider *scriptedSourceProvider) {
		provider.setCatalog(func(context.Context, resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			return canonicalTestCatalog("p1", "native::Pod"), nil
		})
		withDefaultRepresentation(provider)
	})
	_, err := newGraphWatchTicks(ctrl, nil).Follow(t.Context(), invocation.NewScope(invocation.KindHost).Principal(), tickPopulation(target), func() {}, func() {})
	require.Error(t, err)
	require.Empty(t, provider.opens)
	ctrl.sources.mu.Lock()
	assert.Empty(t, ctrl.sources.interests)
	ctrl.sources.mu.Unlock()
}

func TestGraphWatchTicksRefuseGuestAndPluginAudiences(t *testing.T) {
	ctrl, _, _, target := sourceTestFixture(t, withDefaultRepresentation)
	ctrl.boundary = invocation.NewBoundary(invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error { return nil }))
	ticks := newGraphWatchTicks(ctrl, soleHostWindow{principal: invocation.NewScope(invocation.KindWindow).Principal()})
	for _, scope := range []*invocation.Scope{
		invocation.NewScope(invocation.KindWindow), invocation.ForPlugin("p1"), invocation.ForAgent("session-1"),
		invocation.ForAutomation(invocation.NewGrantHandle("grant-id-1", "p1", target.Target.Route.Connection)),
	} {
		_, err := ticks.Follow(t.Context(), scope.Principal(), tickPopulation(target), func() {}, func() {})
		require.Error(t, err)
	}
	ctrl.sources.mu.Lock()
	assert.Empty(t, ctrl.sources.interests)
	ctrl.sources.mu.Unlock()
}

func TestGraphWatchTicksAnInterestThatTheCallerEndedWhileItWasBeingTakenIsNotKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t, withDefaultRepresentation)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		result := beginTick(ctx, newGraphWatchTicks(ctrl, nil), tickPopulation(target), func() {}, func() {})
		<-provider.opens
		cancel()
		require.Error(t, (<-result).err)
		ctrl.sources.mu.Lock()
		assert.Empty(t, ctrl.sources.interests, "nothing is left of an interest that its call ended")
		ctrl.sources.mu.Unlock()
	})
}
