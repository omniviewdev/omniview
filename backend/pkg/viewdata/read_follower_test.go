package viewdata

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The window that follows (read_source.go, WHO FOLLOWS). The hub asks a window that follows the source of a type whether it is the person's own, so the watch of a followed type is the
// window's own, and an upstream that follows types is one window's. Every other upstream is shared by the audience, as the tests of read_source_test.go say.

// followWidgets is what an action that follows the widgets of its connection declares.
func followWidgets() *sdkaction.Follows {
	return &sdkaction.Follows{Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}
}

// typeFollowOf is the follow of the followed types that was asked as the owner, and nil when none was.
func (h *readHostFake) typeFollowOf(owner string) *fakeFollow {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, f := range h.follows {
		if f.changes != nil && f.owner == owner {
			return f
		}
	}
	return nil
}

// typeFollowStopped says whether the follow of the followed types that was asked as the owner was stopped.
func (h *readHostFake) typeFollowStopped(owner string) bool {
	follow := h.typeFollowOf(owner)
	h.mu.Lock()
	defer h.mu.Unlock()
	return follow != nil && follow.stopped
}

func TestReadTheWatchOfAFollowedTypeIsMadeAsTheWindowThatOpenedTheUpstream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true, Types: []string{"widgets"}, Where: sdkaction.FollowEverywhere}, 250))
		window := r.window()
		r.open(window, inspectBinding(instanceTarget()))
		synctest.Wait()

		require.Len(t, r.host.issued, 1)
		upstream := r.host.issued[0]
		require.NotEqual(t, window.owner, upstream, "the action runs under a principal of the audience's own, and no window's")
		require.Len(t, r.host.follows, 2)
		record, types := r.host.followOf(0), r.host.followOf(1)
		require.NotNil(t, record.record)
		require.NotNil(t, types.changes)
		assert.Equal(t, upstream, record.owner, "the record of the target is followed under the principal of the upstream, which no window ends")
		assert.Equal(t, window.owner, types.owner, "the watch of the types is the window's own: the hub says whether that window may follow a source")
		require.NoError(t, types.ctx.Err())

		r.arm.RetireOwner(window.owner)
		synctest.Wait()
		require.Error(t, types.ctx.Err(), "what the watch was asked under ends with the upstream")
		assert.True(t, r.host.isStopped(0))
		assert.True(t, r.host.isStopped(1))
	})
}

func TestReadAnUpstreamThatFollowsTypesIsOneWindowsAndEachWindowFollowsAsItself(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
		r.host.answer = func(n int) (resourcev2.Value, error) { return textValue("run " + strconv.Itoa(n)), nil }
		a, b := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		a1, a2, b1 := r.open(a, binding), r.open(a, binding), r.open(b, binding)
		synctest.Wait()
		r.sync(a, a1.ViewID)
		r.sync(a, a2.ViewID)
		r.sync(b, b1.ViewID)

		assert.Equal(t, 2, r.upstreamCount(), "each window reads the binding through an upstream of its own, and the two views of a window share theirs")
		assert.Len(t, r.host.upstreams, 2)
		assert.Equal(t, 2, r.host.runCount(), "so the action runs once for each window")
		require.Len(t, r.host.follows, 2)
		require.NotNil(t, r.host.typeFollowOf(a.owner))
		require.NotNil(t, r.host.typeFollowOf(b.owner))
		assert.Equal(t, 2, r.slotsHeld(a))
		assert.Equal(t, 1, r.slotsHeld(b))

		time.Sleep(time.Second)
		r.host.typeFollowOf(a.owner).changed(nil)
		synctest.Wait()
		assert.Equal(t, 3, r.host.runCount(), "what the first window follows runs the read of the first window, and no other")
		for _, view := range []string{a1.ViewID, a2.ViewID} {
			events := r.events(a, view)
			require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, KindChanges}, kindsOf(events))
			assert.Equal(t, "run 3", valueText(t, events[2]))
		}
		assert.Equal(t, []string{kindSnapshot, kindSnapshotEnd}, kindsOf(r.events(b, b1.ViewID)), "the other window is told nothing")

		r.arm.RetireOwner(a.owner)
		synctest.Wait()
		assert.True(t, r.host.typeFollowStopped(a.owner), "a window that was retired lets go of its follow")
		assert.False(t, r.host.typeFollowStopped(b.owner), "and the other window keeps its own")
		assert.Equal(t, 1, r.upstreamCount())
		time.Sleep(time.Second)
		r.host.typeFollowOf(b.owner).changed(nil)
		synctest.Wait()
		events := r.events(b, b1.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, KindChanges}, kindsOf(events))
		assert.Equal(t, "run 4", valueText(t, events[2]))

		require.NoError(t, r.arm.Close(b.ctx, b1.ViewID))
		assert.True(t, r.host.typeFollowStopped(b.owner), "the last reader of a window to leave ends the follow")
		assert.Zero(t, r.upstreamCount())
		assert.Zero(t, r.delivery.Timers())
	})
}

func (r *readRig) requireClosedReset(w caller, id string) {
	r.t.Helper()
	events := r.events(w, id)
	require.Equal(r.t, []string{kindSnapshot, kindSnapshotEnd, KindReset}, kindsOf(events))
	require.Equal(r.t, resetClosed, events[2].Reset.Reason)
	require.Equal(r.t, codeNotFound, resourcev2.ErrorCode(r.arm.Sync(w.ctx, id)))
}

func TestReadFollowModeChangeClosesTheOldViews(t *testing.T) {
	for _, mode := range []struct {
		name     string
		from, to *sdkaction.Follows
		wantRuns int
	}{
		{"SelfToTypes", &sdkaction.Follows{Self: true}, followWidgets(), 2},
		{"TypesToSelf", followWidgets(), &sdkaction.Follows{Self: true}, 1},
	} {
		for _, trigger := range []string{"rediscovery", "new reader"} {
			t.Run(mode.name+"/"+trigger, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := newReadRig(t)
					r.host.catalog = widgetCatalog()
					r.host.setDescriptors(inspectDescriptor(mode.from, 250))
					a, b := r.window(), r.window()
					binding := inspectBinding(instanceTarget())
					first, second := r.open(a, binding), r.open(b, binding)
					r.sync(a, first.ViewID)
					r.sync(b, second.ViewID)
					oldFollows := len(r.host.follows)
					r.host.setDescriptors(inspectDescriptor(mode.to, 250))
					if trigger == "rediscovery" {
						r.host.answer = func(int) (resourcev2.Value, error) {
							return resourcev2.Value{}, resourcev2.NewError(codeResetRequired, "descriptor changed")
						}
						time.Sleep(ReadRefreshInterval)
						require.NoError(t, r.arm.Refresh(a.ctx, first.ViewID))
						synctest.Wait()
						r.host.answer = func(int) (resourcev2.Value, error) { return textValue("reopened"), nil }
						require.Zero(t, r.upstreamCount(), "rediscovery must not repin under the old identity")
					} else {
						r.open(a, binding)
						synctest.Wait()
					}
					r.requireClosedReset(a, first.ViewID)
					r.requireClosedReset(b, second.ViewID)
					for i := range oldFollows {
						require.True(t, r.host.isStopped(i))
					}
					r.open(a, binding)
					r.open(b, binding)
					synctest.Wait()
					require.Equal(t, mode.wantRuns, r.upstreamCount())
					require.Len(t, r.host.follows, oldFollows+mode.wantRuns)
					if len(mode.to.Types) > 0 {
						require.NotNil(t, r.host.typeFollowOf(a.owner))
						require.NotNil(t, r.host.typeFollowOf(b.owner))
					} else {
						require.NotNil(t, r.host.followOf(oldFollows).record)
						require.Same(t, r.upstream(binding, a), r.upstream(binding, b))
					}
				})
			})
		}
	}
}

func TestReadFollowPendingOldOpenCannotResurrectAnObsoleteWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
		a, b := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		first := r.open(a, binding)
		r.sync(a, first.ViewID)
		gate := make(chan struct{})
		r.host.upstreamGate = gate
		result := make(chan error, 1)
		go func() {
			_, err := r.arm.Open(b.ctx, binding, Reader{})
			result <- err
		}()
		synctest.Wait()
		r.host.upstreamGate = nil
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		current := r.open(a, binding)
		close(gate)
		require.NoError(t, <-result)
		r.sync(a, current.ViewID)
		require.Equal(t, 1, r.upstreamCount())
		require.Same(t, r.upstream(binding, a), r.upstream(binding, b))
		require.True(t, r.host.typeFollowStopped(a.owner))
		require.Nil(t, r.host.typeFollowOf(b.owner))
	})
}

func TestReadFollowRefreshCannotWatchAReplacementAuthority(t *testing.T) {
	for _, lost := range []bool{true, false} {
		t.Run("followLost="+strconv.FormatBool(lost), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newReadRig(t)
				r.host.catalog = widgetCatalog()
				r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
				w := r.window()
				v := r.open(w, inspectBinding(instanceTarget()))
				r.sync(w, v.ViewID)
				if lost {
					r.host.followOf(0).changed(graphquery.ErrFollowNotCovered)
					synctest.Wait()
				}
				r.host.authority = "replacement"
				r.host.answer = func(int) (resourcev2.Value, error) {
					return resourcev2.Value{}, resourcev2.NewError(codeResetRequired, "authority changed")
				}
				time.Sleep(ReadRefreshInterval)
				require.NoError(t, r.arm.Refresh(w.ctx, v.ViewID))
				synctest.Wait()
				require.Len(t, r.host.follows, 1, "a stale target must not take the new authority's watch")
				require.True(t, r.host.isStopped(0), "a persistent reset releases any existing watch")
				events := r.events(w, v.ViewID)
				require.Equal(t, codeResetRequired, events[len(events)-1].State.Error.Code)
			})
		})
	}
}

func TestReadFollowPluginLimitChargesRegistrationsUntilLastDetach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
		first := r.window()
		v := r.open(first, bindingOf(0))
		for window := range 4 {
			w := first
			if window > 0 {
				w = r.window()
			}
			for i := range MaxReadUpstreamsOwner {
				if window > 0 || i > 0 {
					r.open(w, bindingOf(i))
				}
			}
		}
		synctest.Wait()
		require.Equal(t, 64, r.upstreamCount())
		join := r.open(first, bindingOf(0))
		other := r.window()
		refuse := func() {
			t.Helper()
			_, err := r.arm.Open(other.ctx, bindingOf(0), Reader{})
			require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err))
			require.Equal(t, "Read binding limit reached.", messageOf(t, err))
			require.Zero(t, r.slotsHeld(other))
		}
		refuse()
		require.NoError(t, r.arm.Close(first.ctx, v.ViewID))
		refuse()
		independent := bindingOf(0)
		independent.Plugin = "another"
		r.open(other, independent)
		require.NoError(t, r.arm.Close(first.ctx, join.ViewID))
		r.open(other, bindingOf(0))
		require.Equal(t, 65, r.upstreamCount())
	})
}

func TestReadAnUpstreamThatFollowsNoTypesIsTheAudiencesAndEveryWindowJoinsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		a, b := r.window(), r.window()
		for name, follows := range map[string]*sdkaction.Follows{"nothing": nil, "its own record": {Self: true}} {
			r.host.setDescriptors(inspectDescriptor(follows, 250))
			binding := inspectBinding(instanceTarget())
			binding.Params = textValue(name)
			first, second := r.open(a, binding), r.open(b, binding)
			synctest.Wait()
			assert.Equal(t, 1, r.upstreamCount(), name)
			assert.NotNil(t, r.upstream(binding, a), name)
			assert.Same(t, r.upstream(binding, a), r.upstream(binding, b), name)
			require.NoError(t, r.arm.Close(a.ctx, first.ViewID))
			require.NoError(t, r.arm.Close(b.ctx, second.ViewID))
			assert.Zero(t, r.upstreamCount(), name)
		}
	})
}

func TestReadASecondViewOfAWindowJoinsItsUpstreamThatFollowsTypesAfterItIsChecked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		desc := inspectDescriptor(followWidgets(), 250)
		r.host.setDescriptors(desc)
		window := r.window()
		binding := inspectBinding(instanceTarget())
		binding.Params = textValue("input")
		first := r.open(window, binding)
		synctest.Wait()
		require.Equal(t, 1, r.host.runCount())

		desc.ParamsSchema = &sdkaction.Schema{}
		r.host.setDescriptors(desc)
		_, err := r.arm.Open(window.ctx, binding, Reader{})
		require.Equal(t, codeInvalid, resourcev2.ErrorCode(err), "a reader whose request no longer qualifies is refused before it joins")
		assert.Equal(t, 1, r.slotsHeld(window), "and takes no slot")
		assert.Equal(t, 1, r.viewCount(window))

		desc.ParamsSchema = nil
		r.host.setDescriptors(desc)
		second := r.open(window, binding)
		synctest.Wait()
		assert.NotEqual(t, first.ViewID, second.ViewID)
		assert.Equal(t, 1, r.upstreamCount(), "the second view joins the upstream of its window")
		assert.Len(t, r.host.upstreams, 1)
		assert.Len(t, r.host.follows, 1, "and follows nothing of its own")
		assert.Equal(t, 1, r.host.runCount())
		assert.Equal(t, 2, r.slotsHeld(window))
	})
}

func TestReadAWindowThatTheHostRefusesIsRetiredWithItsFollowAndNoOtherWindowIsTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
		lapsed, kept := r.window(), r.window()
		binding := inspectBinding(instanceTarget())
		a, b := r.open(lapsed, binding), r.open(kept, binding)
		r.sync(lapsed, a.ViewID)
		r.sync(kept, b.ViewID)

		r.host.refuse(lapsed.owner)
		time.Sleep(time.Second)
		r.host.typeFollowOf(lapsed.owner).changed(nil)
		synctest.Wait()

		events := r.events(lapsed, a.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd, kindStatus, KindReset}, kindsOf(events), "the reader is told that it was denied, and that its view closed")
		assert.Equal(t, PhaseDenied, events[2].State.Phase)
		assert.True(t, r.host.typeFollowStopped(lapsed.owner), "the follow ended with the last view of the window that was refused")
		assert.False(t, r.host.typeFollowStopped(kept.owner))
		assert.Zero(t, r.slotsHeld(lapsed))
		assert.Equal(t, 1, r.upstreamCount())
		assert.Equal(t, []string{kindSnapshot, kindSnapshotEnd}, kindsOf(r.events(kept, b.ViewID)), "the other window is told nothing")
	})
}

func TestReadTheShareOfAWindowCountsABindingThatFollowsTypesAsItCountsAnyOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
		first, other := r.window(), r.window()
		a := r.open(first, bindingOf(0))
		b := r.open(first, bindingOf(0))
		for i := 1; i < MaxReadUpstreamsOwner; i++ {
			r.open(first, bindingOf(i))
		}
		synctest.Wait()
		require.Equal(t, MaxReadUpstreamsOwner, r.upstreamCount(), "two views of one binding are one binding of the window's share")
		require.Equal(t, MaxReadUpstreamsOwner+1, r.slotsHeld(first), "and each takes a slot of its own")

		_, err := r.arm.Open(first.ctx, bindingOf(MaxReadUpstreamsOwner), Reader{})
		require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err), "the window's share of one plugin's bindings is full")
		r.open(other, bindingOf(0))
		r.open(other, bindingOf(MaxReadUpstreamsOwner))
		_, err = r.arm.Open(first.ctx, bindingOf(MaxReadUpstreamsOwner), Reader{})
		require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err), "what another window holds costs this one nothing, and gives it nothing")
		require.Equal(t, MaxReadUpstreamsOwner+2, r.upstreamCount(), "the other window has an upstream of its own for each binding")

		require.NoError(t, r.arm.Close(first.ctx, a.ViewID))
		_, err = r.arm.Open(first.ctx, bindingOf(MaxReadUpstreamsOwner), Reader{})
		require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err), "a binding stays in the share while one of its views is open")
		require.NoError(t, r.arm.Close(first.ctx, b.ViewID))
		r.open(first, bindingOf(MaxReadUpstreamsOwner))
	})
}
