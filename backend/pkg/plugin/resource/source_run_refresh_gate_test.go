package resource

import (
	"context"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What lets an action run refresh a session (source_run_refresh.go) beyond the tests of source_run_refresh_test.go: a run is read once, at its end, and only a run on one instance is
// observed at all.

// A run says what it affected while it runs, and the host's history of runs is told each of those frames: they are not its end. The row the run acted on is read when the run ends, once,
// and no refresh is left owed for a later time.
func TestAnActionRunIsReadOnceAtItsEndWhateverItSaysWhileItRunsAndLeavesNoRefreshOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, actx := rig.window(t)
		rig.open(actx, t)
		synctest.Wait()
		opens, _ := rig.provider.drain()
		require.Len(t, opens, 1)
		snapshot(opens[0], "web-1", "web-2")
		synctest.Wait()

		observer := rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), rig.runStart("p1", "conn-1", "web-2"))
		require.NotNil(t, observer)
		for sequence := range uint32(3) {
			observer.Affected(&sdkaction.AffectedFrame{Sequence: sequence, Resources: nil, Final: false})
		}
		synctest.Wait()
		again, _ := rig.provider.drain()
		require.Empty(t, again, "a run that has not ended has changed nothing that is read again")

		observer.Finish(sdkaction.OutcomeSucceeded)
		synctest.Wait()
		again, _ = rig.provider.drain()
		require.Len(t, again, 1, "the end of the run is one read of the source")
		snapshot(again[0], "web-1")
		synctest.Wait()

		// The least time between two refreshes is long past, and no other run ended: nothing is waiting for it.
		time.Sleep(10 * sourceRunRefreshInterval)
		synctest.Wait()
		again, _ = rig.provider.drain()
		require.Empty(t, again, "no refresh is owed for a run that was read when it ended")
	})
}

// A run on an instance or on a type names the type whose lists it may have changed. A run on a connection or a plugin names none and is not observed, whatever its request carries.
func TestOnlyARunThatNamesATypeIsObservedByTheSourcesThatReadWhatItChanges(t *testing.T) {
	rig := newAudienceRig(t, listOfPodsWithoutUpdates)
	history := rig.ctrl.RefreshAfterRuns()
	instance := rig.runStart("p1", "conn-1", "web-1")
	require.Equal(t, sdkaction.ScopeInstance, instance.Request.Scope())
	require.NotNil(t, history.BindActionRun(t.Context(), instance), "a run on one instance is observed")

	// A type action names a type, and a request that names a row as well is still a request for the type.
	typed := instance
	typed.Request.TypeTarget = &resourcev2.TypeActionTarget{
		Provider: instance.Request.Reference.Address.Provider, Authority: instance.Request.Reference.Address.Authority,
		Type: instance.Request.Reference.Address.Type, Scope: resourcev2.QueryScope{},
	}
	require.Equal(t, sdkaction.ScopeType, typed.Request.Scope())
	require.NotNil(t, history.BindActionRun(t.Context(), typed), "a run on a type is observed")

	connection := instance
	connection.Request.Reference = resourcev2.ResourceReference{}
	require.Equal(t, sdkaction.ScopeConnection, connection.Request.Scope())
	require.Nil(t, history.BindActionRun(t.Context(), connection), "a run on a connection is not observed")

	plugin := connection
	plugin.Request.Route = resourcev2.AccessRoute{}
	require.Equal(t, sdkaction.ScopePlugin, plugin.Request.Scope())
	require.Nil(t, history.BindActionRun(t.Context(), plugin), "a run on a plugin is not observed")
}

// listed opens a list of the rig whose source sends no updates, and answers its first read with the rows.
func (r *audienceRig) listed(ctx context.Context, t *testing.T, ids ...string) viewdata.Opened {
	t.Helper()
	view := r.open(ctx, t)
	synctest.Wait()
	opens, _ := r.provider.drain()
	require.Len(t, opens, 1)
	snapshot(opens[0], ids...)
	synctest.Wait()
	return view
}

// reads is what the plugin was asked to read since it was asked last.
func (r *audienceRig) reads() []scriptedSourceOpen {
	synctest.Wait()
	opens, _ := r.provider.drain()
	return opens
}

// A delete of fifty is read when all of it has ended, and not when the first of them has. A server that is behind still shows rows then: it is read once more, and not a third time.
func TestABatchIsReadTwiceAfterItsEnd(t *testing.T) {
	for _, tc := range []struct {
		name string
		last error
	}{
		{"succeeded", nil},
		{"the reply of the last was lost", resourcev2.NewError("UNAVAILABLE", "The delete reply was lost.")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rig := newAudienceRig(t, listOfPodsWithoutUpdates)
				_, ctx := rig.window(t)
				ids := make([]string, 50)
				for i := range ids {
					ids[i] = "web-" + strconv.Itoa(i)
				}
				view := rig.listed(ctx, t, ids...)
				activity := newTestActionRecorder(t, rig.ctrl)
				rig.ctrl.SetRecorder(actions.NewRecorder(activity, nil, actions.JoinRunHistories(rig.ctrl.RefreshAfterRuns(), noRuns{})))
				rig.ctrl.SetBroker(actions.NewBroker(deleteConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
				rig.provider.GetFunc = func(_ context.Context, request resourcev2.GetRequest) (resourcev2.Record, error) {
					return batchDeleteRecord(request), nil
				}
				release := make(chan struct{})
				rig.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
					if request.Reference.Address.ID == ids[49] {
						<-release
						if tc.last != nil {
							return resourcev2.Record{}, tc.last
						}
					}
					return batchDeleteRecord(resourcev2.GetRequest{Route: request.Route, Reference: request.Reference, Representation: "native"}), nil
				}
				get := admittedGetRequest(t, rig.ctrl, "p1", "conn-1", "native::Pod", ids[0])
				input := actions.DeleteBatchRequest{Route: get.Request.Route, Targets: make([]actions.DeleteBatchTarget, len(ids)), Token: nativeDeleteBatchToken()}
				for i, id := range ids {
					input.Targets[i].Reference = get.Request.Reference
					input.Targets[i].Reference.Address.ID = id
					input.Targets[i].Reference.Incarnation = new("uid-" + id)
				}
				ended := make(chan error, 1)
				go func() {
					_, err := rig.ctrl.RunDeleteBatch(ctx, "p1", input)
					ended <- err
				}()
				require.Empty(t, rig.reads(), "the batch goes on")
				time.Sleep(2 * sourceRunRefreshInterval)
				require.Empty(t, rig.reads(), "however long")
				rig.ctrl.sources.mu.Lock()
				covers := rig.ctrl.sources.views[view.ViewID].session.canCoverWindowLocked(rig.ctrl.sources.views[view.ViewID].owner)
				rig.ctrl.sources.mu.Unlock()
				require.False(t, covers, "no query is answered from rows that the batch has changed")

				close(release)
				again := rig.reads()
				require.NoError(t, <-ended)
				require.Len(t, again, 1, "one read for the fifty")
				snapshot(again[0], "web-7")
				require.Empty(t, rig.reads(), "not at once")
				require.Equal(t, []string{"web-7"}, rig.currentRows(t, view), "the server is behind")
				time.Sleep(sourceRunRefreshInterval)
				again = rig.reads()
				require.Len(t, again, 1, "and one more")
				snapshot(again[0])
				synctest.Wait()
				require.Empty(t, rig.currentRows(t, view))
				time.Sleep(10 * sourceRunRefreshInterval)
				require.Empty(t, rig.reads(), "and none is owed")
			})
		})
	}
}

// batch binds a batch of the rig's history with its members, which have written.
func (r *audienceRig) batch(t *testing.T, ids ...string) (actions.RunObserver, []actions.RunObserver) {
	t.Helper()
	history, ok := r.ctrl.RefreshAfterRuns().(sourceRunHistory)
	require.True(t, ok)
	batch := history.BindActionBatch(t.Context(), "batch")
	members := make([]actions.RunObserver, len(ids))
	for i, id := range ids {
		start := r.runStart("p1", "conn-1", id)
		start.ParentID = "batch"
		members[i] = history.BindActionRun(t.Context(), start)
	}
	return batch, members
}

// A single change that ends while a batch goes on is read, and the batch still has its two reads when it ends. A person's refresh that replaces the first of them does not take the second away.
func TestABatchKeepsItsReadsBesideOtherReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1", "web-2", "web-3")
		one := func(why string) {
			t.Helper()
			again := rig.reads()
			require.Len(t, again, 1, why)
			snapshot(again[0], "web-1")
			synctest.Wait()
		}
		batch, members := rig.batch(t, "web-1", "web-2")
		for _, member := range members {
			member.Finish(sdkaction.OutcomeSucceeded)
		}
		rig.runEnds(t, "p1", "conn-1", "web-3", sdkaction.OutcomeSucceeded)
		one("the single change")
		time.Sleep(sourceRunRefreshInterval)
		batch.Finish(sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1, "the end of the batch")
		require.NoError(t, rig.ctrl.refreshView(ctx, "p1", view.ViewID))
		one("the person's refresh")
		time.Sleep(sourceRunRefreshInterval)
		one("the second of the batch")
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// A batch that wrote one object is a single change.
func TestABatchThatWroteOneObjectIsReadOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1")
		batch, members := rig.batch(t, "web-1")
		members[0].Finish(sdkaction.OutcomeSucceeded)
		batch.Finish(sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0])
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// However long a read takes, it is let finish. One that hangs is failed by the SDK, and the change that waited for it is read then.
func TestAReadThatHangsIsFollowedByTheOneThatIsOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1", "web-2", "web-3")
		for _, takes := range []time.Duration{10 * time.Second, time.Minute, 4 * time.Minute} {
			rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
			slow := rig.reads()
			require.Len(t, slow, 1)
			time.Sleep(takes / 2)
			rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
			time.Sleep(takes / 2)
			require.Empty(t, rig.reads())
			require.False(t, streamClosed(slow[0]), "%s", takes)
			snapshot(slow[0], "web-3")
			again := rig.reads()
			require.Len(t, again, 1)
			require.Equal(t, []string{"web-3"}, rig.currentRows(t, view))
			snapshot(again[0], "web-1", "web-2", "web-3")
			time.Sleep(10 * time.Minute)
			require.Empty(t, rig.reads(), "nothing is left of the wait")
		}

		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		hung := rig.reads()
		require.Len(t, hung, 1)
		time.Sleep(time.Minute)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		time.Sleep(4 * time.Minute)
		require.Empty(t, rig.reads())
		// What the SDK's stream answers when a snapshot has made no progress for five minutes.
		rig.sessionOf(view).receiveError(hung[0].request.Generation, resourcev2.NewError("TIMEOUT", "source session timed out"))
		again := rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0], "web-3")
		synctest.Wait()
		require.Equal(t, []string{"web-3"}, rig.currentRows(t, view))
		time.Sleep(10 * time.Minute)
		require.Empty(t, rig.reads())
	})
}

// A second try that fails while another change waits does not hold that change back: it is read after the least time between two.
func TestAReadThatFailsTwiceDoesNotHoldTheNextChangeBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1", "web-2")
		fail := func(open scriptedSourceOpen) {
			sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "PROVIDER_ERROR", Message: "no"}})
			synctest.Wait()
		}
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1)
		fail(again[0])
		time.Sleep(sourceRunRefreshInterval)
		again = rig.reads()
		require.Len(t, again, 1, "the second try")
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		require.Empty(t, rig.reads())
		fail(again[0])
		time.Sleep(sourceRunRefreshInterval)
		require.Len(t, rig.reads(), 1, "the other change")
	})
}

// The connection's binding is renewed between the two reads after a batch. The read of the new binding began too early to be the second.
func TestTheSecondReadOfABatchSurvivesANewBinding(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1", "web-2")
		batch, members := rig.batch(t, "web-1", "web-2")
		for _, member := range members {
			member.Finish(sdkaction.OutcomeSucceeded)
		}
		batch.Finish(sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0], "web-1", "web-2")
		synctest.Wait()

		time.Sleep(time.Second)
		c := rig.ctrl
		c.pluginsMu.Lock()
		generation := c.plugins["p1"]
		if generation.sourceEpoch == nil {
			generation.sourceEpoch = make(map[string]uint64)
		}
		generation.sourceEpoch["conn-1"]++
		epoch := generation.sourceEpoch["conn-1"]
		c.pluginsMu.Unlock()
		c.sources.recoverBinding("p1", "conn-1", generation, epoch)
		again = rig.reads()
		require.Len(t, again, 1, "the new binding is read")
		snapshot(again[0], "web-2")
		time.Sleep(4*time.Second + time.Second)
		again = rig.reads()
		require.Len(t, again, 1, "and the second read of the batch is made")
		snapshot(again[0])
		synctest.Wait()
		require.Empty(t, rig.currentRows(t, view))
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// A person refreshed the list after the change that waits: that read is the one that was owed.
func TestAPersonsRefreshIsTheReadThatIsOwed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1", "web-2")
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0], "web-2")
		time.Sleep(time.Second)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		require.Empty(t, rig.reads())
		time.Sleep(time.Second)
		require.NoError(t, rig.ctrl.refreshView(ctx, "p1", view.ViewID))
		again = rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0])
		synctest.Wait()
		require.Empty(t, rig.currentRows(t, view))
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// The least time between two reads is that of the reads that changes make: a refresh that a person made a moment ago holds no change back.
func TestAChangeIsReadAtOnceAfterAPersonsRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1")
		require.NoError(t, rig.ctrl.refreshView(ctx, "p1", view.ViewID))
		again := rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0], "web-1")
		time.Sleep(300 * time.Millisecond)
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		again = rig.reads()
		require.Len(t, again, 1, "at once")
		snapshot(again[0])
		synctest.Wait()
		require.Empty(t, rig.currentRows(t, view))
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// The read of a change failed, and a person's refresh succeeded before it was tried again: nothing is owed any more.
func TestAPersonsRefreshSettlesAReadThatFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1")
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1)
		sourceSend(again[0].stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "PROVIDER_ERROR", Message: "no"}})
		require.Empty(t, rig.reads())
		time.Sleep(time.Second)
		require.NoError(t, rig.ctrl.refreshView(ctx, "p1", view.ViewID))
		again = rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0])
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// noRuns is a history that observes nothing.
type noRuns struct{}

func (noRuns) BindActionRun(context.Context, actions.RunStart) actions.RunObserver { return nil }

// A stop, an end that nobody saw and a failure say nothing of what the run had done by then.
func TestARunIsReadHoweverItEnds(t *testing.T) {
	for _, outcome := range []sdkaction.Outcome{sdkaction.OutcomeCancelled, sdkaction.OutcomeUnknown, sdkaction.OutcomeFailed} {
		synctest.Test(t, func(t *testing.T) {
			rig := newAudienceRig(t, listOfPodsWithoutUpdates)
			_, ctx := rig.window(t)
			view := rig.listed(ctx, t, "web-1")
			rig.runEnds(t, "p1", "conn-1", "web-1", outcome)
			again := rig.reads()
			require.Len(t, again, 1, "%s", outcome)
			snapshot(again[0])
			synctest.Wait()
			require.Empty(t, rig.currentRows(t, view), "%s", outcome)
		})
	}
}

// The first read of a list began before the delete and still has the row. It runs to its end, and the list is read once more.
func TestARunThatEndsWhileTheListIsFirstReadHasItReadOnceMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.open(ctx, t)
		first := rig.reads()
		require.Len(t, first, 1)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		rig.runEnds(t, "p1", "conn-1", "web-3", sdkaction.OutcomeSucceeded)
		require.Empty(t, rig.reads())
		require.False(t, streamClosed(first[0]), "the read that runs is not interrupted")
		snapshot(first[0], "web-1", "web-2")
		again := rig.reads()
		require.Equal(t, []string{"web-1", "web-2"}, rig.currentRows(t, view), "its rows are shown until the next has read")
		require.Len(t, again, 1)
		snapshot(again[0], "web-1")
		synctest.Wait()
		require.Equal(t, []string{"web-1"}, rig.currentRows(t, view))
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads(), "and none is owed")
	})
}

// A read for a run that other ends overtake is followed by one more, after the least time between two, and not by a third.
func TestAReadThatIsOvertakenIsMadeOnceMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1", "web-2", "web-3")
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		overtaken := rig.reads()
		require.Len(t, overtaken, 1)
		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		rig.runEnds(t, "p1", "conn-1", "web-3", sdkaction.OutcomeSucceeded)
		snapshot(overtaken[0], "web-2", "web-3")
		require.Empty(t, rig.reads(), "not at once")
		time.Sleep(sourceRunRefreshInterval)
		again := rig.reads()
		require.Len(t, again, 1)
		snapshot(again[0])
		synctest.Wait()
		require.Empty(t, rig.currentRows(t, view))
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// A source that answers slower than its objects are written still answers, and what is written last is read.
func TestASlowReadIsNotInterruptedBySteadyWrites(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.open(ctx, t)
		const step, slow = 2 * time.Second, 10 * time.Second
		var running *scriptedSourceOpen
		var began, wrote time.Time
		begun, finished := 0, 0
		tick := func(write bool) {
			for _, open := range rig.reads() {
				require.Nil(t, running, "one read at a time")
				if finished > 0 {
					require.GreaterOrEqual(t, time.Since(began), sourceRunRefreshInterval)
				}
				running, began = &open, time.Now()
				begun++
			}
			if running != nil && time.Since(began) >= slow {
				snapshot(*running, "web-1")
				running = nil
				finished++
				synctest.Wait()
			}
			if write {
				rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
				wrote = time.Now()
			}
			time.Sleep(step)
		}
		for i := range 60 {
			tick(i%2 == 0)
		}
		require.GreaterOrEqual(t, finished, 9, "%d begun", begun)
		require.Equal(t, []string{"web-1"}, rig.currentRows(t, view))
		for range 20 {
			tick(false)
		}
		require.Nil(t, running)
		require.Equal(t, begun, finished)
		require.False(t, began.Before(wrote), "the last read began after the last write")
	})
}

// The read for a run that fails is made once more, after the least time between two, and not a third time.
func TestAReadForARunThatFailsIsMadeOnceMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1")
		fail := func(open scriptedSourceOpen) {
			sourceSend(open.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "PROVIDER_ERROR", Message: "no"}})
		}
		rig.runEnds(t, "p1", "conn-1", "web-1", sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1)
		fail(again[0])
		require.Empty(t, rig.reads(), "not at once")
		time.Sleep(sourceRunRefreshInterval)
		again = rig.reads()
		require.Len(t, again, 1)
		fail(again[0])
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// A write in another authority or scope is of no object that the list can hold.
func TestARunIsNotReadByAListThatCannotHoldItsObject(t *testing.T) {
	list := resourcev2.ReadTarget{Authority: "here", Type: "native::Pod", Scope: resourcev2.QueryScope{oneOfScope("team", "blue")}}
	in := func(authority, team string) sourceWrite {
		return sourceWrite{typ: "native::Pod", authority: authority, scope: []resourcev2.ScopeEntry{{Dimension: "team", Value: team}}}
	}
	require.True(t, in("here", "blue").mayBeIn(list))
	require.True(t, in("", "blue").mayBeIn(list), "an authority that is not known excludes nothing")
	require.False(t, in("there", "blue").mayBeIn(list))
	require.False(t, in("here", "red").mayBeIn(list))
	require.True(t, sourceWrite{typ: "native::Pod"}.mayBeIn(list), "an action of the type")
	require.False(t, sourceWrite{typ: "native::Node"}.mayBeIn(list))
}

// An object that a run made is in no list yet: a list of its type is read for it. A run on another type is none of that list.
func TestARunIsReadByTheListsOfItsType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		view := rig.listed(ctx, t, "web-1")

		start := rig.runStart("p1", "conn-1", "web-1")
		start.Request.Reference.Address.Type = "native::Node"
		rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), start).Finish(sdkaction.OutcomeSucceeded)
		require.Empty(t, rig.reads())

		rig.runEnds(t, "p1", "conn-1", "web-2", sdkaction.OutcomeSucceeded)
		again := rig.reads()
		require.Len(t, again, 1, "an object that the list did not hold")
		snapshot(again[0], "web-1", "web-2")
		synctest.Wait()
		require.Equal(t, []string{"web-1", "web-2"}, rig.currentRows(t, view))

		time.Sleep(sourceRunRefreshInterval)
		start = rig.runStart("p1", "conn-1", "")
		address := start.Request.Reference.Address
		start.Request.Reference = resourcev2.ResourceReference{}
		start.Request.TypeTarget = &resourcev2.TypeActionTarget{Provider: address.Provider, Authority: address.Authority, Type: address.Type, Scope: resourcev2.QueryScope{}}
		observer := rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), start)
		require.NotNil(t, observer)
		observer.Finish(sdkaction.OutcomeSucceeded)
		require.Len(t, rig.reads(), 1, "an action of the type, as a create is")
	})
}

// A run of a plugin on a connection that another lends it changes the lists of the lender.
func TestARunOnALentConnectionIsReadByTheListsOfItsOwner(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1")
		start := rig.runStart("borrower", "conn-1", "web-1")
		start.ConnectionOwner = "p1"
		rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), start).Finish(sdkaction.OutcomeSucceeded)
		require.Len(t, rig.reads(), 1)
	})
}

// An update that no run records, as a borrower's is, is read as well.
func TestAnUpdateWithoutARunIsReadByTheListsOfItsType(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1")
		rig.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
			address := request.Reference.Address
			return canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID), nil
		}
		get := admittedGetRequest(t, rig.ctrl, "p1", "conn-1", "native::Pod", "web-1")
		_, err := rig.ctrl.Mutate(ctx, "p1", resourcev2.MutationRequest{
			Route: get.Request.Route, Reference: get.Request.Reference, Operation: mutationUpdate, Input: resourcev2.Value{Kind: "map"},
		})
		require.NoError(t, err)
		require.Len(t, rig.reads(), 1)
	})
}

// A dry run writes nothing, and costs no read.
func TestADryRunIsNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := listOfPodsWithoutUpdates(ctx, request)
			for i := range catalog.Types[0].Capabilities {
				if capability := &catalog.Types[0].Capabilities[i]; capability.Operation == resourcev2.OperationMutationUpdate {
					capability.DryRun = true
				}
			}
			return catalog, err
		})
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1")
		asked := 0
		rig.provider.MutateFunc = func(_ context.Context, request resourcev2.MutationRequest) (resourcev2.Record, error) {
			require.True(t, request.DryRun)
			asked++
			address := request.Reference.Address
			return canonicalTestRecord(address.Provider, address.Authority, address.Type, address.ID), nil
		}
		get := admittedGetRequest(t, rig.ctrl, "p1", "conn-1", "native::Pod", "web-1")
		_, err := rig.ctrl.Mutate(ctx, "p1", resourcev2.MutationRequest{
			Route: get.Request.Route, Reference: get.Request.Reference, Operation: mutationUpdate, Input: resourcev2.Value{Kind: "map"}, DryRun: true,
		})
		require.NoError(t, err)
		require.Equal(t, 1, asked)
		require.Empty(t, rig.reads())
	})
}

// A run whose connection was stopped ends with nothing to read. The list that is opened when it is back reads for itself.
func TestARunThatEndsAfterADisconnectReadsNothingAndLeavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newAudienceRig(t, listOfPodsWithoutUpdates)
		_, ctx := rig.window(t)
		rig.listed(ctx, t, "web-1")
		running := rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), rig.runStart("p1", "conn-1", "web-1"))
		_, err := rig.ctrl.StopConnection(testInvocationContext(), "p1", "conn-1")
		require.NoError(t, err)
		running.Finish(sdkaction.OutcomeUnknown)
		require.Empty(t, rig.reads())
		rig.target = admittedReadTarget(t, rig.ctrl, "p1", "conn-1", "native::Pod")
		rig.request.TargetID, rig.request.Target = rig.target.TargetID, rig.target.Target
		view := rig.listed(ctx, t, "web-2")
		require.Equal(t, []string{"web-2"}, rig.currentRows(t, view))
		time.Sleep(10 * sourceRunRefreshInterval)
		require.Empty(t, rig.reads())
	})
}

// A list of two connections has a session of each: only the one that was written to is read.
func TestARunIsReadByItsMemberOfAListOfTwoConnections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := newUnionRig(t, "a", "b")
		rig.provider.setCatalog(listOfPodsWithoutUpdates)
		_, window := rig.window(t)
		list, synced := rig.list(window, t, of("a", "b")), map[string]bool{}
		require.Equal(t, []string{"a", "b"}, rig.streamed())
		require.Equal(t, resourcev2.SourceModeSnapshot, rig.streams["a"].request.Mode)
		snapshot(rig.streams["a"], "api", "web")
		snapshot(rig.streams["b"], "web")
		require.Equal(t, "a:ready[api,web]2 b:ready[web]1", rig.says(window, t, list, synced))

		start := rig.runStart("p1", "a", "web")
		start.Request.Reference.Address.Authority = rig.streams["a"].request.Target.Authority
		rig.ctrl.RefreshAfterRuns().BindActionRun(t.Context(), start).Finish(sdkaction.OutcomeSucceeded)
		require.Equal(t, []string{"a"}, rig.streamed())
		snapshot(rig.streams["a"], "api")
		unionSettle()
		require.Equal(t, []string{"api"}, rig.currentRows(t, *rig.members(t, list)[0].View))
		require.Equal(t, []string{"web"}, rig.currentRows(t, *rig.members(t, list)[1].View))
	})
}
