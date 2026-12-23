package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	hostRunID      = "omniview/test.mark.v1"
	hostRunRequest = `{"action":"omniview/test.mark.v1","input":{"name":"one"}}`
)

// testHubRun is a hub entry that counts what the lane asks of it.
type testHubRun struct {
	prepared, committed int
	input               string
	call                HubCall
	prepare             func(context.Context) error
	commit              func(context.Context) error
}

func (r *testHubRun) Prepare(ctx context.Context, input []byte) (HubCall, error) {
	r.prepared++
	r.input = string(input)
	if r.prepare != nil {
		if err := r.prepare(ctx); err != nil {
			return HubCall{}, err
		}
	}
	call := r.call
	call.Commit = func(ctx context.Context) error {
		r.committed++
		if r.commit != nil {
			return r.commit(ctx)
		}
		return nil
	}
	return call, nil
}

type hostRunFixture struct {
	hub      *Hub
	catalog  *HostCatalog
	service  *Service
	root     *appstate.ScopedRoot
	activity *hostactivity.Service
	windows  *testWindows
	run      *testHubRun
	asked    []access.Confirmation
	// answer is the person's; a nil one says yes.
	answer brokerTestApprover
}

func testMarkDescriptor() sdkaction.Descriptor {
	return sdkaction.Descriptor{
		ID: hostRunID, Label: "Mark", Description: "Mark the thing.", Icon: "", Scope: sdkaction.ScopePlugin, Streaming: false, Effect: sdkaction.EffectWrite,
		ParamsSchema: sdkaction.Schema{
			Properties: map[string]sdkaction.SchemaProperty{"name": applyParam(sdkaction.SchemaString, "The thing.")},
			Required:   []string{"name"}, Description: "", AdditionalProperties: new(false),
		}.Ptr(),
		OutputSchema: nil, Hidden: false, Group: "", Order: 0, Confirmation: nil, Availability: nil, Cancellation: "", DeadlineSeconds: 0, ProgressSchema: nil,
		Idempotent: true, OpenWorld: false, Keybinding: "", Presentation: &sdkaction.Presentation{Primary: false, Palette: new(false), Agent: new(false)},
		Bulk: false, Preview: "", Follows: nil, MinIntervalMs: 0, ConnectionOwner: "",
	}
}

func newHostRunFixture(t *testing.T) *hostRunFixture {
	t.Helper()
	root := appstate.NewTestService(t).RootDir()
	activity, err := hostactivity.NewService(root, nil)
	require.NoError(t, err)
	f := &hostRunFixture{
		root: root, activity: activity, windows: newTestWindows(t), catalog: NewHostCatalog(),
		run: &testHubRun{call: HubCall{
			Plugin: "p1", Connection: "conn-1", Subject: "one", Kind: "Thing", Title: "Mark one?", Message: "The thing will be marked.",
			Arguments: json.RawMessage(`{"name":"one"}`), Commit: nil,
		}},
	}
	f.hub = New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: Source{}}, func(string, ActionSnapshot) {})
	f.hub.SetRecorder(NewRecorder(activity, nil, nil))
	f.hub.SetBroker(NewBroker(brokerTestApprover(func(ctx context.Context, question access.Confirmation) (bool, error) {
		f.asked = append(f.asked, question)
		if f.answer != nil {
			return f.answer(ctx, question)
		}
		return true, nil
	})))
	t.Cleanup(f.catalog.Close)
	require.NoError(t, f.catalog.RegisterHub(DeleteHubEntry()))
	require.NoError(t, f.catalog.RegisterHub(HubEntry{Descriptor: testMarkDescriptor(), Run: f.run}))
	f.service = NewService(&wailsLaneController{Hub: f.hub}, f.windows.windows, nil, f.catalog)
	return f
}

func (f *hostRunFixture) records() []hostactivity.Record { return f.activity.Snapshot().Records }

func (f *hostRunFixture) send(ctx context.Context, encoded string) (RunResult, error) {
	return f.service.Run(ctx, "omniview", "host", encoded)
}

func requireHostRefusal(t *testing.T, err error, code string) {
	t.Helper()
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.True(t, app.NotDispatched, "nothing was dispatched")
	if code != "" {
		require.Contains(t, app.Type+" "+app.Detail, code)
	}
}

func TestHostLaneRefusesACallThatIsNotAWindow(t *testing.T) {
	f := newHostRunFixture(t)
	for name, ctx := range map[string]context.Context{
		"no principal": t.Context(),
		"the host":     invocation.HostContext(t.Context()),
		"an agent":     invocation.NewScope(invocation.KindAgent).Context(t.Context()),
	} {
		_, err := f.send(ctx, hostRunRequest)
		require.Error(t, err, name)
	}
	require.Zero(t, f.run.prepared)
	require.Empty(t, f.asked)
}

func TestHostLaneRefusesBeforeAnythingIsPrepared(t *testing.T) {
	f := newHostRunFixture(t)
	window := f.windows.caller(1)
	for name, encoded := range map[string]string{
		"an unknown action":           `{"action":"omniview/test.gone.v1","input":{}}`,
		"an entry without Run":        `{"action":"` + DeleteActionID + `","input":{}}`,
		"a plugin's action id":        `{"action":"restart","input":{}}`,
		"a member nobody declared":    `{"action":"` + hostRunID + `","input":{},"origin":{}}`,
		"a member twice":              `{"action":"` + hostRunID + `","input":{},"input":{}}`,
		"no input":                    `{"action":"` + hostRunID + `"}`,
		"a second value":              hostRunRequest + `{}`,
		"a request over 16 KiB":       `{"action":"` + hostRunID + `","input":{"name":"` + strings.Repeat("x", 16<<10) + `"}}`,
		"a value of the wrong shapes": `{"action":1,"input":{}}`,
	} {
		_, err := f.send(window, encoded)
		requireHostRefusal(t, err, "")
		require.NotContains(t, err.Error(), "xxxx", name)
		require.Zero(t, f.run.prepared, name)
	}
	_, err := f.service.Run(window, "p1", "host", hostRunRequest)
	requireHostRefusal(t, err, "")
	require.Zero(t, f.run.prepared, "another plugin's id")
	require.Empty(t, f.asked)
	require.Empty(t, f.records())
}

func TestHostLaneAcceptsARequestOfExactly16KiB(t *testing.T) {
	f := newHostRunFixture(t)
	const frame = len(`{"action":"` + hostRunID + `","input":{"name":""}}`)
	_, err := f.send(f.windows.caller(1), `{"action":"`+hostRunID+`","input":{"name":"`+strings.Repeat("x", 16<<10-frame)+`"}}`)
	require.NoError(t, err)
	require.Equal(t, 1, f.run.committed)
}

func TestHostLaneCommitsOnceAfterAYesAndRecordsTheRun(t *testing.T) {
	f := newHostRunFixture(t)
	var committedFor invocation.Target
	f.run.commit = func(ctx context.Context) error {
		request, ok := invocation.FromContext(ctx)
		require.True(t, ok)
		committedFor = request.Target()
		require.NoError(t, invocation.Recheck(ctx))
		return ctx.Err()
	}

	result, err := f.send(f.windows.caller(1), hostRunRequest)
	require.NoError(t, err)

	require.Equal(t, 1, f.run.prepared)
	require.Equal(t, 1, f.run.committed)
	require.JSONEq(t, `{"name":"one"}`, f.run.input)
	want := invocation.Target{Provider: "p1", Connection: "conn-1", ResourceType: "", Object: "", Action: hostRunID, Scope: nil}
	require.Equal(t, want, committedFor)

	require.Len(t, f.asked, 1)
	question := f.asked[0]
	require.Equal(t, "exact", question.Stage)
	require.Equal(t, string(invocation.KindWindow), question.Kind)
	require.Equal(t, f.windows.owner(1), question.SessionID)
	require.Equal(t, "p1", question.PluginID)
	require.Equal(t, "conn-1", question.ConnectionID)
	require.Equal(t, "Mark one?", question.Title)
	require.Equal(t, "The thing will be marked.", question.Message)
	require.JSONEq(t, `{"name":"one"}`, question.ArgumentsJSON)
	require.Equal(t, string(sdkaction.EffectWrite), question.Effect)
	require.Equal(t, want, question.Target)

	records := f.records()
	require.Len(t, records, 1)
	require.NotNil(t, result.Record)
	require.Equal(t, records[0].ID, result.Record.ID)
	require.Equal(t, "p1", records[0].Source.PluginID)
	require.Equal(t, "conn-1", records[0].Source.ConnectionID)
	require.Equal(t, "Mark one?", records[0].Presentation.Title)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
}

func TestHostLaneCommitsNothingWithoutAYes(t *testing.T) {
	tests := map[string]struct {
		broker func() *Broker
		code   string
	}{
		"denied": {
			broker: func() *Broker {
				return NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) { return false, nil }))
			},
			code: "not approved",
		},
		"timed out": {
			broker: func() *Broker {
				return NewBroker(brokerTestApprover(func(ctx context.Context, _ access.Confirmation) (bool, error) {
					<-ctx.Done()
					return true, ctx.Err()
				}))
			},
			code: "expired",
		},
		"no approver": {broker: func() *Broker { return NewBroker(nil) }, code: "unavailable"},
		"an approver fails": {
			broker: func() *Broker {
				return NewBroker(brokerTestApprover(func(context.Context, access.Confirmation) (bool, error) { return true, errors.New("private-detail") }))
			},
			code: "unavailable",
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newHostRunFixture(t)
				f.hub.SetBroker(test.broker())

				_, err := f.send(f.windows.caller(1), hostRunRequest)

				requireHostRefusal(t, err, test.code)
				require.NotContains(t, err.Error(), "private-detail")
				require.Zero(t, f.run.committed)
				require.Empty(t, f.records())
			})
		})
	}
}

func TestHostLaneCommitFailureIsAFailedRecordWithAFixedSentence(t *testing.T) {
	f := newHostRunFixture(t)
	f.run.commit = func(context.Context) error { return fmt.Errorf("private-detail: %w", ErrNothingWritten) }

	result, err := f.send(f.windows.caller(1), hostRunRequest)

	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	require.False(t, app.NotDispatched)
	require.Equal(t, "The change was not completed.", app.Detail)
	require.NotContains(t, err.Error(), "private-detail")
	records := f.records()
	require.Len(t, records, 1)
	require.NotNil(t, result.Record)
	require.Equal(t, string(sdkaction.OutcomeFailed), records[0].Task.State)
	require.Equal(t, "The change was not completed.", records[0].Presentation.Details)
}

// A commit that does not say that nothing was written may have written: its run is not called failed.
func TestHostLaneCommitThatFailsOrPanicsHasAnUnknownOutcome(t *testing.T) {
	for name, commit := range map[string]func(context.Context) error{
		"an error": func(context.Context) error { return errors.New("private-detail") },
		"a panic":  func(context.Context) error { panic("private-detail") },
	} {
		f := newHostRunFixture(t)
		f.run.commit = commit

		var result RunResult
		var err error
		require.NotPanics(t, func() { result, err = f.send(f.windows.caller(1), hostRunRequest) }, name)

		require.Error(t, err, name)
		require.NotContains(t, err.Error(), "private-detail", name)
		require.NotNil(t, result.Record, name)
		records := f.records()
		require.Len(t, records, 1, name)
		require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State, name)
		require.NotContains(t, records[0].Presentation.Details, "private-detail", name)
	}
}

// ShutdownActions waits for an accepted run until its record is terminal.
func TestShutdownWaitsForAnAcceptedHostRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHostRunFixture(t)
		release := make(chan struct{})
		f.run.commit = func(context.Context) error {
			<-release
			return nil
		}
		window := f.windows.caller(1)
		var runErr, shutdownErr error
		var run, shutdown sync.WaitGroup
		run.Go(func() { _, runErr = f.send(window, hostRunRequest) })
		synctest.Wait()
		require.Equal(t, 1, f.run.committed)

		var returned atomic.Bool
		shutdown.Go(func() {
			shutdownErr = f.hub.ShutdownActions(context.Background())
			returned.Store(true)
		})
		synctest.Wait()
		require.False(t, returned.Load(), "shutdown returned while the commit ran")

		close(release)
		run.Wait()
		shutdown.Wait()
		require.NoError(t, runErr)
		require.NoError(t, shutdownErr)
		require.Equal(t, string(sdkaction.OutcomeSucceeded), f.records()[0].Task.State)
	})
}

// afterBeginRecorder does something once the run is recorded, before it is committed.
type afterBeginRecorder struct {
	Recorder
	after func()
}

func (r afterBeginRecorder) Begin(ctx context.Context, plugin string, input resourcev2.ActionRequest, presentation *sdkactivity.Presentation, parentID string) (Recording, error) {
	recording, err := r.Recorder.Begin(ctx, plugin, input, presentation, parentID)
	r.after()
	return recording, err
}

func TestHostLaneDispatchesNothingAfterShutdownBegan(t *testing.T) {
	f := newHostRunFixture(t)
	f.hub.SetRecorder(afterBeginRecorder{Recorder: NewRecorder(f.activity, nil, nil), after: f.hub.revokeConsent})

	_, err := f.send(f.windows.caller(1), hostRunRequest)

	require.Error(t, err)
	require.Zero(t, f.run.committed)
	records := f.records()
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
}

// A record that took as long as the change may take leaves nothing to commit with: nothing is written, and the run says so.
func TestHostLaneDispatchesNothingOnceTheDeadlinePassed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHostRunFixture(t)
		f.hub.SetRecorder(afterBeginRecorder{Recorder: NewRecorder(f.activity, nil, nil), after: func() { time.Sleep(actionExecutionDeadline + time.Second) }})

		_, err := f.send(f.windows.caller(1), hostRunRequest)

		require.Error(t, err)
		require.Zero(t, f.run.committed)
		records := f.records()
		require.Len(t, records, 1)
		require.Equal(t, string(sdkaction.OutcomeCancelled), records[0].Task.State)
	})
}

func TestHostLaneRecordsTheActionAndItsDigestAndOffersNoRetry(t *testing.T) {
	f := newHostRunFixture(t)
	f.run.commit = func(context.Context) error { return ErrNothingWritten }
	entry, found := f.catalog.hubRun(hostRunID)
	require.True(t, found)

	_, err := f.send(f.windows.caller(1), hostRunRequest)
	require.Error(t, err)

	records := f.records()
	require.Len(t, records, 1)
	require.NotNil(t, records[0].Action)
	require.Equal(t, hostRunID, records[0].Action.ID)
	require.Equal(t, entry.digest, records[0].Action.Digest)
	require.False(t, records[0].RetryEligible)
	// What is recorded is read back after a restart.
	reloaded, err := hostactivity.NewService(f.root, nil)
	require.NoError(t, err)
	require.Nil(t, reloaded.LoadFailure())
	require.Len(t, reloaded.Snapshot().Records, 1)
}

// The question says which thing of which plugin is changed, in cleaned words.
func TestHostLaneQuestionNamesTheSubjectAndThePlugin(t *testing.T) {
	f := newHostRunFixture(t)
	f.run.call.Subject, f.run.call.Kind = "one\u202e", "Finding"

	_, err := f.send(f.windows.caller(1), hostRunRequest)
	require.NoError(t, err)

	require.Len(t, f.asked, 1)
	subject := f.asked[0].Subject
	require.NotNil(t, subject)
	require.NotContains(t, subject.Name, "\u202e")
	require.Contains(t, subject.Name, "one")
	require.Equal(t, "Finding of p1", subject.Kind)
	require.Equal(t, "conn-1", subject.Meta)
	require.Equal(t, "p1", f.asked[0].PluginName)
}

// An entry that declares it has no connection names none, and the question says so.
func TestHostLaneRunsAnEntryWithoutAConnection(t *testing.T) {
	f := newHostRunFixture(t)
	descriptor := testMarkDescriptor()
	descriptor.ID = "omniview/test.snooze.v1"
	run := &testHubRun{call: f.run.call}
	require.NoError(t, f.catalog.RegisterHub(HubEntry{Descriptor: descriptor, Run: run, NoConnection: true}))
	const request = `{"action":"omniview/test.snooze.v1","input":{}}`
	window := f.windows.caller(1)

	_, err := f.send(window, request)
	require.Error(t, err, "it named a connection")
	require.Zero(t, run.committed)

	run.call.Connection = ""
	_, err = f.send(window, request)
	require.NoError(t, err)
	require.Equal(t, 1, run.committed)
	require.Equal(t, "Thing of p1, no connection", f.asked[0].Subject.Kind)
	require.Empty(t, f.records()[0].Source.ConnectionID)
	reloaded, err := hostactivity.NewService(f.root, nil)
	require.NoError(t, err)
	require.Nil(t, reloaded.LoadFailure())
}

// A run of the host lane is recorded as a change, so only an entry that writes takes it.
func TestRegisterHubRefusesAHostLaneEntryThatDoesNotWrite(t *testing.T) {
	catalog := NewHostCatalog()
	t.Cleanup(catalog.Close)
	descriptor := testMarkDescriptor()
	descriptor.Effect = sdkaction.EffectRead
	require.Error(t, catalog.RegisterHub(HubEntry{Descriptor: descriptor, Run: &testHubRun{}}))
}

// What cannot be recorded is not asked, and a preparation and a commit each end at a deadline.
func TestHostLaneBoundsAndChecksBeforeAsking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newHostRunFixture(t)
		window := f.windows.caller(1)

		f.run.call.Title = strings.Repeat("t", 513)
		_, err := f.send(window, hostRunRequest)
		requireHostRefusal(t, err, "")
		require.Empty(t, f.asked, "a title that no record takes")
		f.run.call.Title = "Mark one?"

		f.run.prepare = func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}
		started := time.Now()
		_, err = f.send(window, hostRunRequest)
		requireHostRefusal(t, err, "")
		require.Equal(t, confirmationTimeout, time.Since(started))
		require.Empty(t, f.asked)
		f.run.prepare = nil

		f.run.commit = func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		}
		started = time.Now()
		_, err = f.send(window, hostRunRequest)
		require.Error(t, err)
		require.Equal(t, actionExecutionDeadline, time.Since(started))
		require.Equal(t, string(sdkaction.OutcomeUnknown), f.records()[0].Task.State)

		f.hub.SetRecorder(nil)
		prepared := f.run.prepared
		_, err = f.send(window, hostRunRequest)
		require.Error(t, err)
		require.Equal(t, prepared, f.run.prepared, "nothing is prepared that cannot be recorded")
	})
}

func TestHostLaneWritesNothingForAWindowThatClosedDuringTheQuestion(t *testing.T) {
	f := newHostRunFixture(t)
	f.answer = func(context.Context, access.Confirmation) (bool, error) {
		f.windows.closeWindow(1)
		return true, nil
	}

	_, err := f.send(f.windows.caller(1), hostRunRequest)

	require.Error(t, err)
	require.Zero(t, f.run.committed)
	require.Empty(t, f.records())
}

// Prepare and Commit may call a plugin: neither runs under a lock of the hub or of its catalog.
func TestHostLanePreparesAndCommitsUnderNoHubLock(t *testing.T) {
	f := newHostRunFixture(t)
	unlocked := func(context.Context) error {
		if !f.hub.consentMu.TryLock() {
			return resourcev2.NewError("INTERNAL", "The consent lock is held.")
		}
		f.hub.consentMu.Unlock()
		if !f.catalog.mu.TryLock() {
			return resourcev2.NewError("INTERNAL", "The catalog lock is held.")
		}
		f.catalog.mu.Unlock()
		return nil
	}
	f.run.prepare, f.run.commit = unlocked, unlocked

	_, err := f.send(f.windows.caller(1), hostRunRequest)

	require.NoError(t, err)
	require.Equal(t, 1, f.run.committed)
}

func TestHostLaneAsksNothingForARunThatCannotBePrepared(t *testing.T) {
	f := newHostRunFixture(t)
	window := f.windows.caller(1)

	f.run.prepare = func(context.Context) error { return Refuse("NOT_FOUND", "The thing is gone.") }
	_, err := f.send(window, hostRunRequest)
	requireHostRefusal(t, err, "The thing is gone.")

	for name, refusal := range map[string]error{
		"a plain error":            errors.New("private-detail"),
		"a plugin's classed reply": fmt.Errorf("read: %w", resourcev2.NewError("NOT_FOUND", "private-detail")),
		"an application error":     apperror.ForResource(resourcev2.NewError("CONFLICT", "private-detail"), "request"),
	} {
		f.run.prepare = func(context.Context) error { return refusal }
		_, err = f.send(window, hostRunRequest)
		requireHostRefusal(t, err, "The action could not be prepared.")
		require.NotContains(t, err.Error(), "private-detail", name)
	}

	f.run.prepare = nil
	f.run.call.Plugin = ""
	_, err = f.send(window, hostRunRequest)
	requireHostRefusal(t, err, "")

	require.Empty(t, f.asked)
	require.Zero(t, f.run.committed)
	require.Empty(t, f.records())
}

// The palette collects no input for a host entry, so an entry that the host lane runs keeps itself out of it.
func TestRegisterHubRefusesAHostLaneEntryThatThePaletteWouldShow(t *testing.T) {
	for name, presentation := range map[string]*sdkaction.Presentation{
		"no presentation": nil,
		"no statement":    {Primary: false, Palette: nil, Agent: new(false)},
		"a palette entry": {Primary: false, Palette: new(true), Agent: new(false)},
	} {
		catalog := NewHostCatalog()
		t.Cleanup(catalog.Close)
		descriptor := testMarkDescriptor()
		descriptor.Presentation = presentation
		require.Error(t, catalog.RegisterHub(HubEntry{Descriptor: descriptor, Run: &testHubRun{}}), name)
	}
}
