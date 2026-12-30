package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// plannedController is the service's controller with the planned run alone, as the resource controller makes it.
type plannedController struct {
	wailsController
	rig *plannedRig
}

func (c plannedController) PlannedForm(ctx context.Context, consumer string, input resourcev2.ActionRequest) (resourcev2.Value, error) {
	return c.rig.hub.PlannedForm(ctx, consumer, input, c.rig.store.prepare)
}

func (c plannedController) RunPlanned(ctx context.Context, consumer string, input resourcev2.ActionRequest) (PlannedOutcome, error) {
	return c.rig.hub.RunPlanned(ctx, consumer, input, c.rig.store.prepare)
}

type served struct {
	result RunResult
	err    error
}

type stopRig struct {
	*plannedRig
	service *Service
}

// hostWindows are two windows that the realm saw the host make: the only ones that plan.
func hostWindows(t *testing.T) *testWindows {
	t.Helper()
	w := &testWindows{t: t, windows: invocation.AuthenticatedWindows{WindowRealm: nil},
		scopes: map[uint]*invocation.Scope{}, contexts: map[uint]context.Context{}, opened: map[uint]*commandTestWindow{}}
	w.windows = invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(register func(application.Window)) {
		for _, id := range []uint{1, 2} {
			w.opened[id] = &commandTestWindow{Window: nil, id: id, closing: nil, mu: sync.Mutex{}, events: nil}
			register(w.opened[id])
		}
	})))
	for id, window := range w.opened {
		ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), id)
		_, scope, err := w.windows.AdmitCaller(ctx)
		require.NoError(t, err)
		w.contexts[id], w.scopes[id] = scope.Context(ctx), scope
	}
	return w
}

func newStopRig(t *testing.T, ids ...string) *stopRig {
	t.Helper()
	r := newPlannedRig(t, sdkaction.SelectMany, ids...)
	r.windows = hostWindows(t)
	return &stopRig{plannedRig: r, service: NewService(plannedController{wailsController: nil, rig: r}, r.windows.windows, nil, nil)}
}

// call presses on ids from the window of ctx, as the window's binding does, under the token it stops the press by.
func (r *stopRig) call(ctx context.Context, t *testing.T, token string, ids ...string) <-chan served {
	t.Helper()
	chosen := make([]resourcev2.ResourceReference, len(ids))
	for i, id := range ids {
		chosen[i] = r.store.reference(id)
	}
	encoded, err := json.Marshal(map[string]any{
		"route": resourcev2.AccessRoute{Connection: borrowedRoute1}, "action": "drain", "input": new(r.request("drain", borrowedRoute1).Input), "chosen": chosen,
		"expectedDescriptor": r.descriptor(t, "drain"), "token": token,
	})
	require.NoError(t, err)
	done := make(chan served, 1)
	go func() {
		result, failed := r.service.Run(ctx, borrowConsumer, lanePlan, string(encoded))
		done <- served{result, failed}
	}()
	return done
}

func (r *stopRig) stop(t *testing.T, window uint, token string) {
	t.Helper()
	_, err := r.service.Run(r.windows.caller(window), borrowConsumer, lanePlanStop, `{"token":"`+token+`"}`)
	require.NoError(t, err)
}

func (r *stopRig) answered(t *testing.T, done <-chan served) served {
	t.Helper()
	select {
	case end := <-done:
		return end
	case asked := <-r.person.asked:
		t.Fatalf("the person was asked after the stop: %+v", asked.Planned)
	case <-time.After(10 * time.Second):
		t.Fatal("the stopped press was not answered")
	}
	return served{}
}

// quiet is a stopped press that wrote nothing: a success that says nothing.
func (r *stopRig) quiet(t *testing.T, done <-chan served) {
	t.Helper()
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Empty(t, end.result.Sent)
	require.Empty(t, end.result.Message)
	require.Empty(t, r.store.writes())
}

// reached waits for a step of a press that has not ended.
func reached[T any](t *testing.T, step <-chan T, done <-chan served) T {
	t.Helper()
	select {
	case got := <-step:
		return got
	case end := <-done:
		t.Fatalf("the press ended early: %+v %v", end.result, end.err)
	case <-time.After(10 * time.Second):
		t.Fatal("the press did not come to the step")
	}
	var none T
	return none
}

// holdPlan has the plan of call wait until the run of it ends, and says that it is waiting.
func (r *stopRig) holdPlan(call int) <-chan struct{} {
	held := make(chan struct{})
	r.planner.slow = func(ctx context.Context, at int) error {
		if at != call {
			return nil
		}
		close(held)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return errors.New("the planner was not stopped")
		}
	}
	return held
}

func TestAStopBeforeTheYesWritesNothingAndIsNoFailure(t *testing.T) {
	t.Run("while it is planned", func(t *testing.T) {
		r, token := newStopRig(t, "a"), uuid.NewString()
		held := r.holdPlan(1)
		done := r.call(r.windows.caller(1), t, token, "a")
		reached(t, held, done)
		r.stop(t, 1, token)
		r.quiet(t, done)
	})
	t.Run("while the person is asked", func(t *testing.T) {
		r, token := newStopRig(t, "a"), uuid.NewString()
		done := r.call(r.windows.caller(1), t, token, "a")
		reached(t, r.person.asked, done)
		r.stop(t, 1, token)
		r.quiet(t, done)
	})
}

// The stop is a call of its own and may overtake the press.
func TestAStopThatCameBeforeItsPressStopsIt(t *testing.T) {
	r, token := newStopRig(t, "a"), uuid.NewString()
	r.stop(t, 1, token)
	r.quiet(t, r.call(r.windows.caller(1), t, token, "a"))
	require.Zero(t, r.planner.calls())
}

func TestAStopAfterTheYesAndBeforeTheFirstWriteSendsNothing(t *testing.T) {
	r, token := newStopRig(t, "a"), uuid.NewString()
	held := r.holdPlan(2)
	done := r.call(r.windows.caller(1), t, token, "a")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	reached(t, held, done)
	r.stop(t, 1, token)
	r.quiet(t, done)
}

func TestAStopWhileWritingSendsNoMoreAndSaysWhatWasWritten(t *testing.T) {
	r, token := newStopRig(t, "a", "b", "c"), uuid.NewString()
	// Twice, as two presses of Cancel would.
	r.store.sending = func(string) {
		r.stop(t, 1, token)
		r.stop(t, 1, token)
	}
	done := r.call(r.windows.caller(1), t, token, "a", "b", "c")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Equal(t, []string{"Node a: spec.unschedulable: false -> true"}, end.result.Sent)
}

// A run that its person stopped says how far it got, and not that it failed.
func TestTheRecordOfARunThePersonStoppedWhileWritingSaysCancelled(t *testing.T) {
	r, token := newStopRig(t, "a", "b", "c"), uuid.NewString()
	records := newRecorderTestService(t)
	r.hub.SetRecorder(NewRecorder(records, nil, nil))
	r.store.sending = func(string) { r.stop(t, 1, token) }
	done := r.call(r.windows.caller(1), t, token, "a", "b", "c")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	require.NoError(t, r.answered(t, done).err)
	var parents []hostactivity.Record
	for _, record := range records.Snapshot().Records {
		if record.Task != nil && record.ParentID == "" {
			parents = append(parents, record)
		}
	}
	require.Len(t, parents, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), parents[0].Task.State)
	require.Equal(t, "1 succeeded, 2 skipped.", parents[0].Presentation.Message)
}

// An end that takes the lent connection would leave the write that is being sent with nobody who hears how it went, and what comes after it not sent.
func TestAnEndAsksAboutAPlanThatIsBeingWritten(t *testing.T) {
	for name, scope := range map[string]EndScope{
		"of the app": {}, "of the lent connection": {PluginID: borrowOwner, ConnectionID: borrowedRoute1},
		"of the owner": {PluginID: borrowOwner}, "of the plugin that plans": {PluginID: borrowConsumer},
	} {
		for _, ends := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, answered %t", name, ends), func(t *testing.T) {
				r, window := newStopRig(t, "a", "b", "c"), newEndWindow()
				endings := NewEndings(r.hub, window)
				ending := Ending{Scope: scope, Verb: "Disconnect", Do: "disconnect"}
				require.Empty(t, endings.Running(scope))
				var ended <-chan endResult
				r.store.sending = func(string) {
					if ended != nil {
						return
					}
					ended = prepareEnd(t, endings, ending, nil)
					question := receiveConsentTest(t, window.shown)
					assert.Len(t, question.Operations, 1)
					window.answer <- ends
					if ends {
						// The end waits for what is being written, which is not cut.
						assert.True(t, receiveConsentTest(t, window.shown).Stopping)
						assert.Empty(t, ended)
					}
				}
				done := r.call(r.windows.caller(1), t, uuid.NewString(), "a", "b", "c")
				reached(t, r.person.asked, done)
				r.person.answer <- true
				end := r.answered(t, done)
				require.NoError(t, end.err)
				require.NotNil(t, ended)
				result := receiveConsentTest(t, ended)
				if !ends {
					require.Error(t, result.err)
					require.Len(t, r.store.writes(), 3)
					require.Empty(t, endings.Running(scope))
					return
				}
				require.NoError(t, result.err)
				defer result.release()
				require.Equal(t, []string{"Node a: spec.unschedulable: false -> true"}, end.result.Sent)
				require.Len(t, r.store.writes(), 1)
			})
		}
	}
}

func TestAPlanIsNotWrittenOnceAnEndHoldsItsConnection(t *testing.T) {
	r := newStopRig(t, "a")
	done := r.call(r.windows.caller(1), t, uuid.NewString(), "a")
	reached(t, r.person.asked, done)
	release := r.hub.runs.unhold(r.hub.runs.holdScope(EndScope{PluginID: borrowOwner, ConnectionID: borrowedRoute1}))
	defer release()
	r.person.answer <- true
	end := r.answered(t, done)
	require.Equal(t, apperror.CodeEnding, apperror.ForResource(end.err, "").Code)
	require.Empty(t, r.store.writes())
}

// The window that pressed is told that the person is asked, and then of each write as it begins.
func TestTheWindowThatPressedIsToldHowFarTheWritesAre(t *testing.T) {
	r, token := newStopRig(t, "a", "b", "c"), uuid.NewString()
	done := r.call(r.windows.caller(1), t, token, "a", "b", "c")
	reached(t, r.person.asked, done)
	require.Equal(t, []any{PlanProgress{Token: token, Writing: 0, Of: 0}}, r.windows.opened[1].said())
	r.person.answer <- true
	require.NoError(t, r.answered(t, done).err)
	want := []any{PlanProgress{Token: token, Writing: 0, Of: 0}}
	for i := range 3 {
		want = append(want, PlanProgress{Token: token, Writing: i + 1, Of: 3})
	}
	require.Equal(t, want, r.windows.opened[1].said())
	require.Empty(t, r.windows.opened[2].said())
}

// A field that the plugin refuses reaches the window by its place, for the form that asked for it.
func TestAFieldThatThePlannerRefusesReachesTheForm(t *testing.T) {
	r, token := newStopRig(t, "a"), uuid.NewString()
	r.planner.answer = func(int, resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		return resourcev2.ActionPlan{}, &resourcev2.ResourceOperationError{
			Code: "INVALID_REQUEST", Title: "Refused", Message: "A limit cannot be read.", Fields: map[string]string{"/cpu": "Write a number."},
		}
	}
	end := r.answered(t, r.call(r.windows.caller(1), t, token, "a"))
	var problem *apperror.AppError
	require.ErrorAs(t, end.err, &problem)
	require.Equal(t, map[string]string{"/cpu": "Write a number."}, problem.Fields)
	require.Empty(t, r.store.writes())
}

func TestAStopSaysAWriteWhoseAnswerWasLostAsNotKnown(t *testing.T) {
	r, token := newStopRig(t, "a", "b"), uuid.NewString()
	r.store.fail["a"] = errors.New("connection reset by peer")
	r.store.sending = func(string) { r.stop(t, 1, token) }
	done := r.call(r.windows.caller(1), t, token, "a", "b")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Equal(t, []string{"Node a: not known whether it was written."}, end.result.Sent)
}

func TestAStopSaysARefusedWriteAsNotWritten(t *testing.T) {
	r, token := newStopRig(t, "a", "b"), uuid.NewString()
	r.store.fail["a"] = resourcev2.NewError("PERMISSION_DENIED", "no")
	r.store.sending = func(string) { r.stop(t, 1, token) }
	done := r.call(r.windows.caller(1), t, token, "a", "b")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Equal(t, []string{"Node a: not written."}, end.result.Sent)
}

// The yes of the first round keeps the run when the window goes: the stop still ends what is planned and asked after it.
func TestAStopEndsTheQuestionAboutWhatIsLeft(t *testing.T) {
	r, token := newStopRig(t, "a", "late"), uuid.NewString()
	honest := r.planner.answer
	r.planner.answer = func(call int, in resourcev2.ActionRequest) (resourcev2.ActionPlan, error) {
		if len(r.store.writes()) != 0 {
			in.Chosen = append(in.Chosen[:1:1], r.store.reference("late"))
		}
		return honest(call, in)
	}
	done := r.call(r.windows.caller(1), t, token, "a")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	select {
	case second := <-r.person.asked:
		require.Equal(t, "late", second.Planned.Targets[0].ID)
	case <-time.After(10 * time.Second):
		t.Fatal("what is left was not asked about")
	}
	r.stop(t, 1, token)
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Len(t, end.result.Sent, 1)
}

func TestAStopEndsThePlanningAfterAConflict(t *testing.T) {
	r, token := newStopRig(t, "a"), uuid.NewString()
	r.store.fail["a"] = resourcev2.NewError("CONFLICT", "moved")
	// The third plan is the one made after the owner's conflict.
	held := r.holdPlan(3)
	done := r.call(r.windows.caller(1), t, token, "a")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	reached(t, held, done)
	r.stop(t, 1, token)
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Equal(t, []string{"Node a: not written."}, end.result.Sent)
}

func TestOnlyTheWindowThatPressedStopsItsPress(t *testing.T) {
	r, token := newStopRig(t, "a"), uuid.NewString()
	done := r.call(r.windows.caller(1), t, token, "a")
	reached(t, r.person.asked, done)
	r.stop(t, 2, token)
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Len(t, r.store.writes(), 1)
}

// A plan is its plugin's to make again as it is written, on the connection of another: it does not go on without the person.
func TestAWindowThatClosesWhileItWritesSendsNoMore(t *testing.T) {
	r, token := newStopRig(t, "a", "b"), uuid.NewString()
	activity := newRecorderTestService(t)
	r.hub.SetRecorder(NewRecorder(activity, nil, nil))
	call, leave := context.WithCancel(r.windows.caller(1))
	r.store.sending = func(string) {
		r.windows.closeWindow(1)
		leave()
	}
	done := r.call(call, t, token, "a", "b")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	<-done
	require.Len(t, r.store.writes(), 1)
	records := activity.Snapshot().Records
	parent := records[slices.IndexFunc(records, func(record hostactivity.Record) bool { return record.ParentID == "" })]
	require.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State)
	require.Equal(t, "1 succeeded, 1 skipped. The window that asked was closed or reloaded, so the rest were not written.", parent.Presentation.Message)
}

func TestAStopIsRefusedForWhatIsNoToken(t *testing.T) {
	r := newStopRig(t, "a")
	for _, token := range []string{"", "1", "{" + uuid.NewString() + "}"} {
		_, err := r.service.Run(r.windows.caller(1), borrowConsumer, lanePlanStop, `{"token":"`+token+`"}`)
		require.Error(t, err, token)
		done := r.call(r.windows.caller(1), t, token, "a")
		require.Error(t, r.answered(t, done).err, token)
	}
}

// muted is a recorder whose store takes no text of a finished write, as where the history is full or cannot be saved.
type muted struct{ Recorder }

type mutedRecording struct{ Recording }

func (r mutedRecording) Current() sdkactivity.Record {
	record := r.Recording.Current()
	record.Presentation.Details = ""
	return record
}

func (m muted) beginBatch(ctx context.Context, plugin, title string, requests []resourcev2.ActionRequest, cancel func() error) (Recording, []Recording, error) {
	batches, ok := m.Recorder.(batchRecorder)
	if !ok {
		return nil, nil, missingRecorder()
	}
	parent, children, err := batches.beginBatch(ctx, plugin, title, requests, cancel)
	for i := range children {
		children[i] = mutedRecording{children[i]}
	}
	return parent, children, err
}

func TestAWriteThatWasMadeIsSaidThoughItsRecordKeptNoText(t *testing.T) {
	r, token := newStopRig(t, "a", "b"), uuid.NewString()
	r.hub.SetRecorder(muted{NewRecorder(newRecorderTestService(t), nil, nil)})
	r.store.sending = func(string) { r.stop(t, 1, token) }
	done := r.call(r.windows.caller(1), t, token, "a", "b")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	end := r.answered(t, done)
	require.NoError(t, end.err)
	require.Len(t, r.store.writes(), 1)
	require.Equal(t, []string{"Node a: spec.unschedulable: false -> true"}, end.result.Sent)
}

// A window whose stops meet no press fills no more than its own places.
func TestStopsWithoutAPressDoNotKeepAnotherWindowFromPlanning(t *testing.T) {
	r := newStopRig(t, "a")
	last := ""
	for range maxPlanStops + 1 {
		last = uuid.NewString()
		r.stop(t, 1, last)
	}
	r.quiet(t, r.call(r.windows.caller(1), t, last, "a"))
	done := r.call(r.windows.caller(2), t, uuid.NewString(), "a")
	reached(t, r.person.asked, done)
	r.person.answer <- true
	require.NoError(t, (<-done).err)
	require.Len(t, r.store.writes(), 1)
}
