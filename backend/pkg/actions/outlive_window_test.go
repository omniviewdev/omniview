package actions

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// A question dies with the window that asked it, and the record of what it was about says so.
func TestAQuestionAboutABatchDiesWithItsWindow(t *testing.T) {
	f, windows := newBulkTestFixture(t, 3, false, nil), newTestWindows(t)
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		windows.closeWindow(1)
		<-ctx.Done()
		return false, ctx.Err()
	})))
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		t.Error("nobody said yes")
		return resourcev2.Value{Kind: "null"}, nil
	}
	result := receiveConsentTest(t, f.start(windows.caller(1)))
	require.Error(t, result.err)
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.record.Task.State)
	require.Equal(t, "3 skipped. "+windowClosed, result.record.Presentation.Message)
}

// Between the yes and the first write everything is checked again, which goes on without the window.
func TestABatchThatWasSaidYesToOutlivesItsWindowBeforeItsFirstWrite(t *testing.T) {
	gate := &admissionGate{object: "deployment-1", held: make(chan struct{}), through: make(chan struct{})}
	f, windows := newBulkTestFixture(t, 3, false, gate), newTestWindows(t)
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		gate.armed.Store(true)
		return true, nil
	})))
	var wrote atomic.Int32
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		wrote.Add(1)
		return resourcev2.Value{Kind: "null"}, nil
	}
	started := f.start(windows.caller(1))
	receiveConsentTest(t, gate.held)
	windows.closeWindow(1)
	close(gate.through)
	result := receiveConsentTest(t, started)
	require.NoError(t, result.err)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), f.terminal(t, result.record).Task.State)
	require.EqualValues(t, 3, wrote.Load())
}

// Any window of the host stops a batch whose own window is gone.
func TestAnotherWindowStopsABatchWhoseWindowClosed(t *testing.T) {
	first, second := &commandTestWindow{id: 1}, &commandTestWindow{id: 2}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
		add(first)
		add(second)
	}))
	windows := invocation.NewAuthenticatedWindows(realm)
	call := func(window *commandTestWindow) context.Context {
		return windows.Context(invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, application.Window(window)), window.ID()))
	}
	f := newBulkTestFixture(t, 3, false, nil)
	f.approve()
	records, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil, hostactivity.WithHostWindows(realm))
	require.NoError(t, err)
	f.hub.SetRecorder(NewRecorder(records, nil, nil))
	t.Cleanup(func() { require.NoError(t, records.Shutdown()) })
	writing, reply := make(chan struct{}, 3), make(chan struct{})
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		writing <- struct{}{}
		<-reply
		return resourcev2.Value{Kind: "null"}, nil
	}
	batch := receiveConsentTest(t, f.start(call(first))).record
	receiveConsentTest(t, writing)
	first.closing(nil)
	front := hostactivity.FrontendService{Service: records, Realm: windows, Stops: f.hub.Stops()}
	asked, err := front.AskStop(call(second), batch.ID)
	require.NoError(t, err)
	_, err = front.StopRun(call(second), batch.ID, asked.ID)
	require.NoError(t, err)
	close(reply)
	require.Eventually(t, func() bool {
		all := records.Snapshot().Records
		at := slices.IndexFunc(all, func(record hostactivity.Record) bool { return record.ID == batch.ID })
		return all[at].Task.State == string(sdkaction.OutcomeCancelled)
	}, 10*time.Second, time.Millisecond)
	require.Empty(t, writing)
}

// What outlives the window is what was confirmed: the batch's action on the batch's objects, and reads of its connection.
func TestAYesCoversItsBatchAndNothingElse(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	requests := f.input.Requests
	group := invocation.Target{
		Provider: pipelineGuardPlugin, Connection: requests[0].Route.Connection, ResourceType: requests[0].Reference.Address.Type, Action: requests[0].Action,
	}
	covers := coversBatch(group, requests)
	of := func(change func(*invocation.Target)) invocation.Target {
		target := TargetOfRequest(pipelineGuardPlugin, requests[1]).Invocation(requests[1].Action)
		change(&target)
		return target
	}
	require.True(t, covers("resource.Action", of(func(*invocation.Target) {})))
	require.True(t, covers("resource.Get", of(func(target *invocation.Target) { target.Object = "another" })))
	for name, change := range map[string]func(*invocation.Target){
		"another object":     func(target *invocation.Target) { target.Object = "another" },
		"another scope":      func(target *invocation.Target) { target.Scope["resource-scope"] = "[]" },
		"another type":       func(target *invocation.Target) { target.ResourceType = "secrets" },
		"another action":     func(target *invocation.Target) { target.Action = "delete" },
		"another connection": func(target *invocation.Target) { target.Connection = "another" },
		"another plugin":     func(target *invocation.Target) { target.Provider = "another" },
	} {
		require.False(t, covers("resource.Action", of(change)), name)
	}
	require.False(t, covers("resource.Action", of(func(target *invocation.Target) { target.Object = "" })), "no object")
	for _, operation := range []string{"resource.Mutate", "resource.Mutate.Else", "exec.CreateSession", "resource.StopConnection", "resource.RemoveConnection"} {
		require.False(t, covers(operation, of(func(*invocation.Target) {})), operation)
	}
	require.False(t, covers("resource.Get", of(func(target *invocation.Target) { target.Connection = "another" })))
}

// inDialog is a call that brings the yes of the window's own dialog to the question of digest.
func inDialog(ctx context.Context, digest string) context.Context {
	return context.WithValue(context.WithValue(withApproval(ctx), questionSlotKey{}, new(questionSlot)), approvedDigestKey{}, digest)
}

// A yes of the window's own dialog comes with the call, before anything is read. The window may close from then on.
func TestAYesOfTheDialogOutlivesItsWindowFromTheFirstCheck(t *testing.T) {
	for _, current := range []bool{true, false} {
		t.Run(fmt.Sprintf("to what is asked now %t", current), func(t *testing.T) {
			gate := &admissionGate{object: "deployment-1", held: make(chan struct{}), through: make(chan struct{})}
			f, windows := newBulkTestFixture(t, 3, false, gate), newTestWindows(t)
			gate.armed.Store(true)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				t.Error("nobody is there to be asked")
				return false, nil
			})))
			var wrote atomic.Int32
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				wrote.Add(1)
				return resourcev2.Value{Kind: "null"}, nil
			}
			digest, err := sdkaction.DescriptorDigest(*f.input.Requests[0].ExpectedDescriptor)
			require.NoError(t, err)
			if !current {
				digest = "another"
			}
			call, leave := context.WithCancel(windows.caller(1))
			call, done := FollowCaller(call)
			defer done()
			started := f.start(inDialog(call, digest))
			receiveConsentTest(t, gate.held)
			windows.closeWindow(1)
			leave()
			close(gate.through)
			result := receiveConsentTest(t, started)
			if !current {
				require.ErrorIs(t, result.err, errAsked)
				require.Zero(t, wrote.Load())
				require.Contains(t, batchMessages(f), "3 skipped. "+notAskedAgain, "nobody is left to read the answer")
				return
			}
			require.NoError(t, result.err)
			require.Equal(t, string(sdkaction.OutcomeSucceeded), f.terminal(t, result.record).Task.State)
			require.EqualValues(t, 3, wrote.Load())
		})
	}
}

// countSends passes each delete through its gate, as the controller does, and counts it.
func countSends(sent *atomic.Int32) func(context.Context, resourcev2.MutationRequest, DeleteDispatchGate) (resourcev2.ResourceReference, error) {
	host := diagnosticHost{boundary: invocation.NewBoundary(nil)}
	return func(ctx context.Context, request resourcev2.MutationRequest, gate DeleteDispatchGate) (resourcev2.ResourceReference, error) {
		target := referenceInvocation(pipelineGuardPlugin, request.Route, request.Reference)
		target.Action = request.Operation
		child, err := host.Admit(ctx, "resource.Mutate", target)
		if err == nil {
			err = gate(child, func() error { return invocation.Recheck(child) })
		}
		if err == nil {
			sent.Add(1)
		}
		return request.Reference, err
	}
}

// A delete's yes holds the same way, while its objects are read for it and while it is committed.
func TestADeleteSaidYesToOutlivesItsWindowBeforeItIsSent(t *testing.T) {
	for _, dialog := range []bool{true, false} {
		t.Run(fmt.Sprintf("in the dialog %t", dialog), func(t *testing.T) {
			f, windows := newBulkTestFixture(t, 2, false, nil), newTestWindows(t)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				require.False(t, dialog, "it was said yes to")
				return true, nil
			})))
			input := DeleteBatchRequest{Route: f.input.Requests[0].Route, Targets: nil, Token: wailsTestDeleteToken()}
			for _, request := range f.input.Requests {
				input.Targets = append(input.Targets, DeleteBatchTarget{Reference: request.Reference})
			}
			shows := []*DeleteEvidence{new(DeleteEvidence), new(DeleteEvidence)}
			ctx := windows.caller(1)
			if dialog {
				ctx = context.WithValue(inDialog(ctx, "digest"), shownEvidenceKey{}, shows)
			}
			var sent atomic.Int32
			result, err := f.hub.RunNativeDeleteBatch(ctx, pipelineGuardPlugin, input, func(ctx context.Context, _ []resourcev2.MutationRequest) (NativeDeletePlan, error) {
				if dialog {
					windows.closeWindow(1)
				}
				return NativeDeletePlan{
					Context: ctx, Lifetime: t.Context(), Generation: "generation", Digest: "digest", Revision: 1, Evidence: shows, Release: func() {},
					TypeName: func(typ string) string { return typ },
					Recheck: func(ctx context.Context, place int) (DeleteRecheck, error) {
						if !dialog && place == 0 {
							windows.closeWindow(1)
						}
						return recheckUnchanged(ctx, place)
					},
					Dispatch: countSends(&sent),
				}, nil
			})
			require.NoError(t, err)
			require.EqualValues(t, 2, sent.Load())
			require.Equal(t, string(sdkaction.OutcomeSucceeded), result.Record.Task.State)
		})
	}
}

// Once the yes is taken up the window ends nothing, so what ends the batch later is not its close.
func TestAWindowIsNotSaidToEndWhatAStopEnded(t *testing.T) {
	gate := &admissionGate{object: "deployment-1", held: make(chan struct{}), through: make(chan struct{})}
	f, windows := newBulkTestFixture(t, 3, false, gate), newTestWindows(t)
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		gate.armed.Store(true)
		return true, nil
	})))
	started := f.start(windows.caller(1))
	receiveConsentTest(t, gate.held)
	windows.closeWindow(1)
	go f.hub.StopConsent() // It waits for the batch.
	receiveConsentTest(t, f.hub.consentLifetime.Done())
	close(gate.through)
	result := receiveConsentTest(t, started)
	require.Error(t, result.err)
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.record.Task.State)
	require.Equal(t, "3 skipped.", result.record.Presentation.Message)
}

// batchMessages is what the records of the fixture say.
func batchMessages(f bulkTestFixture) []string {
	var said []string
	for _, record := range f.activity.Snapshot().Records {
		said = append(said, record.Presentation.Message)
	}
	return said
}

// What refuses a batch after its window closed is said in Activity: the call has nobody left to tell.
func TestARefusalAfterTheWindowClosedIsRecorded(t *testing.T) {
	var windows *testWindows
	var closed atomic.Bool
	f := newBulkTestFixture(t, 3, false, invocation.AuthorizeFunc(func(_ invocation.Principal, _ string, target invocation.Target) error {
		if target.Object == "deployment-1" && closed.CompareAndSwap(false, true) {
			windows.closeWindow(1)
		}
		if closed.Load() {
			return resourcev2.NewError("FORBIDDEN", "The permission was taken away.")
		}
		return nil
	}))
	windows = newTestWindows(t)
	digest, err := sdkaction.DescriptorDigest(*f.input.Requests[0].ExpectedDescriptor)
	require.NoError(t, err)
	result := receiveConsentTest(t, f.start(inDialog(windows.caller(1), digest)))
	require.Error(t, result.err)
	records := f.activity.Snapshot().Records
	require.Len(t, records, 4)
	states := map[string]int{}
	for _, record := range records {
		states[record.Task.State]++
	}
	require.Equal(t, 1, states[string(sdkaction.OutcomeDenied)], "%v", batchMessages(f))
}

// A yes that a rail does not take is asked in a window of the host, and that question ends with the call as every question does.
func TestAQuestionAskedApartAfterAYesEndsWithItsCall(t *testing.T) {
	f, windows := newBulkTestFixture(t, 3, false, nil), newTestWindows(t)
	open := make(chan struct{})
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
		close(open)
		<-ctx.Done()
		return false, ctx.Err()
	})))
	call, leave := context.WithCancel(windows.caller(1))
	run, done := FollowCaller(call)
	defer done()
	principal, _ := invocation.PrincipalOf(call)
	for range pageBurstLimit {
		f.hub.bursts.count(principal, f.hub.registry.now())
	}
	digest, err := sdkaction.DescriptorDigest(*f.input.Requests[0].ExpectedDescriptor)
	require.NoError(t, err)
	started := f.start(inDialog(run, digest))
	receiveConsentTest(t, open)
	leave()
	result := receiveConsentTest(t, started)
	require.Error(t, result.err)
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.record.Task.State)
}

func TestADeleteRefusedWithNobodyToTellIsRecorded(t *testing.T) {
	for _, reload := range []bool{false, true} {
		t.Run(fmt.Sprintf("a reload %t", reload), func(t *testing.T) { testADeleteRefusedWithNobodyToTell(t, reload) })
	}
}

func testADeleteRefusedWithNobodyToTell(t *testing.T, reload bool) {
	t.Helper()
	f, windows := newBulkTestFixture(t, 2, false, nil), newTestWindows(t)
	input := DeleteBatchRequest{Route: f.input.Requests[0].Route, Targets: nil, Token: wailsTestDeleteToken()}
	for _, request := range f.input.Requests {
		input.Targets = append(input.Targets, DeleteBatchTarget{Reference: request.Reference})
	}
	call, leave := context.WithCancel(windows.caller(1))
	call, done := FollowCaller(call)
	defer done()
	ctx := context.WithValue(inDialog(call, "digest"), shownEvidenceKey{}, []*DeleteEvidence{new(DeleteEvidence), new(DeleteEvidence)})
	_, err := f.hub.RunNativeDeleteBatch(ctx, pipelineGuardPlugin, input, func(context.Context, []resourcev2.MutationRequest) (NativeDeletePlan, error) {
		if !reload {
			windows.closeWindow(1)
		}
		leave()
		return NativeDeletePlan{}, resourcev2.NewError("NOT_FOUND", "The object is gone.")
	})
	require.Error(t, err)
	require.Len(t, f.activity.Snapshot().Records, 3)
}

// The call can be over before the host has taken up the yes that it brought. Nothing is sent then, and the record says why.
func TestAYesWhoseCallEndedAtOnceIsRecorded(t *testing.T) {
	var leave context.CancelFunc
	f := newBulkTestFixture(t, 3, false, invocation.AuthorizeFunc(func(invocation.Principal, string, invocation.Target) error {
		leave()
		return nil
	}))
	call, end := context.WithCancel(newTestWindows(t).caller(1))
	leave = end
	call, done := FollowCaller(call)
	defer done()
	digest, err := sdkaction.DescriptorDigest(*f.input.Requests[0].ExpectedDescriptor)
	require.NoError(t, err)
	result := receiveConsentTest(t, f.start(inDialog(call, digest)))
	require.Error(t, result.err)
	require.Contains(t, batchMessages(f), "3 skipped. "+windowClosed)
}
