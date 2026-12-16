package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A window holds at most viewdata.MaxWindowViews views, of every arm together (the delivery's slots). A detail that reads its list is a view like any other: it takes one slot when it is
// published, and gives it back once, whichever way it ends. The test fills the window with views of the schema arm, the one arm that reads no session, so that each slot that a source view
// takes or gives back shows as the next open being refused or admitted.
func TestACoveredDetailHoldsOneSlotOfTheWindowsSharedViewCapAndGivesItBackOnEveryPath(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		owner, ctx := rig.window(t)
		deny := restrictTapReader(rig, owner, "a")
		arm, schemas := rig.ctrl.ViewArm(), rig.ctrl.SchemaArm()
		schema := schemaViewBinding(rig.target.Target.Type, "")
		var fillers []viewdata.Opened
		fill := func() {
			t.Helper()
			view, err := schemas.Open(ctx, schema, viewdata.Reader{})
			require.NoError(t, err)
			fillers = append(fillers, view)
		}
		giveBackOneFiller := func() {
			t.Helper()
			require.NoError(t, schemas.Close(ctx, fillers[0].ViewID))
			fillers = fillers[1:]
		}
		// The list that the rig opens has no binding, so it is the session of a view that asks for the same list: a refused open joins it and asks the plugin nothing.
		listOpen := func() error {
			_, err := rig.ctrl.openView(ctx, "p1", rig.request)
			return err
		}
		detailOpen := func() error {
			_, err := arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
			return err
		}
		// full says that the window holds as many views as it may: the next open of a schema, and of the others that the step names, is refused for the cap.
		full := func(step string, others ...func() error) {
			t.Helper()
			_, err := schemas.Open(ctx, schema, viewdata.Reader{})
			require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(err), step)
			for _, open := range others {
				require.Equal(t, "RESOURCE_LIMIT", resourcev2.ErrorCode(open()), step)
			}
		}

		list, _, detail := openedBeside(ctx, t, rig, "a", "", "a")
		require.Empty(t, rig.provider.opens, "the detail reads the list: the plugin opened no stream for it")
		for range viewdata.MaxWindowViews - 2 {
			fill()
		}
		full("a list, the detail that reads it and the schema views are the window's 256", listOpen, detailOpen)

		// The detail closes: one slot, and no more.
		require.NoError(t, arm.Close(ctx, detail.ViewID))
		synctest.Wait()
		require.False(t, rig.hasView(detail))
		fill()
		full("the closed detail gave back one slot", listOpen, detailOpen)

		// The detail opens again, beside the list: it takes the slot of a view that closed, and the plugin is asked nothing.
		giveBackOneFiller()
		var err error
		detail, err = arm.Open(ctx, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.NoError(t, err)
		require.NoError(t, arm.Sync(ctx, detail.ViewID))
		synctest.Wait()
		require.Empty(t, rig.provider.opens, "the list covers the detail again")
		full("the detail took one slot", listOpen, detailOpen)

		// The list closes while the detail reads it: the list gives back its slot, and the detail keeps its own while it opens the stream that it hands over to.
		require.NoError(t, arm.Close(ctx, list.ViewID))
		synctest.Wait()
		require.False(t, rig.hasView(list))
		require.True(t, rig.hasView(detail))
		own := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
		snapshot(own, "a")
		synctest.Wait()
		fill()
		full("the list gave back one slot and the detail kept its own", detailOpen)

		// The host stops admitting the detail's reader for the object, and the reader is retired alone with its view: that gives back one slot, and the others stand.
		deny.Store(true)
		upserted(own, coverageObservation(own.request.Target, "a", "", "2"))
		synctest.Wait()
		require.False(t, rig.hasView(detail), "a reader that the host refuses is retired with its view")
		deny.Store(false)
		fill()
		full("the retired reader's view gave back one slot", detailOpen)
		require.Len(t, fillers, viewdata.MaxWindowViews, "every slot of the window is a schema view now")

		// A window that is retired takes no slot, and the limit is the window's own.
		_, other := rig.window(t)
		rig.ctrl.RetireSourceOwner(owner.Principal().Owner())
		_, err = schemas.Open(ctx, schema, viewdata.Reader{})
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "a retired window cannot open a view")
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(detailOpen()))
		require.Empty(t, rig.ctrl.sources.viewsOf(owner.Principal().Owner()))
		_, err = arm.Open(other, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.NoError(t, err, "another window is not refused for the slots of the retired one")
	})
}

// A window that is retired while its detail reads its list takes no further slot for either, and the list that it leaves is read by the windows that remain.
func TestRetiringAWindowThatHoldsACoveredDetailFencesItAndLeavesTheListToTheOtherWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, nil)
		leaving, gone := rig.window(t)
		_, staying := rig.window(t)
		list, upstream, detail := openedBeside(gone, t, rig, "a", "", "a", "b")
		other := rig.open(staying, t)
		synctest.Wait()
		require.Same(t, rig.sessionOf(list), rig.sessionOf(other), "the windows of one audience read one list")

		rig.ctrl.RetireSourceOwner(leaving.Principal().Owner())
		synctest.Wait()
		require.False(t, rig.hasView(list))
		require.False(t, rig.hasView(detail))
		require.Empty(t, rig.ctrl.sources.viewsOf(leaving.Principal().Owner()))
		arm := rig.ctrl.ViewArm()
		_, err := arm.Open(gone, objectBindingOf(rig.target, "a", ""), viewdata.Reader{})
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err), "a retired window opens no detail, covered or not")
		_, err = arm.Open(gone, resourcesBindingOf(rig.target), viewdata.Reader{})
		require.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))

		upserted(upstream, coverageObservation(upstream.request.Target, "b", "", "2"))
		synctest.Wait()
		require.Equal(t, []string{"a", "b"}, rig.rows(t, other), "the window that stays reads the list on")
		require.Empty(t, rig.provider.opens, "and the plugin is asked nothing: the retired window's detail is gone with its window")
	})
}
