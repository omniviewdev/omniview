package actions

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// stoppingPlugin is a fix plugin that stops a write when the host asks it to.
type stoppingPlugin struct {
	*fixProvider
	asked chan struct{}
}

func (p stoppingPlugin) CancelAction(context.Context, string) (bool, error) {
	close(p.asked)
	return true, nil
}

// When a fix is stopped.
const (
	duringWrite     = "during a write that is finished"
	duringStoppable = "during a write that the plugin can stop"
	duringLostWrite = "during a write that is never answered"
	duringCheck     = "during a slow check of the next"
	duringRead      = "during a slow catalog read before the next write"
)

// What became of the window that asked.
const (
	windowOpen     = "open"
	windowIsClosed = "closed"
	windowReloaded = "reloaded"
)

const stoppedByActivity = "Stop"

// The fixes outlive the window that asked, so Stop, a disconnect and a quit end them with or without it.
func TestFixesOfSeveralAreStoppedWithOrWithoutTheirWindow(t *testing.T) {
	for _, how := range []string{stoppedByActivity, "disconnect", "quit"} {
		for _, during := range []string{duringWrite, duringStoppable, duringLostWrite, duringCheck, duringRead} {
			for _, window := range []string{windowOpen, windowIsClosed, windowReloaded} {
				t.Run(fmt.Sprintf("%s %s, window %s", how, during, window), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) { newStoppedFix(t, during).stop(t, how, window) })
				})
			}
		}
	}
}

// stoppedFix is a fix of three findings that waits, in a write or before one, to be stopped.
type stoppedFix struct {
	*batchFixRig
	during  string
	windows invocation.AuthenticatedWindows
	// first is the window that asks, and second the one a person stops from when that is closed.
	first, second *commandTestWindow
	reached       chan struct{}
	// answer lets a write that is waited for be answered.
	answer chan struct{}
}

func (f *stoppedFix) admit(t *testing.T, window application.Window) context.Context {
	t.Helper()
	ctx := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, window), window.ID())
	_, scope, err := f.windows.AdmitCaller(ctx)
	require.NoError(t, err)
	return scope.Context(ctx)
}

func newStoppedFix(t *testing.T, during string) *stoppedFix {
	t.Helper()
	asked := make(chan struct{})
	rig := newRunFixRig(t, func(r *fixRig) {
		r.list[0].Bulk, r.list[0].Cancellation = true, sdkaction.CancellationStop
		if during != duringStoppable {
			// It states no native cancel: only the end of the call reaches what it does.
			r.provider.features.Traits = slices.DeleteFunc(r.provider.features.Traits, func(feature resourcev2.Feature) bool {
				return feature == resourcev2.FeatureActionCancellation
			})
			return
		}
		host, ok := r.hub.host.(diagnosticHost)
		require.True(t, ok)
		host.source.Provider = stoppingPlugin{fixProvider: r.plugin, asked: asked}
		r.hub.host = host
	})
	f := &stoppedFix{
		batchFixRig: &batchFixRig{runFixRig: rig, ids: []string{"one", "two", "three"}, began: map[string]string{}, ended: map[string]sdkaction.EventType{}},
		during:      during, windows: invocation.AuthenticatedWindows{},
		first: &commandTestWindow{id: 1}, second: &commandTestWindow{id: 2},
		reached: make(chan struct{}), answer: make(chan struct{}),
	}
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
		add(f.first)
		add(f.second)
	}))
	f.windows = invocation.NewAuthenticatedWindows(realm)
	records, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil, hostactivity.WithHostWindows(realm))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, records.Shutdown()) })
	f.service = records
	f.hub.SetRecorder(NewRecorder(records, nil, f.history))
	f.window = f.admit(t, f.first)
	f.discover(f.window, t)
	f.plugin.run = func(ctx context.Context, request resourcev2.ActionRequest) {
		if during == duringCheck || during == duringRead || request.Reference.Address.ID != "one" {
			return
		}
		close(f.reached)
		select {
		case <-f.answer:
		case <-asked:
			f.plugin.fail = resourcev2.WriteRefused(resourcev2.NewError(actionCancelledCode, "It was stopped before anything was written."))
		case <-ctx.Done():
			f.plugin.fail = ctx.Err()
		}
	}
	return f
}

func (f *stoppedFix) slowPass(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
	members, left, err := f.pass(ctx, approved)
	switch {
	case !approved:
	case f.during == duringCheck:
		members[1].Run.Fence = func(ctx context.Context) error {
			close(f.reached)
			return slow(ctx)
		}
	case f.during == duringRead:
		members[1].Run.Fence = func(context.Context) error {
			// The catalog moves after the check, so the write has it read again.
			moveCatalog(f.registryFixture, func(*registryFixture) {})
			f.load = func(ctx context.Context, _ string) (Catalog, error) {
				close(f.reached)
				return f.catalog, slow(ctx)
			}
			return nil
		}
	}
	return members, left, err
}

// slow takes a minute, unless ctx ends first.
func slow(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Minute):
		return nil
	}
}

// stopInActivity asks what Activity asks before a stop and says yes, in the window from.
func (f *stoppedFix) stopInActivity(from context.Context, t *testing.T) {
	t.Helper()
	records := f.service.Snapshot().Records
	batch := records[slices.IndexFunc(records, func(record hostactivity.Record) bool { return record.ParentID == "" })].ID
	front := &hostactivity.FrontendService{Service: f.service, Realm: f.windows, Stops: f.hub.Stops()}
	question, err := front.AskStop(from, batch)
	require.NoError(t, err)
	answer, err := front.StopRun(from, batch, question.ID)
	require.NoError(t, err)
	require.NotNil(t, answer.Record)
}

// allowEnd says yes to the question of a disconnect or a quit.
func (f *stoppedFix) allowEnd(t *testing.T, how string) <-chan endResult {
	t.Helper()
	ending := quitting()
	if how == "disconnect" {
		ending = Ending{Scope: EndScope{PluginID: pipelineGuardPlugin, ConnectionID: f.request.Route.Connection}, Verb: "Disconnect", Do: how}
	}
	asking := newEndWindow()
	ended := prepareEnd(t, NewEndings(f.hub, asking), ending, nil)
	require.Len(t, (<-asking.shown).Operations, 1)
	asking.answer <- true
	return ended
}

func (f *stoppedFix) stop(t *testing.T, how, window string) {
	t.Helper()
	call, reload := context.WithCancel(f.window)
	defer reload()
	var outcome FixesOutcome
	var failed error
	var over time.Time
	done := make(chan struct{})
	go func() {
		defer close(done)
		outcome, failed = f.hub.RunFixes(call, pipelineGuardPlugin, f.slowPass, FixesBeside{})
		over = time.Now()
	}()
	<-f.reached
	from := f.window
	switch window {
	case windowIsClosed:
		f.first.closing(nil)
		reload() // A window that closes ends its calls too.
		from = f.admit(t, f.second)
	case windowReloaded:
		reload()
	}
	synctest.Wait()

	stopped := time.Now()
	var ended <-chan endResult
	if how == stoppedByActivity {
		f.stopInActivity(from, t)
	} else {
		ended = f.allowEnd(t, how)
	}
	synctest.Wait()

	var took time.Duration // At once.
	switch f.during {
	case duringWrite:
		require.NoError(t, f.plugin.fail, "what is sent is not cut")
		select {
		case <-done:
			t.Fatal("what is sent was not waited for")
		default:
		}
		took = endStopLimit - time.Second
		time.Sleep(took)
		close(f.answer)
	case duringLostWrite:
		took = endStopLimit
	}
	<-done
	require.NoError(t, failed)
	assert.Equal(t, took, over.Sub(stopped))
	f.requireStopped(t, outcome.Record)
	if ended != nil {
		end := <-ended
		require.NoError(t, end.err)
		end.release()
	}
	require.NoError(t, f.hub.ShutdownActions(context.Background()))
}

// requireStopped says what the records say of the stopped run, and that nothing was begun or written after the stop.
func (f *stoppedFix) requireStopped(t *testing.T, id string) {
	t.Helper()
	wantState, wantMessage := sdkaction.OutcomeCancelled, "1 fixed, 2 not tried."
	notBegun := []string{"two", "three"}
	switch f.during {
	case duringStoppable:
		wantMessage = "1 cancelled, 2 not tried."
	case duringLostWrite:
		// Nobody knows what became of it.
		wantState, wantMessage = sdkaction.OutcomeUnknown, "1 unknown, 2 not tried."
	case duringCheck, duringRead:
		notBegun = []string{"three"}
		assert.Equal(t, sdkaction.EventCancelled, f.ended["two"])
	}
	state, message := batchRecord(t, f.batchFixRig, id)
	assert.Equal(t, string(wantState), state)
	assert.Equal(t, wantMessage, strings.TrimPrefix(message, hostactivity.StoppedByPerson+" "))
	assert.Equal(t, 1, f.plugin.writes)
	for _, one := range notBegun {
		assert.NotContains(t, f.began, one)
	}
	skipped := 0
	for _, record := range f.service.Snapshot().Records {
		if record.ParentID == id && record.BatchSkipped {
			assert.Equal(t, "Skipped before dispatch.", record.Presentation.Message)
			skipped++
		}
	}
	assert.Equal(t, 2, skipped)
}

// A press hears of its own Stop before the batch does. What it stops in the last moment before a write is not sent.
func TestAPressThatStopsBeforeTheNextWriteSendsNothing(t *testing.T) {
	for _, moment := range []string{"in the last check", "while the write gate is asked"} {
		t.Run(moment, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newBatchFixRig(t, "one", "two", "three")
				press, stop := context.WithCancelCause(r.window)
				defer stop(nil)
				// The batch is not told of the stop at all.
				late := &unheardCall{Context: press, ended: new(atomic.Bool), done: make(chan struct{})}
				defer close(late.done)
				call, release := FollowCaller(late)
				defer release()
				pass := r.pass
				if moment == "while the write gate is asked" {
					r.hub.WriteGate().Use(&gateAt{at: 2, during: func() { stop(errPlanStopped) }})
				} else {
					pass = func(ctx context.Context, approved bool) ([]FixMember, []FixSkipped, error) {
						members, left, err := r.pass(ctx, approved)
						if approved {
							members[1].Run.Fence = func(context.Context) error {
								stop(errPlanStopped)
								return nil
							}
						}
						return members, left, err
					}
				}

				outcome, err := r.hub.RunFixes(call, pipelineGuardPlugin, pass, FixesBeside{})

				require.NoError(t, err)
				assert.Equal(t, 1, r.plugin.writes)
				state, message := batchRecord(t, r, outcome.Record)
				assert.Equal(t, string(sdkaction.OutcomeCancelled), state)
				assert.Equal(t, "1 fixed, 2 not tried.", message)
				require.NoError(t, r.hub.ShutdownActions(context.Background()))
			})
		})
	}
}

// The next object of a bulk action has its catalog read again before its write: a stop ends that read.
func TestAStopEndsTheCatalogReadOfTheNextObjectOfABulkAction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newBulkTestFixture(t, 2, false, nil)
		f.approve()
		reading := make(chan struct{})
		var wrote atomic.Int32
		f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
			wrote.Add(1)
			moveCatalog(f.catalog, func(*registryFixture) {})
			f.catalog.load = func(ctx context.Context, _ string) (Catalog, error) {
				close(reading)
				return f.catalog.catalog, slow(ctx)
			}
			return resourcev2.Value{Kind: "null"}, nil
		}
		batch := (<-f.start(f.ctx)).record
		<-reading
		window := newEndWindow()

		stopped := time.Now()
		ended := prepareEnd(t, NewEndings(f.hub, window), quitting(), nil)
		require.Len(t, (<-window.shown).Operations, 1)
		window.answer <- true
		end := <-ended
		require.NoError(t, end.err)
		defer end.release()
		parent := f.terminal(t, batch)

		assert.Zero(t, time.Since(stopped))
		assert.EqualValues(t, 1, wrote.Load())
		assert.Equal(t, string(sdkaction.OutcomeCancelled), parent.Task.State, parent.Presentation.Message)
		assert.Equal(t, []string{"deployment-1"}, f.skippedChildren(batch.ID))
	})
}
