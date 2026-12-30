package resource

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A read binding whose action follows a type that the history does not record, over the real pieces: the controller's sources, the hub that follows them (see tickService), the action hub
// and the realm that says which windows are the person's own. Only the plugin is scripted: its catalog, the action it describes and the stream of a source.

const followedPods = "pods"

// podsDescriptor is a connection action that follows the pods of its connection, which nothing records.
func podsDescriptor() sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: followedPods, Scope: sdkaction.ScopeConnection, Effect: sdkaction.EffectRead, MinIntervalMs: sdkaction.MinIntervalFloorMs,
		Follows: &sdkaction.Follows{Types: []string{"native::Pod"}, Where: sdkaction.FollowEverywhere},
	}
}

func podsBinding() viewdata.ReadBinding {
	return viewdata.ReadBinding{
		Plugin: "p1", Action: followedPods,
		Target: viewdata.ActionTarget{Route: resourcev2.AccessRoute{Connection: "conn-1"}, Reference: nil, TypeTarget: nil},
		Params: resourcev2.Value{},
	}
}

// readAuthority is the policy of the host for these tests, as the relay's is for the windows of a person: it admits every caller, which leaves the rules of the arm and of the hub to refuse
// the ones that are not a person's own, certifies the populations that a window follows, and refuses a window either the run of an action or every operation.
type readAuthority struct {
	mu      sync.Mutex
	refused map[string]bool
}

func (a *readAuthority) Authorize(principal invocation.Principal, operation string, _ invocation.Target) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if all, denied := a.refused[principal.Owner()]; denied && (all || operation == actions.RunOperation) {
		return errors.New("the policy of the host refuses this window")
	}
	return nil
}

func (*readAuthority) CoversGraphPopulation(principal invocation.Principal, _ string, _ invocation.Target) bool {
	return principal.Kind() == invocation.KindWindow || principal.Kind() == invocation.KindHost
}

func (a *readAuthority) refuse(owner string, all bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.refused[owner] = all
}

// readFollowRig is a read arm over the hub of the tick service, and the probe that counts the runs of the action. The realm saw the host create two native windows, and has the page of a
// browser: the person's own windows are the first two.
type readFollowRig struct {
	*tickService
	*readAuthority
	t      *testing.T
	probe  *readProbe
	arm    *viewdata.ReadArm
	first  *estatePerfWindow
	second *estatePerfWindow
	page   *graphPageWindow
	// callers are the owners of the windows that the test made calls as, which the test's end retires.
	callers []string
}

// newReadFollowRig must be called in the bubble of the test: the probe's channel is made in it.
func newReadFollowRig(t *testing.T) *readFollowRig {
	t.Helper()
	pages := &graphPages{open: make(map[string]application.Window)}
	var create func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(fn func(application.Window)) { create = fn }), invocation.WithPageSweep(pages.window, time.Hour))
	first, second := &estatePerfWindow{Window: nil, id: 1, closing: nil}, &estatePerfWindow{Window: nil, id: 2, closing: nil}
	create(first)
	create(second)
	page := &graphPageWindow{Window: nil, id: 3, client: "browser"}
	pages.set(page.client, page)
	probe := &readProbe{ran: make(chan struct{}, 64)}
	authority := &readAuthority{mu: sync.Mutex{}, refused: make(map[string]bool)}
	r := newTickServiceOver(t, hostWindowRealm{AuthenticatedWindows: invocation.NewAuthenticatedWindows(realm), window: first}, authority, func(provider *scriptedSourceProvider) {
		provider.GetActionsFunc = advertiseTestActions(podsDescriptor())
		provider.ActionFunc = probe.run
	})
	ctrl := r.reader.c
	arm := ctrl.ReadArm(r.reader.hub)
	rig := &readFollowRig{tickService: r, readAuthority: authority, t: t, probe: probe, arm: arm, first: first, second: second, page: page}
	// The realm tells what the host tells when a window closes: the watches of the hub that the window holds, then the arms that read for it.
	realm.OnScopeRetire(func(_ invocation.WindowIdentity, scope *invocation.Scope) {
		owner := scope.Principal().Owner()
		r.upkeep.RetireOwner(owner)
		ctrl.RetireSourceOwner(owner)
	})
	t.Cleanup(func() {
		for _, owner := range rig.callers {
			arm.RetireOwner(owner)
		}
	})
	return rig
}

// caller is the context of a call of the window that the scope was issued for, and the window's owner.
func (r *readFollowRig) caller(ctx context.Context, scope *invocation.Scope) (context.Context, string) {
	owner := scope.Principal().Owner()
	r.callers = append(r.callers, owner)
	return scope.Context(ctx), owner
}

// native is the context of a call of a native window of the host, as the transport makes it, and the owner of the window.
func (r *readFollowRig) native(window *estatePerfWindow) (context.Context, string) {
	r.t.Helper()
	ctx := invocation.WithNativeWindowID(context.WithValue(r.t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := r.realm.AdmitCaller(ctx)
	require.NoError(r.t, err)
	return r.caller(ctx, scope)
}

// browser is the context of a call of the page of a browser, which the realm authenticates as it does a native window, and the owner of the page.
func (r *readFollowRig) browser() (context.Context, string) {
	r.t.Helper()
	ctx := invocation.WithPage(context.WithValue(r.t.Context(), application.WindowKey, r.page), r.page.client)
	_, scope, err := r.realm.AdmitCaller(ctx)
	require.NoError(r.t, err)
	return r.caller(ctx, scope)
}

// audit is the context of a call of a window that no transport authenticated, as a session of the audit gateway is, and the owner of the window.
func (r *readFollowRig) audit() (context.Context, string) {
	return r.caller(r.t.Context(), invocation.NewScope(invocation.KindWindow))
}

// runs is how many runs of the action have ended, once everything that can has settled.
func (r *readFollowRig) runs() int {
	synctest.Wait()
	return r.probe.count()
}

// changeAndWait changes the source of the pods and lets the change reach the hub's watches and the arm's next run: the hub merges what it hears over its interval, and the arm waits for the
// action's own.
func (r *readFollowRig) changeAndWait(open scriptedSourceOpen, id string) {
	tickChange(open, id)
	synctest.Wait()
	r.clock.advance(graphquery.WatchInterval)
	synctest.Wait()
	time.Sleep(time.Duration(podsDescriptor().MinIntervalMs) * time.Millisecond)
	synctest.Wait()
}

// stateOf is what the window was last told of the view's state.
func (r *readFollowRig) stateOf(view string) viewdata.DataState {
	r.t.Helper()
	synctest.Wait()
	var state *viewdata.DataState
	for _, emitted := range r.events.EventsWithKey(view) {
		if event, ok := emitted.Data[0].(viewdata.Event); ok && event.State != nil {
			state = event.State
		}
	}
	require.NotNil(r.t, state, "the view was told a state")
	return *state
}

// followed opens the binding for the caller, lets the source that its follow opens be synchronized, and answers the source.
func (r *readFollowRig) followed(ctx context.Context) (viewdata.Opened, scriptedSourceOpen) {
	r.t.Helper()
	opened, err := r.arm.Open(ctx, podsBinding(), viewdata.Reader{})
	require.NoError(r.t, err)
	require.Equal(r.t, "snapshotAndUpdates", opened.Mode, "the action follows what it names")
	synctest.Wait()
	require.NotEmpty(r.t, r.opens, "the window's own follow opens the source of the type that nothing records")
	open := r.open(r.t)
	sourceSend(open.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	synctest.Wait()
	return opened, open
}

func TestReadFollowsATypeThatNothingRecordsForAPersonsOwnNativeWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		ctx, _ := r.native(r.first)
		require.Zero(t, r.probe.count())
		opened, open := r.followed(ctx)
		require.Equal(t, 1, r.runs(), "the first run is made once the source is followed")
		require.Equal(t, 1, r.interests(), "the window holds one interest in the source of the pods")

		r.changeAndWait(open, "pod-1")
		require.Equal(t, 2, r.runs(), "a change of the source runs the read again")
		r.changeAndWait(open, "pod-2")
		require.Equal(t, 3, r.runs(), "and again")
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		state := r.stateOf(opened.ViewID)
		assert.Equal(t, viewdata.FreshnessLive, state.Freshness, "the answer is kept current by what the action follows")
		assert.Nil(t, state.Error)
		require.Empty(t, r.nudges, "the watch asks for no nudge: nothing is told to a window")

		require.NoError(t, r.arm.Close(ctx, opened.ViewID))
		require.Zero(t, r.interests(), "the interest ends with the last view of the binding")
	})
}

func TestReadFollowOutlivesOpeningViewInTheSameWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		ctx, _ := r.native(r.first)
		call, cancel := context.WithCancel(ctx)
		defer cancel()
		first, open := r.followed(call)
		cancel()
		second, err := r.arm.Open(ctx, podsBinding(), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Close(ctx, first.ViewID))
		require.Equal(t, 1, r.interests())
		require.Equal(t, 1, r.runs())
		r.changeAndWait(open, "pod-1")
		require.Equal(t, 2, r.runs())
		require.NoError(t, r.arm.Sync(ctx, second.ViewID))
		require.Equal(t, viewdata.FreshnessLive, r.stateOf(second.ViewID).Freshness)
		require.NoError(t, r.arm.Close(ctx, second.ViewID))
		require.Zero(t, r.interests())
	})
}

func TestReadFollowRevocationReleasesTheWatchWithoutRetiringTheWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		ctx, owner := r.native(r.first)
		v, _ := r.followed(ctx)
		require.NoError(t, r.arm.Sync(ctx, v.ViewID))
		require.Equal(t, 1, r.interests())
		r.refuse(owner, true)
		// Hand-off rechecks the owner without asking the hub about a source change.
		r.arm.ResyncOwner(owner)
		synctest.Wait()
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Sync(ctx, v.ViewID)))
		require.Zero(t, r.interests(), "ending the last view must not require permission to read the watch")
	})
}

func TestReadFollowCapacityRetriesWhenTheWindowReturnsALiveSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		ctx, _ := r.native(r.first)
		first := r.fillLiveWindow(t)
		v, err := r.arm.Open(ctx, podsBinding(), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, r.arm.Sync(ctx, v.ViewID))
		state := r.stateOf(v.ViewID)
		require.Equal(t, viewdata.FreshnessStale, state.Freshness)
		require.NotNil(t, state.Error)
		require.Equal(t, "This window is following too many live sources.", state.Error.Message)
		require.Equal(t, 1, r.runs())
		require.NoError(t, r.service.Unwatch(r.ctx, first.Token))
		require.Equal(t, 2, r.runs(), "a slot return, not Refresh, must restart the binding under a watch")
		state = r.stateOf(v.ViewID)
		require.Equal(t, viewdata.FreshnessLive, state.Freshness)
		require.Nil(t, state.Error)
		require.Equal(t, 63, r.interests())
		require.NoError(t, r.arm.Close(ctx, v.ViewID))
		require.Equal(t, 62, r.interests())
	})
}

func TestReadAFollowThatEndedIsTakenAgainByARefreshAsTheSameWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		ctx, _ := r.native(r.first)
		opened, _ := r.followed(ctx)
		require.Equal(t, 1, r.runs())

		// The connection is invalidated, which closes its sources: nothing keeps the answer current any more, and the binding says so.
		ctrl := r.reader.c
		ctrl.pluginsMu.Lock()
		ctrl.plugins["p1"].sourceEpoch = map[string]uint64{"conn-1": 1}
		ctrl.pluginsMu.Unlock()
		ctrl.sources.invalidate("p1", "conn-1")
		synctest.Wait()
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		state := r.stateOf(opened.ViewID)
		assert.Equal(t, viewdata.FreshnessStale, state.Freshness)
		require.NotNil(t, state.Error)
		assert.Equal(t, "Changes to a followed resource type are not being recorded.", state.Error.Message)
		require.Zero(t, r.interests(), "the interest that ended is let go of")

		// A refresh takes the follow again, as the window that opened the binding is still the person's own. The end of the source may also have owed a run of the interval's own, which is made
		// first and serves no refresh for 5 s: the refresh comes after both.
		time.Sleep(2 * viewdata.ReadRefreshInterval)
		before := r.runs()
		require.NoError(t, r.arm.Refresh(ctx, opened.ViewID))
		synctest.Wait()
		reopened := r.open(t)
		sourceSend(reopened.stream, sourceBoundary(resourcev2.EnumerationExhausted))
		require.Equal(t, before+1, r.runs(), "the read is made again once the source is followed")
		require.Equal(t, 1, r.interests())
		require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
		assert.Equal(t, viewdata.FreshnessLive, r.stateOf(opened.ViewID).Freshness)
		r.changeAndWait(reopened, "pod-1")
		require.Equal(t, before+2, r.runs(), "and a change of the source runs it again")
	})
}

func TestReadOfAWindowThatIsNotThePersonsOwnIsNotFollowedAndSaysSo(t *testing.T) {
	for name, caller := range map[string]func(*readFollowRig) (context.Context, string){
		"the page of a browser":          (*readFollowRig).browser,
		"a session of the audit gateway": (*readFollowRig).audit,
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newReadFollowRig(t)
				ctx, _ := caller(r)
				opened, err := r.arm.Open(ctx, podsBinding(), viewdata.Reader{})
				require.NoError(t, err)
				require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
				require.Equal(t, 1, r.runs(), "the read is made once, without waiting for a source that the window may not follow")
				require.Empty(t, r.opens, "the hub opens no source for a window that is not the person's own")
				require.Zero(t, r.interests())

				state := r.stateOf(opened.ViewID)
				assert.Equal(t, viewdata.PhaseReady, state.Phase)
				assert.Equal(t, viewdata.FreshnessStale, state.Freshness, "nothing keeps the answer current")
				require.NotNil(t, state.Error, "and the state says so")
				assert.Equal(t, "UNAVAILABLE", state.Error.Code)
				assert.Equal(t, "Changes to a followed resource type are not being recorded.", state.Error.Message)

				time.Sleep(viewdata.ReadRefreshInterval)
				require.NoError(t, r.arm.Refresh(ctx, opened.ViewID))
				require.Equal(t, 2, r.runs(), "a refresh reads it again")
				require.NoError(t, r.arm.Close(ctx, opened.ViewID))
				require.Zero(t, r.interests())
			})
		})
	}
}

func TestReadAWindowThatClosesLetsGoOfItsWatchAndItsInterestAndNoOtherWindowLosesItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		firstCtx, _ := r.native(r.first)
		secondCtx, _ := r.native(r.second)
		first, open := r.followed(firstCtx)
		second, err := r.arm.Open(secondCtx, podsBinding(), viewdata.Reader{})
		require.NoError(t, err)
		synctest.Wait()
		require.Empty(t, r.opens, "the second window joins the session that the first window's interest reads")
		require.Equal(t, 2, r.runs(), "each window reads the binding through an upstream of its own")
		require.Equal(t, 2, r.interests(), "and holds an interest of its own in one source")

		r.changeAndWait(open, "pod-1")
		require.Equal(t, 4, r.runs(), "a change runs the read of each window")

		r.first.closing(&application.WindowEvent{})
		synctest.Wait()
		require.Equal(t, 1, r.interests(), "the window that closed let go of its interest, and the other kept its own")
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Sync(firstCtx, first.ViewID)), "and of its views")
		r.changeAndWait(open, "pod-2")
		require.Equal(t, 5, r.runs(), "the window that is left is still told when the source changes")
		require.NoError(t, r.arm.Sync(secondCtx, second.ViewID))
		assert.Equal(t, viewdata.FreshnessLive, r.stateOf(second.ViewID).Freshness)

		r.second.closing(&application.WindowEvent{})
		synctest.Wait()
		require.Zero(t, r.interests(), "nothing of the hub is held for a window that is gone")
		require.Equal(t, 5, r.runs())
	})
}

func TestReadAWindowThatTheHostRefusesAtHandOffLosesItsViewsItsWatchAndItsInterest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		firstCtx, firstOwner := r.native(r.first)
		secondCtx, _ := r.native(r.second)
		first, open := r.followed(firstCtx)
		second, err := r.arm.Open(secondCtx, podsBinding(), viewdata.Reader{})
		require.NoError(t, err)
		synctest.Wait()
		require.Equal(t, 2, r.interests())

		r.refuse(firstOwner, false)
		r.changeAndWait(open, "pod-1")
		require.Equal(t, 1, r.interests(), "the refused window's follow ended with its last view")
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(r.arm.Sync(firstCtx, first.ViewID)))
		require.NoError(t, r.arm.Sync(secondCtx, second.ViewID))
		assert.Equal(t, viewdata.FreshnessLive, r.stateOf(second.ViewID).Freshness, "and the other window keeps what it follows")
		require.NoError(t, r.arm.Close(secondCtx, second.ViewID))
		require.Zero(t, r.interests())
	})
}

func TestReadIsNotOpenedForAContributorOrAPluginAudienceAndTakesNothingOfTheHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadFollowRig(t)
		_, window, err := r.realm.AdmitCaller(invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, r.first), r.first.ID()))
		require.NoError(t, err)
		for name, scope := range map[string]*invocation.Scope{
			"the UI of a plugin": invocation.ForPluginUI("p1", window.Principal()),
			"a plugin":           invocation.ForPlugin("p1"),
		} {
			_, err = r.arm.Open(scope.Context(t.Context()), podsBinding(), viewdata.Reader{})
			require.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), name)
		}
		synctest.Wait()
		require.Empty(t, r.opens)
		require.Zero(t, r.interests())
		require.Zero(t, r.probe.count(), "nothing ran")
	})
}
