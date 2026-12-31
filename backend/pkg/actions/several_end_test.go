package actions

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// severalDeletes is a delete of several objects whose reads after the yes wait for read, and whose sends wait for reply.
type severalDeletes struct {
	bulkTestFixture

	reading, sent chan string
	read, reply   chan struct{}
	// stop is a person's Stop of the delete.
	stop func()
	// asked, where set, runs while the gate of a delete is asked.
	asked func()
}

func deleteSeveral(t *testing.T, count int) (*severalDeletes, <-chan DeleteBatchResult) {
	t.Helper()
	d := &severalDeletes{
		bulkTestFixture: newBulkTestFixture(t, count, false, nil),
		reading:         make(chan string, count), sent: make(chan string, count), read: make(chan struct{}), reply: make(chan struct{}),
	}
	d.approve()
	input := DeleteBatchRequest{Route: d.input.Requests[0].Route, Targets: nil, Token: strconv.FormatInt(time.Now().UnixMilli(), 10) + "." + uuid.NewString()}
	for _, request := range d.input.Requests {
		input.Targets = append(input.Targets, DeleteBatchTarget{Reference: request.Reference})
	}
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil))
	owner, _ := commandWindow(t, windows, 1)
	d.stop = func() {
		records := d.activity.Snapshot().Records
		batch := records[slices.IndexFunc(records, func(record hostactivity.Record) bool { return record.ParentID == "" })]
		_, err := (&hostactivity.FrontendService{Service: d.activity, Realm: windows}).RequestCancellation(owner, batch.ID)
		require.NoError(t, err)
	}
	host := diagnosticHost{boundary: invocation.NewBoundary(nil)}
	done := make(chan DeleteBatchResult, 1)
	go func() {
		result, _ := d.hub.RunNativeDeleteBatch(owner, pipelineGuardPlugin, input, func(ctx context.Context, requests []resourcev2.MutationRequest) (NativeDeletePlan, error) {
			lifetime, release := context.WithCancel(t.Context())
			return NativeDeletePlan{
				Context: ctx, Lifetime: lifetime, Generation: "generation", Digest: "descriptor", Revision: 1, Evidence: make([]*DeleteEvidence, len(requests)), Release: release,
				Recheck: func(ctx context.Context, place int) (DeleteRecheck, error) {
					d.reading <- requests[place].Reference.Address.ID
					select {
					case <-d.read:
						return recheckUnchanged(ctx, place)
					case <-ctx.Done():
						return DeleteRecheck{}, ctx.Err()
					}
				},
				Dispatch: func(ctx context.Context, request resourcev2.MutationRequest, gate DeleteDispatchGate) (_ resourcev2.ResourceReference, err error) {
					target := referenceInvocation(pipelineGuardPlugin, request.Route, request.Reference)
					target.Action = request.Operation
					child, err := host.Admit(ctx, "resource.Mutate", target)
					if err != nil {
						return resourcev2.ResourceReference{}, err
					}
					defer func() { host.Finish(child, &err) }()
					if err = gate(child, func() error {
						if d.asked != nil {
							d.asked()
						}
						return invocation.Recheck(child)
					}); err != nil {
						return resourcev2.ResourceReference{}, err
					}
					d.sent <- request.Reference.Address.ID
					<-d.reply
					return request.Reference, nil
				},
			}, nil
		})
		done <- result
	}()
	for range min(count, deleteSends) {
		receiveConsentTest(t, d.reading)
	}
	return d, done
}

func disconnecting(f bulkTestFixture) Ending {
	return Ending{Scope: EndScope{PluginID: pipelineGuardPlugin, ConnectionID: f.input.Requests[0].Route.Connection}, Verb: "Disconnect", Do: "disconnect"}
}

// While the objects are read again nothing is being sent: an end would else go ahead without a question.
func TestAnEndAsksAboutADeleteOfSeveralThatIsBeingRead(t *testing.T) {
	for _, ends := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered %t", ends), func(t *testing.T) {
			// In the bubble the clock moves only while all of it waits, so a window that shows the wait of the end says that the end waits for something, and not
			// that the machine was slow to record what was skipped.
			synctest.Test(t, func(t *testing.T) { testAnEndAsksAboutADeleteOfSeveralThatIsBeingRead(t, ends) })
		})
	}
}

func testAnEndAsksAboutADeleteOfSeveralThatIsBeingRead(t *testing.T, ends bool) {
	t.Helper()
	const count = deleteSends + 2
	d, done := deleteSeveral(t, count)
	close(d.reply)
	window := newEndWindow()
	endings := NewEndings(d.hub, window)
	ended := prepareEnd(t, endings, disconnecting(d.bulkTestFixture), nil)
	question := receiveConsentTest(t, window.shown)
	require.Len(t, question.Operations, 1, "the whole, and not each object that is under way")
	window.answer <- ends
	if !ends {
		require.Error(t, receiveConsentTest(t, ended).err)
		close(d.read)
		for _, one := range receiveConsentTest(t, done).Outcomes {
			require.Equal(t, deleteAccepted, one.Status)
		}
		require.Empty(t, endings.Running(EndScope{}))
		return
	}
	end := receiveConsentTest(t, ended)
	require.NoError(t, end.err)
	defer end.release()
	require.Empty(t, window.shown, "a read is not waited for")
	result := receiveConsentTest(t, done)
	require.Empty(t, d.sent)
	for _, one := range result.Outcomes {
		require.Equal(t, deleteSkipped, one.Status)
	}
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.Record.Task.State)
}

// What is sent has an outcome that is known a moment later. The end waits for it, and nothing more is sent.
func TestAnEndLetsTheDeletesThatAreSentBeAnswered(t *testing.T) {
	d, done := deleteSeveral(t, deleteSends+2)
	d.read <- struct{}{}
	sent := receiveConsentTest(t, d.sent)
	window := newEndWindow()
	ended := prepareEnd(t, NewEndings(d.hub, window), disconnecting(d.bulkTestFixture), nil)
	require.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
	window.answer <- true
	require.True(t, receiveConsentTest(t, window.shown).Stopping, "the end waits")
	require.Empty(t, ended)
	close(d.reply)
	end := receiveConsentTest(t, ended)
	require.NoError(t, end.err)
	defer end.release()
	result := receiveConsentTest(t, done)
	require.Empty(t, d.sent)
	for _, one := range result.Outcomes {
		if one.Target.Reference.Address.ID == sent {
			require.Equal(t, deleteAccepted, one.Status)
		} else {
			require.Equal(t, deleteSkipped, one.Status)
		}
	}
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.Record.Task.State)
	require.Contains(t, result.Record.Presentation.Message, "1 succeeded, 9 skipped.")
}

// A person who stops a delete is told what became of what is sent, as one who ends the connection is.
func TestAStoppedDeleteLetsWhatIsSentBeAnswered(t *testing.T) {
	d, done := deleteSeveral(t, deleteSends+2)
	d.read <- struct{}{}
	sent := receiveConsentTest(t, d.sent)
	d.stop()
	require.Never(t, func() bool { return len(done) > 0 }, 100*time.Millisecond, 10*time.Millisecond, "it waits for the answer")
	close(d.reply)
	result := receiveConsentTest(t, done)
	require.Empty(t, d.sent)
	for _, one := range result.Outcomes {
		if one.Target.Reference.Address.ID == sent {
			require.Equal(t, deleteAccepted, one.Status)
		} else {
			require.Equal(t, deleteSkipped, one.Status)
		}
	}
	require.Equal(t, string(sdkaction.OutcomeCancelled), result.Record.Task.State)
}

// admissionGate holds the admission of the second object of a batch until it is let through.
type admissionGate struct {
	object        string
	held, through chan struct{}
	armed         atomic.Bool
}

func (g *admissionGate) Authorize(_ invocation.Principal, _ string, target invocation.Target) error {
	if target.Object == g.object && g.armed.CompareAndSwap(true, false) {
		close(g.held)
		<-g.through
	}
	return nil
}

// Between two objects of a batch nothing is being sent either.
func TestAnEndAsksAboutABatchBetweenTwoOfItsObjects(t *testing.T) {
	for _, ends := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered %t", ends), func(t *testing.T) {
			gate := &admissionGate{object: "deployment-1", held: make(chan struct{}), through: make(chan struct{})}
			f := newBulkTestFixture(t, 3, false, gate)
			f.approve()
			var wrote atomic.Int32
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				if wrote.Add(1) == 1 {
					gate.armed.Store(true)
				}
				return resourcev2.Value{Kind: "null"}, nil
			}
			batch := receiveConsentTest(t, f.start(f.ctx)).record
			receiveConsentTest(t, gate.held)
			window := newEndWindow()
			ended := prepareEnd(t, NewEndings(f.hub, window), disconnecting(f), nil)
			require.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
			window.answer <- ends
			if !ends {
				require.Error(t, receiveConsentTest(t, ended).err)
				close(gate.through)
				require.Equal(t, string(sdkaction.OutcomeSucceeded), f.terminal(t, batch).Task.State)
				require.EqualValues(t, 3, wrote.Load())
				return
			}
			require.True(t, receiveConsentTest(t, window.shown).Stopping)
			close(gate.through)
			end := receiveConsentTest(t, ended)
			require.NoError(t, end.err)
			defer end.release()
			parent := f.terminal(t, batch)
			require.EqualValues(t, 1, wrote.Load())
			require.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State, parent.Presentation.Message)
			require.Equal(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(batch.ID))
		})
	}
}

// The object that is being written is part of the batch that is asked about, and no activity of its own.
func TestAnEndNamesABatchOnceWhileAnObjectIsWritten(t *testing.T) {
	f := newBulkTestFixture(t, 2, false, nil)
	f.approve()
	writing, reply := make(chan struct{}, 2), make(chan struct{})
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		writing <- struct{}{}
		<-reply
		return resourcev2.Value{Kind: "null"}, nil
	}
	batch := receiveConsentTest(t, f.start(f.ctx)).record
	receiveConsentTest(t, writing)
	window := newEndWindow()
	ended := prepareEnd(t, NewEndings(f.hub, window), disconnecting(f), nil)
	question := receiveConsentTest(t, window.shown)
	require.Len(t, question.Operations, 1)
	require.Equal(t, batch.Presentation.Title, question.Operations[0].Title)
	require.Equal(t, "Running", question.Operations[0].State)
	window.answer <- true
	require.True(t, receiveConsentTest(t, window.shown).Stopping)
	close(reply)
	end := receiveConsentTest(t, ended)
	require.NoError(t, end.err)
	defer end.release()
	require.Empty(t, writing)
	parent := f.terminal(t, batch)
	require.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State)
	require.Equal(t, "1 succeeded, 1 skipped.", parent.Presentation.Message)
}

// Work that goes on by itself asks nothing: once the last object has begun, an end takes nothing from the batch.
func TestAnEndAsksNothingOfABatchThatOnlyFollowsWhatGoesOn(t *testing.T) {
	f := detachedBulkFixture(t, 2)
	var sent atomic.Int32
	f.provider.stream = followsUntilLeft(&sent, resourcev2.ActivityRunning, "")
	var lapse atomic.Pointer[func()]
	f.hub.Runs().SetTimerFactory(func(d time.Duration, fn func()) *time.Timer {
		if d == memberWait {
			lapse.Store(&fn)
		}
		return time.AfterFunc(time.Hour, func() {})
	})
	batch := receiveConsentTest(t, f.start(f.ctx)).record
	running := func(id string) {
		f.awaitState(t, func(record hostactivity.Record) bool {
			return record.ParentID == batch.ID && record.Task.State == "running" && record.Source.Resource.Reference.Address.ID == id
		})
	}
	running("deployment-0")
	endings := NewEndings(f.hub, newEndWindow())
	require.Len(t, endings.Running(EndScope{}), 1, "the second is not begun")
	require.Eventually(t, func() bool { return lapse.Load() != nil }, 10*time.Second, time.Millisecond)
	(*lapse.Load())()
	running("deployment-1")
	assert.Eventually(t, func() bool { return len(endings.Running(EndScope{})) == 0 }, 10*time.Second, time.Millisecond)
}

func TestAnEndAsksAboutAFixOfSeveralBetweenTwoWrites(t *testing.T) {
	for _, ends := range []bool{false, true} {
		t.Run(fmt.Sprintf("answered %t", ends), func(t *testing.T) {
			r := newBatchFixRig(t, "one", "two", "three")
			window := newEndWindow()
			endings := NewEndings(r.hub, window)
			var ended <-chan endResult
			outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
				members, left, err := r.pass(ctx, approved)
				members[1].Run.Fence = func(context.Context) error {
					if approved && ended == nil {
						ended = prepareEnd(t, endings, quitting(), nil)
						assert.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
						window.answer <- ends
						if ends {
							assert.True(t, receiveConsentTest(t, window.shown).Stopping)
						}
					}
					return nil
				}
				return members, left, err
			}, FixesBeside{})
			require.NoError(t, err)
			require.NotNil(t, ended)
			end := receiveConsentTest(t, ended)
			state, message := batchRecord(t, r, outcome.Record)
			if !ends {
				require.Error(t, end.err)
				require.Equal(t, string(sdkaction.OutcomeSucceeded), state)
				return
			}
			require.NoError(t, end.err)
			defer end.release()
			require.Equal(t, 1, r.plugin.writes)
			require.Equal(t, string(sdkaction.OutcomeCancelled), state, message)
		})
	}
}

// A rollout is patched before its first event: a yes in between lets the patch be answered, and only then leaves what it follows.
func TestAnEndLetsAMemberThatIsBeginningBegin(t *testing.T) {
	f := detachedBulkFixture(t, 3)
	patching, patched := make(chan struct{}, 3), make(chan struct{})
	f.provider.stream = func(ctx context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		patching <- struct{}{}
		select {
		case <-patched:
		case <-ctx.Done():
			return ctx.Err()
		}
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		<-ctx.Done()
		return ctx.Err()
	}
	batch := receiveConsentTest(t, f.start(f.ctx)).record
	receiveConsentTest(t, patching)
	window := newEndWindow()
	ended := prepareEnd(t, NewEndings(f.hub, window), disconnecting(f), nil)
	require.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
	window.answer <- true
	require.True(t, receiveConsentTest(t, window.shown).Stopping)
	close(patched)
	end := receiveConsentTest(t, ended)
	require.NoError(t, end.err)
	defer end.release()
	parent := f.terminal(t, batch)
	require.Empty(t, patching)
	require.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State, parent.Presentation.Message)
	require.NotContains(t, parent.Presentation.Message, "unknown")
	require.Equal(t, []string{"deployment-1", "deployment-2"}, f.skippedChildren(batch.ID))
}

// The same for an action that is one call, whatever it says of its cancellation.
func TestAnEndLetsTheCallThatIsSentBeAnswered(t *testing.T) {
	for _, mode := range []sdkaction.Cancellation{"", sdkaction.CancellationStop} {
		t.Run("cancellation "+string(mode), func(t *testing.T) {
			f := newBulkTestFixture(t, 2, false, nil)
			for i := range f.input.Requests {
				f.input.Requests[i].ExpectedDescriptor.Cancellation = mode
			}
			f.catalog.list[0].Cancellation = mode
			f.approve()
			writing, reply := make(chan struct{}, 2), make(chan struct{})
			f.provider.unary = func(ctx context.Context, _ resourcev2.ActionRequest) (resourcev2.Value, error) {
				writing <- struct{}{}
				select {
				case <-reply:
					return resourcev2.Value{Kind: "null"}, nil
				case <-ctx.Done():
					return resourcev2.Value{}, ctx.Err()
				}
			}
			batch := receiveConsentTest(t, f.start(f.ctx)).record
			receiveConsentTest(t, writing)
			window := newEndWindow()
			ended := prepareEnd(t, NewEndings(f.hub, window), disconnecting(f), nil)
			receiveConsentTest(t, window.shown)
			window.answer <- true
			require.True(t, receiveConsentTest(t, window.shown).Stopping)
			close(reply)
			end := receiveConsentTest(t, ended)
			require.NoError(t, end.err)
			defer end.release()
			require.Equal(t, "1 succeeded, 1 skipped.", f.terminal(t, batch).Presentation.Message)
			require.Empty(t, writing)
		})
	}
}

// What the yes rests on is read again before the first write. An end asks then too, and a yes to it is no failure of the batch.
func TestAnEndAsksAboutABatchBeforeItsFirstWrite(t *testing.T) {
	for _, ends := range []bool{false, true} {
		t.Run(fmt.Sprintf("a bulk action, answered %t", ends), func(t *testing.T) {
			gate := &admissionGate{object: "deployment-1", held: make(chan struct{}), through: make(chan struct{})}
			f := newBulkTestFixture(t, 3, false, gate)
			f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				gate.armed.Store(true)
				return true, nil
			})))
			var wrote atomic.Int32
			f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
				wrote.Add(1)
				return resourcev2.Value{Kind: "null"}, nil
			}
			started := f.start(f.ctx)
			receiveConsentTest(t, gate.held)
			window := newEndWindow()
			ended := prepareEnd(t, NewEndings(f.hub, window), disconnecting(f), nil)
			require.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
			window.answer <- ends
			if !ends {
				require.Error(t, receiveConsentTest(t, ended).err)
				close(gate.through)
				result := receiveConsentTest(t, started)
				require.NoError(t, result.err)
				require.Equal(t, string(sdkaction.OutcomeSucceeded), f.terminal(t, result.record).Task.State)
				return
			}
			require.True(t, receiveConsentTest(t, window.shown).Stopping)
			close(gate.through)
			end := receiveConsentTest(t, ended)
			require.NoError(t, end.err)
			defer end.release()
			result := receiveConsentTest(t, started)
			require.Error(t, result.err)
			require.Zero(t, wrote.Load())
			require.Equal(t, string(sdkaction.OutcomeCancelled), result.record.Task.State, result.record.Presentation.Message)
		})
		t.Run(fmt.Sprintf("a fix of several, answered %t", ends), func(t *testing.T) {
			r := newBatchFixRig(t, "one", "two", "three")
			window := newEndWindow()
			endings := NewEndings(r.hub, window)
			var ended <-chan endResult
			outcome, err := r.hub.RunFixes(r.window, pipelineGuardPlugin, func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
				if approved && ended == nil {
					ended = prepareEnd(t, endings, quitting(), nil)
					assert.Len(t, receiveConsentTest(t, window.shown).Operations, 1)
					window.answer <- ends
					if ends {
						receiveConsentTest(t, ctx.Done())
					}
				}
				return r.pass(ctx, approved)
			}, FixesBeside{})
			require.NotNil(t, ended)
			end := receiveConsentTest(t, ended)
			state, message := batchRecord(t, r, outcome.Record)
			if !ends {
				require.Error(t, end.err)
				require.NoError(t, err)
				require.Equal(t, string(sdkaction.OutcomeSucceeded), state)
				return
			}
			require.NoError(t, end.err)
			defer end.release()
			require.Error(t, err)
			require.Zero(t, r.plugin.writes)
			require.Equal(t, string(sdkaction.OutcomeCancelled), state, message)
		})
	}
}

// gateAt runs during as the write gate is asked for the at-th time.
type gateAt struct {
	asked  atomic.Int32
	at     int32
	during func()
}

func (g *gateAt) Check(context.Context, writegate.Ask) error {
	if g.asked.Add(1) == g.at {
		g.during()
	}
	return nil
}

// A write that was refused as the catalog had moved goes out once more. A stop that comes while its gate is asked is no failure, and nothing goes out.
func TestAStopWhileTheSecondSendIsAskedSendsNothing(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(actionResetRequired, "The accepted catalog revision is no longer current."))
	for _, stream := range []bool{false, true} {
		t.Run("stream "+strconv.FormatBool(stream), func(t *testing.T) {
			f, windows := newBulkTestFixture(t, 2, stream, nil), newTestWindows(t)
			f.approve()
			calls := refusesAsItsCatalogMoves(f, func(*registryFixture) {}, stale, false)
			f.hub.WriteGate().Use(&gateAt{at: 2, during: func() {
				front := &hostactivity.FrontendService{Service: f.activity, Realm: windows.windows.WindowRealm}
				records := f.activity.Snapshot().Records
				batch := records[slices.IndexFunc(records, func(record hostactivity.Record) bool { return record.ParentID == "" })]
				_, err := front.RequestCancellation(windows.caller(1), batch.ID)
				assert.NoError(t, err)
			}})
			result := receiveConsentTest(t, f.start(windows.caller(1)))
			require.NoError(t, result.err)
			ended := f.terminal(t, result.record)
			require.EqualValues(t, 1, calls.Load())
			require.Equal(t, string(sdkaction.OutcomeCancelled), ended.Task.State, ended.Presentation.Message)
		})
	}
}

// An end that has its yes holds its scope before it asks what runs there to stop. One that is there already when the gate has answered for a second
// send: nothing goes out, and what did not was stopped.
func TestAnEndThatHoldsItsScopeWhileTheSecondSendIsAskedSendsNothing(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(actionResetRequired, "The accepted catalog revision is no longer current."))
	refusedThenEnding := func(t *testing.T, members int, stream bool) (bulkTestFixture, *testWindows, *atomic.Int32) {
		t.Helper()
		f, windows := newBulkTestFixture(t, members, stream, nil), newTestWindows(t)
		f.approve()
		calls := refusesAsItsCatalogMoves(f, func(*registryFixture) {}, stale, false)
		f.hub.WriteGate().Use(&gateAt{at: 2, during: func() {
			f.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin, ConnectionID: f.input.Requests[0].Route.Connection})
		}})
		return f, windows, calls
	}
	for _, stream := range []bool{false, true} {
		t.Run("of several, stream "+strconv.FormatBool(stream), func(t *testing.T) {
			f, windows, calls := refusedThenEnding(t, 2, stream)
			result := receiveConsentTest(t, f.start(windows.caller(1)))
			require.NoError(t, result.err)
			ended := f.terminal(t, result.record)
			require.EqualValues(t, 1, calls.Load())
			require.Equal(t, string(sdkaction.OutcomeCancelled), ended.Task.State, ended.Presentation.Message)
		})
	}
	t.Run("of one", func(t *testing.T) {
		f, windows, calls := refusedThenEnding(t, 1, false)
		_, err := f.hub.Action(windows.caller(1), pipelineGuardPlugin, f.input.Requests[0])
		require.ErrorContains(t, err, "Nothing was changed.")
		require.EqualValues(t, 1, calls.Load())
	})
}

// The same before anything was sent. The stop reaches the send through a goroutine of its own, which on one processor cannot run before the send looks.
func TestAnEndSaidYesToWhileTheGateOfADeleteIsAskedSendsNothing(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	d, done := deleteSeveral(t, 1)
	close(d.reply)
	d.asked = func() {
		d.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin, ConnectionID: d.input.Requests[0].Route.Connection})
	}
	close(d.read)
	result := receiveConsentTest(t, done)
	require.Empty(t, d.sent)
	require.Equal(t, deleteSkipped, result.Outcomes[0].Status, "%+v", result.Outcomes[0].Error)
}

// An action of one and of several asks its gate before it is counted among what runs, or looks at whether its batch is stopped after: an end that has its
// yes while the gate is asked for the first send keeps it back too.
func TestAnEndThatHoldsItsScopeWhileTheFirstSendIsAskedSendsNothing(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, members := range []int{1, 2} {
			t.Run(fmt.Sprintf("of %d, stream %t", members, stream), func(t *testing.T) {
				f, windows := newBulkTestFixture(t, members, stream, nil), newTestWindows(t)
				f.approve()
				calls := refusesAsItsCatalogMoves(f, func(*registryFixture) {}, nil, false)
				f.hub.WriteGate().Use(&gateAt{at: 1, during: func() {
					f.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin, ConnectionID: f.input.Requests[0].Route.Connection})
				}})
				switch {
				case members > 1:
					result := receiveConsentTest(t, f.start(windows.caller(1)))
					require.NoError(t, result.err)
					f.terminal(t, result.record)
				case stream:
					_, err := f.hub.StreamAction(windows.caller(1), pipelineGuardPlugin, f.input.Requests[0])
					require.Error(t, err)
				default:
					_, err := f.hub.Action(windows.caller(1), pipelineGuardPlugin, f.input.Requests[0])
					require.Error(t, err)
				}
				require.Zero(t, calls.Load())
			})
		}
	}
}

// Where what was asked about is another by the time of the yes nothing is sent, and the record says why, not only how many were left.
func TestABatchThatIsRefusedAfterItsYesSaysWhy(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		movedCatalogs()["it is another system"].change(f.catalog)
		return true, nil
	})))
	result := receiveConsentTest(t, f.start(f.ctx))
	require.Error(t, result.err)
	require.Equal(t, string(sdkaction.OutcomeFailed), result.record.Task.State)
	require.Equal(t, "What the plugin offers changed. 3 skipped.", result.record.Presentation.Message)
}
