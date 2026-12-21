package viewdata

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The slots of a window that every arm shares (Delivery.TakeView): what a view of the read arm takes of them, and each path that gives it back. A slot that is not given back is a window that can
// open fewer views than it may, and one that is given back twice is a window that the delivery fences as retired (a count under zero), so every path is counted exactly.

// slotsHeld is how many of the delivery's view slots the window holds, and -1 once the window was retired.
func (r *readRig) slotsHeld(c caller) int {
	r.t.Helper()
	r.delivery.mu.Lock()
	defer r.delivery.mu.Unlock()
	return r.delivery.slots[c.owner]
}

// viewCount is how many views of the window the arm holds.
func (r *readRig) viewCount(c caller) int {
	r.t.Helper()
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	held := 0
	for _, v := range r.arm.views {
		if v.owner == c.owner {
			held++
		}
	}
	return held
}

// upstreamCount is how many upstreams the arm keeps.
func (r *readRig) upstreamCount() int {
	r.t.Helper()
	r.arm.mu.Lock()
	defer r.arm.mu.Unlock()
	count := 0
	for _, g := range r.arm.groups {
		count += len(g.byWindow)
	}
	return count
}

// bindingOf is a binding of the one action that no other call of bindingOf shares a key with.
func bindingOf(n int) ReadBinding {
	b := inspectBinding(instanceTarget())
	b.Params = textValue(strconv.Itoa(n))
	return b
}

func TestReadViewsShareTheWindowsViewLimitWithEveryOtherArm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		w, other := r.window(), r.window()
		for range MaxWindowViews - 1 {
			require.NoError(t, r.delivery.TakeView(w.owner), "a slot that another arm holds")
		}
		binding := bindingOf(0)
		held := r.open(w, binding)
		require.Equal(t, MaxWindowViews, r.slotsHeld(w))

		for name, ask := range map[string]ReadBinding{"a join": binding, "a binding of its own": bindingOf(1)} {
			_, err := r.arm.Open(w.ctx, ask, Reader{})
			require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err), name)
		}
		require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(r.delivery.TakeView(w.owner)), "the read view holds the last slot that the window has")
		require.Equal(t, MaxWindowViews, r.slotsHeld(w), "a refused open takes nothing")
		require.Equal(t, 1, r.viewCount(w))
		require.Equal(t, 1, r.upstreamCount(), "and leaves no upstream behind")
		synctest.Wait()
		require.Equal(t, 1, r.host.runCount(), "a refused open runs nothing")

		r.open(other, binding)
		require.Equal(t, 1, r.slotsHeld(other), "the slots of another window are its own")

		require.NoError(t, r.arm.Close(w.ctx, held.ViewID))
		require.NoError(t, r.delivery.TakeView(w.owner), "the slot of the view that closed is the window's again, for any arm")
	})
}

func TestReadAnOpenThatIsRefusedHoldsNoSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		w := r.window()
		for i := range MaxReadUpstreamsOwner {
			r.open(w, bindingOf(i))
		}
		require.Equal(t, MaxReadUpstreamsOwner, r.slotsHeld(w))

		_, err := r.arm.Open(w.ctx, bindingOf(MaxReadUpstreamsOwner), Reader{})
		require.Equal(t, codeResourceLimit, resourcev2.ErrorCode(err), "the window's share of one plugin's bindings")
		require.Equal(t, MaxReadUpstreamsOwner, r.slotsHeld(w))

		r.host.invalidFor = w.owner
		_, err = r.arm.Open(w.ctx, bindingOf(0), Reader{})
		require.Equal(t, codeInvalid, resourcev2.ErrorCode(err), "a reader whose request does not qualify")
		require.Equal(t, MaxReadUpstreamsOwner, r.slotsHeld(w))

		contributor := pluginCaller(t, readPlugin)
		_, err = r.arm.Open(contributor.ctx, bindingOf(0), Reader{})
		require.Equal(t, codeForbidden, resourcev2.ErrorCode(err), "a plugin's page")
		require.Zero(t, r.slotsHeld(contributor))
		require.Equal(t, MaxReadUpstreamsOwner, r.viewCount(w))
	})
}

func TestReadTwoOpensThatRaceForTheUpstreamOfOneKeyTakeOneSlotEach(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		w := r.window()
		binding := bindingOf(0)
		r.host.upstreamGate = make(chan struct{})
		told := make(chan Opened, 2)
		for range 2 {
			go func() {
				opened, err := r.arm.Open(w.ctx, binding, Reader{})
				assert.NoError(t, err)
				told <- opened
			}()
		}
		synctest.Wait()
		require.Zero(t, r.slotsHeld(w), "both wait for the host to issue an upstream, and hold nothing")

		close(r.host.upstreamGate)
		synctest.Wait()
		first, second := <-told, <-told
		require.NotEqual(t, first.ViewID, second.ViewID)
		require.Len(t, r.host.upstreams, 2, "both asked the host for an upstream")
		require.Equal(t, 1, r.upstreamCount(), "one of them was registered")
		require.Equal(t, 2, r.slotsHeld(w), "the other joined it: one slot for each view, none for the upstream that was dropped")
		require.Equal(t, 1, r.host.runCount())

		require.NoError(t, r.arm.Close(w.ctx, first.ViewID))
		require.NoError(t, r.arm.Close(w.ctx, first.ViewID))
		require.Equal(t, 1, r.slotsHeld(w), "a view gives its slot back once, however many times it is closed")
		require.NoError(t, r.arm.Close(w.ctx, second.ViewID))
		require.Zero(t, r.slotsHeld(w))
		require.Zero(t, r.upstreamCount())
	})
}

func TestReadFollowJoinerStartsWhenTheFirstOpenerCancelsBeforeSettlement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.catalog = widgetCatalog()
		r.host.setDescriptors(inspectDescriptor(followWidgets(), 250))
		w := r.window()
		binding := bindingOf(0)
		ctx, cancel := context.WithCancel(w.ctx)
		defer cancel()
		ctx, open, err := r.arm.admitOpen(ctx, binding, Reader{})
		require.NoError(t, err)
		defer r.arm.endOpen(open.upstream.key)
		require.NoError(t, r.arm.pinOpen(ctx, &open))
		_, err = r.arm.join(ctx, &open)
		require.ErrorIs(t, err, errNoUpstream)
		issued, err := r.host.Upstream(ctx, open.audience, open.binding.Plugin, open.request)
		require.NoError(t, err)
		candidate := r.arm.newUpstream(issued, ctx, open.upstream, open.binding, open.request, open.plan)
		first, err := r.arm.register(ctx, candidate, &open)
		require.NoError(t, err)
		joined := r.open(w, binding)
		cancel()
		_, err = r.arm.settle(ctx, first)
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(err))
		r.sync(w, joined.ViewID)
		require.Equal(t, []string{kindSnapshot, kindSnapshotEnd}, kindsOf(r.events(w, joined.ViewID)))
		require.Equal(t, 1, r.host.runCount())
		require.Len(t, r.host.follows, 1)
		require.NoError(t, r.host.followOf(0).ctx.Err())
		require.Equal(t, 1, r.slotsHeld(w))
	})
}

func TestReadADeniedReaderGivesBackItsOwnSlotsAndTheOthersKeepTheirs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(&sdkaction.Follows{Self: true}, 250))
		kept, lapsed := r.window(), r.window()
		binding := bindingOf(0)
		r.open(kept, binding)
		r.open(lapsed, binding)
		r.open(lapsed, binding)
		synctest.Wait()
		require.Equal(t, 2, r.slotsHeld(lapsed))

		r.host.refuse(lapsed.owner)
		time.Sleep(time.Second)
		r.host.followOf(0).changed(nil)
		synctest.Wait()
		require.Zero(t, r.slotsHeld(lapsed), "each of its views gave its slot back once")
		require.Zero(t, r.viewCount(lapsed))
		require.Equal(t, 1, r.slotsHeld(kept))
		require.Equal(t, 1, r.viewCount(kept))
		require.Equal(t, 1, r.upstreamCount(), "the upstream stays for the reader that is left")
	})
}

func TestReadRetiringAWindowFencesItAndTheOtherWindowsKeepWhatTheyHold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		w, other := r.window(), r.window()
		shared, own := bindingOf(0), bindingOf(1)
		r.open(w, shared)
		r.open(w, shared)
		r.open(w, own)
		r.open(other, shared)
		synctest.Wait()
		require.Equal(t, 3, r.slotsHeld(w))
		require.Equal(t, 2, r.upstreamCount())

		r.arm.RetireOwner(w.owner)
		synctest.Wait()
		require.Equal(t, -1, r.slotsHeld(w), "the window is fenced: it holds no slot and never gets one")
		require.Zero(t, r.viewCount(w))
		require.Equal(t, 1, r.upstreamCount(), "the upstream that only the window read ended with it")
		require.Equal(t, 1, r.slotsHeld(other))
		require.Equal(t, 1, r.viewCount(other))

		r.arm.RetireOwner(w.owner)
		require.Equal(t, -1, r.slotsHeld(w), "retiring a window twice changes nothing")
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(r.delivery.TakeView(w.owner)))
		asked := len(r.host.upstreams)
		for _, ask := range []ReadBinding{shared, own} {
			_, err := r.arm.Open(w.ctx, ask, Reader{})
			require.Equal(t, codeNotFound, resourcev2.ErrorCode(err), "a window that was retired opens nothing, whether it joins or makes an upstream")
		}
		require.Len(t, r.host.upstreams, asked, "and the host is asked nothing more for it")
		require.Equal(t, -1, r.slotsHeld(w))
		require.Equal(t, 1, r.upstreamCount())
	})
}

func TestReadAnOpenThatWaitsForAnUpstreamWhileItsWindowIsRetiredLeavesNothingBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		w := r.window()
		binding := bindingOf(0)
		r.host.upstreamGate = make(chan struct{})
		result := make(chan error, 1)
		go func() {
			_, err := r.arm.Open(w.ctx, binding, Reader{})
			result <- err
		}()
		synctest.Wait()

		r.arm.RetireOwner(w.owner)
		close(r.host.upstreamGate)
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(<-result))
		synctest.Wait()
		require.Zero(t, r.upstreamCount())
		require.Zero(t, r.viewCount(w))
		require.Zero(t, r.host.runCount(), "nothing ran for a window that was gone")
		require.Equal(t, -1, r.slotsHeld(w))
		_, err := r.arm.Open(w.ctx, binding, Reader{})
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(err), "and it opens nothing later")
	})
}

func TestReadAnOpenWhoseCallEndedWhileItWaitedForAnUpstreamClosesItsViewBeforeItRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		w := r.window()
		binding := bindingOf(0)
		r.host.upstreamGate = make(chan struct{})
		ctx, end := context.WithCancel(w.ctx)
		defer end()
		result := make(chan error, 1)
		go func() {
			_, err := r.arm.Open(ctx, binding, Reader{})
			result <- err
		}()
		synctest.Wait()

		end()
		close(r.host.upstreamGate)
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(<-result))
		synctest.Wait()
		require.Zero(t, r.upstreamCount(), "the upstream was stopped with its only view")
		require.Zero(t, r.viewCount(w))
		require.Zero(t, r.host.runCount(), "and never ran")
		require.Zero(t, r.slotsHeld(w), "the slot that the view took went back with it, and the window is not fenced")

		r.open(w, binding)
		require.Equal(t, 1, r.slotsHeld(w), "the window opens again")
	})
}

func TestReadAJoinerThatWaitsForItsCheckWhileItsWindowIsRetiredIsRefusedASlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		first, joiner := r.window(), r.window()
		binding := bindingOf(0)
		r.open(first, binding)
		synctest.Wait()

		r.host.checkGate = make(chan struct{})
		result := make(chan error, 1)
		go func() {
			_, err := r.arm.Open(joiner.ctx, binding, Reader{})
			result <- err
		}()
		synctest.Wait()

		r.arm.RetireOwner(joiner.owner)
		close(r.host.checkGate)
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(<-result))
		synctest.Wait()
		require.Equal(t, -1, r.slotsHeld(joiner))
		require.Zero(t, r.viewCount(joiner))
		require.Equal(t, 1, r.slotsHeld(first), "the reader of the upstream keeps its slot and its view")
		require.Equal(t, 1, r.viewCount(first))
		require.Equal(t, 1, r.upstreamCount())
		require.Equal(t, 1, r.host.runCount(), "nobody ran the action again")
	})
}

func TestReadAJoinerWhoseCallEndedWhileItWaitedForItsCheckGivesItsSlotBackAndTheUpstreamKeepsItsReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newReadRig(t)
		r.host.setDescriptors(inspectDescriptor(nil, 0))
		first, joiner := r.window(), r.window()
		binding := bindingOf(0)
		r.open(first, binding)
		synctest.Wait()

		r.host.checkGate = make(chan struct{})
		ctx, end := context.WithCancel(joiner.ctx)
		defer end()
		result := make(chan error, 1)
		go func() {
			_, err := r.arm.Open(ctx, binding, Reader{})
			result <- err
		}()
		synctest.Wait()

		end()
		close(r.host.checkGate)
		require.Equal(t, codeNotFound, resourcev2.ErrorCode(<-result))
		synctest.Wait()
		require.Zero(t, r.slotsHeld(joiner), "the window is not fenced: the call that asked ended, and the window stayed")
		require.Zero(t, r.viewCount(joiner))
		require.Equal(t, 1, r.slotsHeld(first))
		require.Equal(t, 1, r.viewCount(first))
		require.Equal(t, 1, r.upstreamCount())
		require.Equal(t, 1, r.host.runCount(), "nobody ran the action again")
	})
}
