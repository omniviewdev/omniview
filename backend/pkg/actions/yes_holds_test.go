package actions

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// movedCatalogs is what can happen to the catalog of a connection after a person was asked about an action of it.
type movedCatalog struct {
	change func(*registryFixture)
	holds  bool
}

func movedCatalogs() map[string]movedCatalog {
	return map[string]movedCatalog{
		"another type was added": {holds: true, change: func(*registryFixture) {}},
		"its type is another of the same name": {change: func(f *registryFixture) {
			for i := range f.catalog.Resource.Types {
				f.catalog.Resource.Types[i].DisplayName += " of another kind"
			}
		}},
		"its action does something else": {change: func(f *registryFixture) { f.list[0].Description = "Does more." }},
		"it is another system":           {change: func(f *registryFixture) { f.catalog.Stamp.Binding = "another" }},
	}
}

// moveCatalog has the plugin offer another revision of the catalog, and the host know it.
func moveCatalog(f *registryFixture, change func(*registryFixture)) {
	types := append([]resourcev2.ResourceType(nil), f.catalog.Resource.Types...)
	list := append([]sdkaction.Descriptor(nil), f.list...)
	f.catalog.Resource.Types, f.list = types, list
	f.catalog.Resource.Revision, f.catalog.Stamp.Revision = "moved", "moved"
	f.catalog.Stamp.Changes++
	f.catalog.Stamp.AuthorityChanges++
	change(f)
}

func TestAYesToAnActionHoldsWhileTheActionAndItsTypeAreTheSame(t *testing.T) {
	for name, tc := range movedCatalogs() {
		t.Run(name, func(t *testing.T) {
			fixture := newRegistryFixture(t, 1, 1)
			requireActionConsent(fixture, false, sdkaction.EffectWrite)
			hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
			usePipelineGuardRecorder(t, hub)
			request := pipelineGuardRequest(fixture)
			request.ExpectedDescriptor = new(fixture.list[0].Clone())
			hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
				moveCatalog(fixture, tc.change)
				return true, nil
			})))
			_, err := runConsentLane(ctx, hub, request, false, false)
			if tc.holds {
				require.NoError(t, err)
				require.EqualValues(t, 1, provider.dispatches.Load())
				return
			}
			require.Error(t, err)
			require.Zero(t, provider.dispatches.Load())
		})
	}
}

func TestABatchGoesOnWhileTheActionAndItsTypeAreTheSame(t *testing.T) {
	for name, tc := range movedCatalogs() {
		t.Run(name+", while it is asked", func(t *testing.T) {
			want := 0
			if tc.holds {
				want = 3
			}
			require.Equal(t, want, membersSent(t, tc, true))
		})
		t.Run(name+", while it runs", func(t *testing.T) {
			want := 1
			if tc.holds {
				want = 3
			}
			require.Equal(t, want, membersSent(t, tc, false))
		})
	}
}

// membersSent runs a batch of three under a catalog that moves while the batch is asked about, or else as its first member runs.
func membersSent(t *testing.T, moved movedCatalog, asked bool) int {
	t.Helper()
	f := newBulkTestFixture(t, 3, false, nil)
	sent := 0
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		if sent++; sent == 1 && !asked {
			moveCatalog(f.catalog, moved.change)
		}
		return resourcev2.Value{Kind: "null"}, nil
	}
	f.hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		if asked {
			moveCatalog(f.catalog, moved.change)
		}
		return true, nil
	})))
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	if err == nil {
		// What a member answered stands, whatever came to the catalog as it ran.
		if ended := f.terminal(t, parent); moved.holds {
			require.Equal(t, string(sdkaction.OutcomeSucceeded), ended.Task.State)
		}
	}
	return sent
}

// An action of a connection names no type, so nothing but the authorities says that the system behind it is another.
func TestAYesToAnActionOfAConnectionEndsWithAChangeOfTheAuthorities(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, false, sdkaction.EffectWrite)
	fixture.list[0].Scope, fixture.list[0].ParamsSchema = sdkaction.ScopeConnection, nil
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	request := pipelineGuardRequest(fixture)
	request.TypeTarget, request.ExpectedDescriptor = nil, new(fixture.list[0].Clone())
	asked := 0
	moves := false
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		if asked++; moves {
			moveCatalog(fixture, func(*registryFixture) {})
		}
		return true, nil
	})))
	_, err := runConsentLane(ctx, hub, request, false, false)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	moves = true
	_, err = runConsentLane(ctx, hub, request, false, false)
	require.Error(t, err)
	require.Equal(t, 2, asked)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

// The host may still be taking over the new catalog when the next member is prepared.
func TestABatchWaitsForACatalogThatIsTakenOver(t *testing.T) {
	f := newBulkTestFixture(t, 3, false, nil)
	f.approve()
	sent, busy := 0, 0
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		if sent++; sent == 1 {
			moveCatalog(f.catalog, func(*registryFixture) {})
			busy = 3
		}
		return resourcev2.Value{Kind: "null"}, nil
	}
	f.catalog.load = func(context.Context, string) (Catalog, error) {
		if busy > 0 {
			busy--
			return Catalog{}, errRegistryChanged
		}
		return f.catalog.catalog, nil
	}
	parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
	require.NoError(t, err)
	f.terminal(t, parent)
	require.Equal(t, 3, sent)
}

// The approver of an automation says yes to what it was shown and no more: nobody reads that something moved since.
func TestTheYesToAnAutomationIsForTheCatalogItWasShown(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect = sdkaction.EffectWrite
	hub, provider, _ := newPipelineGuardHub(t, fixture, automationAuthorizer())
	usePipelineGuardRecorder(t, hub)
	moves := false
	hub.SetBroker(NewBroker(&countedApprover{}, WithAutomation(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		if moves {
			moveCatalog(fixture, func(*registryFixture) {})
		}
		return true, nil
	}))))
	ctx := automationScope(pipelineGuardPlugin, automationConnection).Context(t.Context())
	request := pipelineGuardRequest(fixture)
	_, err := hub.Action(ctx, pipelineGuardPlugin, request)
	require.NoError(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
	moves = true
	_, err = hub.Action(ctx, pipelineGuardPlugin, request)
	require.Error(t, err)
	require.EqualValues(t, 1, provider.dispatches.Load())
}

// refusesAsItsCatalogMoves has the plugin of f move its catalog and answer refusal to the first call, or to every one, and counts the calls.
func refusesAsItsCatalogMoves(f bulkTestFixture, change func(*registryFixture), refusal error, always bool) *atomic.Int32 {
	calls := new(atomic.Int32)
	answer := func() error {
		n := calls.Add(1)
		if n > 1 && !always {
			return nil
		}
		moveCatalog(f.catalog, func(fixture *registryFixture) {
			change(fixture)
			fixture.catalog.Resource.Revision += strconv.Itoa(int(n))
			fixture.catalog.Stamp.Revision = fixture.catalog.Resource.Revision
		})
		return refusal
	}
	f.provider.unary = func(context.Context, resourcev2.ActionRequest) (resourcev2.Value, error) {
		return resourcev2.Value{Kind: "null"}, answer()
	}
	f.provider.stream = func(_ context.Context, _ resourcev2.ActionRequest, out chan<- actionStreamEvent) error {
		if err := answer(); err != nil {
			return err
		}
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		out <- actionStreamEvent{Type: sdkaction.EventComplete}
		return nil
	}
	return calls
}

// A plugin that has another catalog by the time a member reaches it refuses the write before it is made, and proves that. The member is sent once more as
// it is offered then, and never a second time.
func TestAMemberThatIsProvenUnsentIsSentOnceMore(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(actionResetRequired, "The accepted catalog revision is no longer current."))
	for name, tc := range map[string]struct {
		change func(*registryFixture)
		answer error
		always bool
		calls  int32
		state  sdkaction.Outcome
	}{
		"its type is the same":        {answer: stale, calls: 4, state: sdkaction.OutcomeSucceeded},
		"it is refused again":         {answer: stale, always: true, calls: 2, state: sdkaction.OutcomeFailed},
		"nobody proves it":            {answer: resourcev2.NewError(actionResetRequired, ""), calls: 1},
		"its type is another":         {answer: stale, change: movedCatalogs()["its type is another of the same name"].change, calls: 1, state: sdkaction.OutcomeFailed},
		"its connection is of others": {answer: stale, change: movedCatalogs()["it is another system"].change, calls: 1, state: sdkaction.OutcomeFailed},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(name+", stream "+strconv.FormatBool(stream), func(t *testing.T) {
				f := newBulkTestFixture(t, 3, stream, nil)
				f.approve()
				change := func(*registryFixture) {}
				if tc.change != nil {
					change = tc.change
				}
				calls := refusesAsItsCatalogMoves(f, change, tc.answer, tc.always)
				parent, err := f.hub.RunBulk(f.ctx, pipelineGuardPlugin, f.input)
				require.NoError(t, err)
				ended := f.terminal(t, parent)
				require.Equal(t, tc.calls, calls.Load(), ended.Presentation.Message)
				if tc.state != "" {
					require.Equal(t, string(tc.state), ended.Task.State)
				}
			})
		}
	}
}

// What a person does between the refusal and the second send holds for the second send: nothing goes out after a stop, a disconnect or the end of the window.
func TestNothingIsSentAgainAfterAnEnd(t *testing.T) {
	stale := resourcev2.WriteRefused(resourcev2.NewError(actionResetRequired, "The accepted catalog revision is no longer current."))
	for name, end := range map[string]func(*testing.T, bulkTestFixture, *testWindows){
		"a stop": func(t *testing.T, f bulkTestFixture, windows *testWindows) {
			front := &hostactivity.FrontendService{Service: f.activity, Realm: windows.windows.WindowRealm}
			for _, record := range f.activity.Snapshot().Records {
				if record.ParentID == "" {
					_, err := front.RequestCancellation(windows.caller(1), record.ID)
					assert.NoError(t, err)
				}
			}
		},
		"a disconnect that was said yes to": func(_ *testing.T, f bulkTestFixture, _ *testWindows) {
			f.hub.runs.holdScope(EndScope{PluginID: pipelineGuardPlugin, ConnectionID: f.input.Requests[0].Route.Connection})
		},
		"a disconnect that is over": func(_ *testing.T, f bulkTestFixture, _ *testWindows) { f.catalog.catalog.Stamp.Epoch++ },
		"the end of the plugin":     func(_ *testing.T, f bulkTestFixture, _ *testWindows) { f.hub.runs.StopPlugin(pipelineGuardPlugin) },
		"a closed window":           func(_ *testing.T, _ bulkTestFixture, windows *testWindows) { windows.closeWindow(1) },
	} {
		for _, stream := range []bool{false, true} {
			t.Run(name+", stream "+strconv.FormatBool(stream), func(t *testing.T) {
				f, windows := newBulkTestFixture(t, 1, stream, nil), newTestWindows(t)
				f.catalog.list[0].Cancellation = sdkaction.CancellationStop
				f.input.Requests[0].ExpectedDescriptor = new(f.catalog.list[0].Clone())
				f.approve()
				// The plugin takes its time with the request to stop, and the call ends only then.
				f.provider.stop = func(context.Context, string) (bool, error) {
					time.Sleep(100 * time.Millisecond)
					return true, nil
				}
				calls := refusesAsItsCatalogMoves(f, func(*registryFixture) { end(t, f, windows) }, stale, false)
				result := receiveConsentTest(t, f.start(windows.caller(1)))
				require.NoError(t, result.err)
				ended := f.terminal(t, result.record)
				require.EqualValues(t, 1, calls.Load(), ended.Presentation.Message)
				require.NotEqual(t, string(sdkaction.OutcomeSucceeded), ended.Task.State)
			})
		}
	}
}
