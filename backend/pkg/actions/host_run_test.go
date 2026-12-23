package actions

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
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
	activity, err := hostactivity.NewService(appstate.NewTestService(t).RootDir(), nil)
	require.NoError(t, err)
	f := &hostRunFixture{
		activity: activity, windows: newTestWindows(t), catalog: NewHostCatalog(),
		run: &testHubRun{call: HubCall{
			Plugin: "p1", Connection: "conn-1", Title: "Mark one?", Message: "The thing will be marked.",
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
	f.run.commit = func(context.Context) error { return errors.New("private-detail") }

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

	f.run.prepare = func(context.Context) error { return resourcev2.NewError("NOT_FOUND", "The thing is gone.") }
	_, err := f.send(window, hostRunRequest)
	requireHostRefusal(t, err, "The thing is gone.")

	f.run.prepare = func(context.Context) error { return errors.New("private-detail") }
	_, err = f.send(window, hostRunRequest)
	requireHostRefusal(t, err, "The action could not be prepared.")
	require.NotContains(t, err.Error(), "private-detail")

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
