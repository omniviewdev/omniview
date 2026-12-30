package actions

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/writegate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdkactivity "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// hubLanes puts a real hub behind the window's own binding.
type hubLanes struct {
	*wailsLaneController
	hub *Hub
}

func (c hubLanes) StartResourceAction(ctx context.Context, input sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error) {
	return c.hub.StartResourceAction(ctx, input)
}

func (c hubLanes) RunPageAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (resourcev2.Value, string, error) {
	return c.hub.RunPageAction(ctx, pluginID, input)
}

// writingProvider holds its write open and shows the test the context the write runs under.
type writingProvider struct {
	*pipelineGuardProvider
	entered chan context.Context
	release chan struct{}
}

func (p writingProvider) write(ctx context.Context) error {
	p.entered <- ctx
	select {
	case <-p.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p writingProvider) ActionPrepared(ctx context.Context, _ resourcev2.ActionRequest, _ resourcev2.ResourceType) (resourcev2.Value, error) {
	return resourcev2.Value{Kind: "null"}, p.write(ctx)
}

// The stream writes before its first event, as a rollout restart does.
func (p writingProvider) StreamActionPrepared(
	ctx context.Context, _ resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent,
) error {
	if err := p.write(ctx); err != nil {
		return err
	}
	out <- actionStreamEvent{Type: sdkaction.EventReady}
	out <- actionStreamEvent{Type: sdkaction.EventComplete}
	return nil
}

// approvedLane is one write of a window, by the lane it goes and what leaves it.
type approvedLane struct {
	name      string
	lane      string
	effect    sdkaction.Effect
	streaming bool
	// rechecking has the window leave between the yes and the send, while the host reads the target again.
	rechecking bool
	// closing has the window itself close while the write is on its way.
	closing bool
}

// Once the person has approved a write, or it has been sent, the call of the window that asked for it ends nothing: a window that went out of sight,
// another page or a selection that changed cancels its call, and the write goes on to its own end.
func TestAnApprovedWriteOutlivesTheCallThatAskedForIt(t *testing.T) {
	for _, lane := range []approvedLane{
		{name: "approved stream", lane: laneTracked, effect: sdkaction.EffectDestructive, streaming: true},
		{name: "sent stream", lane: laneTracked, effect: sdkaction.EffectWrite, streaming: true},
		{name: "approved, left before it was sent", lane: laneTracked, effect: sdkaction.EffectDestructive, rechecking: true},
		{name: "approved page run", lane: laneRun, effect: sdkaction.EffectDestructive},
		{name: "sent page run", lane: laneRun, effect: sdkaction.EffectWrite},
		{name: "approved stream, window closed", lane: laneTracked, effect: sdkaction.EffectDestructive, streaming: true, closing: true},
		{name: "approved page run, window closed", lane: laneRun, effect: sdkaction.EffectDestructive, closing: true},
	} {
		t.Run(lane.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { leaveDuringAWrite(t, lane) })
		})
	}
}

// leaveDuringAWrite runs the lane's write, has the window leave while the plugin makes it, and holds it to succeed.
func leaveDuringAWrite(t *testing.T, lane approvedLane) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	requireActionConsent(fixture, lane.streaming, lane.effect)
	if lane.effect == sdkaction.EffectWrite {
		fixture.list[0].Confirmation = nil
	}
	controller := hubLanes{wailsLaneController: &wailsLaneController{}}
	first := &wailsDeleteWindow{id: 1}
	var register func(application.Window)
	realm := invocation.NewWindowRealm(nil, invocation.WithNativeWindowCreation(func(add func(application.Window)) {
		register = add
		add(first)
	}))
	service := NewService(&controller, invocation.NewAuthenticatedWindows(realm), nil, NewHostCatalog())
	window := invocation.WithNativeWindowID(context.WithValue(t.Context(), application.WindowKey, first), first.ID())
	// A destructive action of the host's own lanes is approved by the window's dialog; a page's away from the page, by the question apart.
	yes := lane.lane == laneTracked && lane.effect == sdkaction.EffectDestructive
	var activities *hostactivity.Service
	provider := writingProvider{
		pipelineGuardProvider: &pipelineGuardProvider{registryTestProvider: &fixture.p},
		entered:               make(chan context.Context), release: make(chan struct{}),
	}
	source := fixture.source(t.Context())
	source.Provider = provider
	var approved atomic.Bool
	var call context.Context
	var leave context.CancelFunc
	if lane.rechecking {
		stamp := source.Stamp
		source.Stamp = func(ctx context.Context) (Stamp, error) {
			if approved.Load() || (yes && len(activities.Snapshot().Records) > 0) {
				leave()
			}
			return stamp(ctx)
		}
	}
	hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
	controller.hub = hub
	activities = usePipelineGuardRecorder(t, hub)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
		approved.Store(true)
		return true, nil
	})))

	input := pipelineGuardRequest(fixture)
	var envelope any = input
	if lane.lane == laneTracked {
		envelope = sdkactivity.StartResourceActionRequest{
			PluginID: pipelineGuardPlugin, Request: input, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
		}
	}
	encoded, err := json.Marshal(envelope)
	require.NoError(t, err)
	call, leave = context.WithCancel(window)
	answered := make(chan error, 1)
	go func() {
		var runErr error
		if yes {
			_, runErr = service.RunApproved(call, pipelineGuardPlugin, lane.lane, string(encoded), "")
		} else {
			_, runErr = service.Run(call, pipelineGuardPlugin, lane.lane, string(encoded))
		}
		answered <- runErr
	}()
	var write context.Context
	select {
	case write = <-provider.entered:
	case runErr := <-answered:
		require.NoError(t, runErr, "the write was not sent")
		answered <- nil
		write = <-provider.entered
	}

	if lane.closing {
		register(&wailsDeleteWindow{id: first.ID()})
	}
	leave()
	synctest.Wait()

	require.NoError(t, write.Err(), "the window's call ended and cut the write")
	close(provider.release)
	require.NoError(t, <-answered)
	synctest.Wait()
	records := activities.Snapshot().Records
	require.Len(t, records, 1)
	require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
}

// A save that no window's call ends is bounded by the host: a server that never answers ends it, and what became of the write is not known.
func TestAnApprovedSaveThatIsNeverAnsweredEndsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reference := resourcev2.ResourceReference{
			Address:     resourcev2.ResourceAddress{Provider: pipelineGuardPlugin, Authority: "bound", Type: "objects", Scope: []resourcev2.ScopeEntry{}, ID: "one"},
			Incarnation: new("uid"),
		}
		object := func(replicas string) resourcev2.Value {
			return resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"replicas": {Kind: "int64", Int: replicas}}}
		}
		hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil)}, nil)
		t.Cleanup(hub.Runs().StopAll)
		activities := usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
		release := make(chan struct{})
		controller := &wailsLaneController{Hub: hub, apply: func(ctx context.Context, plugin string, input ApplyRequest) (sdkactivity.Record, error) {
			return hub.RunNativeApply(ctx, plugin, input, func(ctx context.Context, _ resourcev2.MutationRequest) (ApplyPlan, error) {
				return ApplyPlan{
					Context: ctx, Lifetime: t.Context(), Generation: "generation", Digest: "descriptor", DisplayName: "Object", Revision: 1,
					Stored: object("1"), StoredRevision: "r1", Release: func() {},
					Reread: func(context.Context) (resourcev2.Record, error) {
						return resourcev2.Record{Reference: reference, SourceRevision: new("r1"), Body: object("1")}, nil
					},
					Recheck: func(context.Context, resourcev2.MutationRequest) error { return nil },
					Dispatch: func(ctx context.Context, _ writegate.Pass, _ resourcev2.MutationRequest) (resourcev2.Record, error) {
						select {
						case <-ctx.Done():
							return resourcev2.Record{}, ctx.Err()
						case <-release:
							return resourcev2.Record{Reference: reference}, nil
						}
					},
				}, nil
			})
		}}
		service, window, _ := newWailsLaneFixture(t, controller)
		encoded, err := json.Marshal(ApplyRequest{
			Route: resourcev2.AccessRoute{Connection: "conn-1"}, Reference: reference,
			Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
				"object": object("3"), "expectedRevision": {Kind: "string", String: "r1"},
			}},
		})
		require.NoError(t, err)
		answered := make(chan error, 1)
		go func() {
			_, runErr := service.Run(window, pipelineGuardPlugin, laneApply, string(encoded))
			answered <- runErr
		}()

		time.Sleep(2 * ExecutionDeadline)
		synctest.Wait()

		select {
		case runErr := <-answered:
			require.Error(t, runErr)
		default:
			t.Error("the save is still held")
			close(release)
			require.NoError(t, <-answered)
		}
		records := activities.Snapshot().Records
		require.Len(t, records, 1)
		require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
	})
}

// A stream's first event may be far off: the window is answered at the yes, as for a write that is one call, and Operations tells the end. A window that
// waited would say of a page left meanwhile that the action failed, while it goes on.
func TestAWindowIsAnsweredAtTheYesOfAStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		requireActionConsent(fixture, true, sdkaction.EffectDestructive)
		controller := hubLanes{wailsLaneController: &wailsLaneController{}}
		service, window, _ := newWailsLaneFixture(t, &controller)
		provider := writingProvider{
			pipelineGuardProvider: &pipelineGuardProvider{registryTestProvider: &fixture.p},
			entered:               make(chan context.Context), release: make(chan struct{}),
		}
		source := fixture.source(t.Context())
		source.Provider = provider
		hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
		controller.hub = hub
		activities := usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
		encoded, err := json.Marshal(sdkactivity.StartResourceActionRequest{
			PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
		})
		require.NoError(t, err)
		answered := make(chan error, 1)
		go func() {
			_, runErr := service.Run(window, pipelineGuardPlugin, laneTracked, string(encoded))
			answered <- runErr
		}()
		write := <-provider.entered
		synctest.Wait()

		select {
		case runErr := <-answered:
			require.NoError(t, runErr)
		default:
			t.Error("the window still waits for the stream's first event")
			defer func() { require.NoError(t, <-answered) }()
		}
		require.NoError(t, write.Err())
		close(provider.release)
		synctest.Wait()
		records := activities.Snapshot().Records
		require.Len(t, records, 1)
		require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
	})
}

// A write that was sent and is not answered is something a quit and a disconnect would cut off: each asks first, and names it.
func TestAnEndAsksAboutAWriteThatIsNotAnswered(t *testing.T) {
	for _, tc := range []struct {
		name      string
		streaming bool
		ending    EndScope
	}{
		{name: "quit, one call", ending: EndScope{PluginID: "", ConnectionID: ""}},
		{name: "disconnect, one call", ending: EndScope{PluginID: pipelineGuardPlugin, ConnectionID: "conn-1"}},
		{name: "disconnect, a stream not yet at its first event", streaming: true, ending: EndScope{PluginID: pipelineGuardPlugin, ConnectionID: "conn-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newRegistryFixture(t, 1, 1)
				requireActionConsent(fixture, tc.streaming, sdkaction.EffectWrite)
				controller := hubLanes{wailsLaneController: &wailsLaneController{}}
				service, window, _ := newWailsLaneFixture(t, &controller)
				provider := writingProvider{
					pipelineGuardProvider: &pipelineGuardProvider{registryTestProvider: &fixture.p},
					entered:               make(chan context.Context), release: make(chan struct{}),
				}
				source := fixture.source(t.Context())
				source.Provider = provider
				hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
				controller.hub = hub
				activities := usePipelineGuardRecorder(t, hub)
				hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
				encoded, err := json.Marshal(sdkactivity.StartResourceActionRequest{
					PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: resourcev2.ActivityPresentation{Title: "Scale web"},
				})
				require.NoError(t, err)
				go func() {
					_, runErr := service.Run(window, pipelineGuardPlugin, laneTracked, string(encoded))
					assert.NoError(t, runErr)
				}()
				write := <-provider.entered
				synctest.Wait()

				asking := newEndWindow()
				ended := prepareEnd(t, NewEndings(hub, asking), Ending{Scope: tc.ending, Verb: "End", Do: "end", Certain: false}, nil)
				synctest.Wait()

				select {
				case question := <-asking.shown:
					require.Len(t, question.Operations, 1)
					require.Equal(t, "Scale web", question.Operations[0].Title)
					require.Equal(t, "Awaiting answer", question.Operations[0].State)
					require.NoError(t, write.Err(), "nothing is stopped before the yes")
					asking.answer <- true
				default:
					t.Error("the end asked nothing")
					close(provider.release)
				}
				result := <-ended
				require.NoError(t, result.err)
				synctest.Wait()
				require.Error(t, write.Err())
				records := activities.Snapshot().Records
				require.Len(t, records, 1)
				require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
				result.release()
			})
		})
	}
}

// Until the yes, or the send of what is not asked, the end of the window's call ends the run, though what follows the call has not heard of it yet.
func TestACallEndedByTheYesOrTheSendWritesNothing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		lane      string
		effect    sdkaction.Effect
		streaming bool
	}{
		{name: "a stream, at the yes", lane: laneTracked, effect: sdkaction.EffectDestructive, streaming: true},
		{name: "a stream, at the send", lane: laneTracked, effect: sdkaction.EffectWrite, streaming: true},
		{name: "one call, at the send", lane: laneTracked, effect: sdkaction.EffectWrite},
		{name: "a retry, at the yes", lane: laneRetry, effect: sdkaction.EffectDestructive},
		{name: "a page's run, at the yes", lane: laneRun, effect: sdkaction.EffectDestructive},
		{name: "a page's run, at the send", lane: laneRun, effect: sdkaction.EffectWrite},
		{name: "a page's stream, at the yes", lane: laneRun, effect: sdkaction.EffectDestructive, streaming: true},
		{name: "a page's stream, at the send", lane: laneRun, effect: sdkaction.EffectWrite, streaming: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newRegistryFixture(t, 1, 1)
				requireActionConsent(fixture, tc.streaming, tc.effect)
				asked := tc.effect == sdkaction.EffectDestructive
				if !asked {
					fixture.list[0].Confirmation = nil
				}
				var controller retryLanes
				service, window, _ := newWailsLaneFixture(t, &controller)
				call := &unheardCall{Context: window, ended: new(atomic.Bool), done: make(chan struct{})}
				defer close(call.done)
				var armed atomic.Bool
				provider := &pipelineGuardProvider{registryTestProvider: &fixture.p}
				source := fixture.source(t.Context())
				source.Provider = provider
				stamp := source.Stamp
				source.Stamp = func(ctx context.Context) (Stamp, error) {
					if armed.Load() && !asked {
						call.ended.Store(true)
					}
					return stamp(ctx)
				}
				hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
				controller.hub, controller.wailsLaneController = hub, &wailsLaneController{}
				usePipelineGuardRecorder(t, hub)
				hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) {
					if armed.Load() {
						call.ended.Store(true)
					}
					return true, nil
				})))

				input := pipelineGuardRequest(fixture)
				var envelope any = input
				switch tc.lane {
				case laneTracked:
					envelope = sdkactivity.StartResourceActionRequest{
						PluginID: pipelineGuardPlugin, Request: input, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
					}
				case laneRetry:
					provider.replyErr = resourcev2.NewError("CONFLICT", "The object changed.")
					first, err := hub.StartResourceAction(invocation.NewScope(invocation.KindWindow).Context(t.Context()), sdkactivity.StartResourceActionRequest{
						PluginID: pipelineGuardPlugin, Request: input, Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
					})
					require.NoError(t, err)
					synctest.Wait()
					provider.replyErr = nil
					provider.dispatches.Store(0)
					envelope = map[string]any{"request": input, "retryOf": first.ID}
				}
				encoded, err := json.Marshal(envelope)
				require.NoError(t, err)

				armed.Store(true)
				_, runErr := service.Run(call, pipelineGuardPlugin, tc.lane, string(encoded))
				synctest.Wait()

				require.Error(t, runErr)
				require.Zero(t, provider.dispatches.Load(), "a call that had ended wrote")
			})
		})
	}
}

// retryLanes is hubLanes with the retry of a run, which the window's binding admits for the window that started it.
type retryLanes struct {
	*wailsLaneController
	hub *Hub
}

func (c *retryLanes) StartResourceAction(ctx context.Context, input sdkactivity.StartResourceActionRequest) (sdkactivity.Record, error) {
	return c.hub.StartResourceAction(ctx, input)
}

func (c *retryLanes) RunPageAction(ctx context.Context, pluginID string, input resourcev2.ActionRequest) (resourcev2.Value, string, error) {
	return c.hub.RunPageAction(ctx, pluginID, input)
}

func (c *retryLanes) RetryAction(ctx context.Context, pluginID string, input RetryRequest) (sdkactivity.Record, error) {
	return c.hub.RetryAction(ctx, pluginID, input)
}

// A write whose first event a slow admission webhook holds back is given the minute a write that is one call is commonly given by its server.
func TestAWritesFirstEventIsWaitedForAMinute(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fixture := newRegistryFixture(t, 1, 1)
		requireActionConsent(fixture, true, sdkaction.EffectWrite)
		controller := hubLanes{wailsLaneController: &wailsLaneController{}}
		service, window, _ := newWailsLaneFixture(t, &controller)
		provider := writingProvider{
			pipelineGuardProvider: &pipelineGuardProvider{registryTestProvider: &fixture.p},
			entered:               make(chan context.Context), release: make(chan struct{}),
		}
		source := fixture.source(t.Context())
		source.Provider = provider
		hub := New(diagnosticHost{boundary: invocation.NewBoundary(nil), source: source}, nil)
		controller.hub = hub
		activities := usePipelineGuardRecorder(t, hub)
		hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
		encoded, err := json.Marshal(sdkactivity.StartResourceActionRequest{
			PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
		})
		require.NoError(t, err)
		_, err = service.Run(window, pipelineGuardPlugin, laneTracked, string(encoded))
		require.NoError(t, err, "answered at the admission")
		<-provider.entered

		time.Sleep(55 * time.Second)
		synctest.Wait()
		close(provider.release)
		synctest.Wait()

		records := activities.Snapshot().Records
		require.Len(t, records, 1)
		require.Equal(t, string(sdkaction.OutcomeSucceeded), records[0].Task.State)
	})
}

// A write whose answer did not come in time says so: "Contact lost." would leave the person to guess what was lost.
func TestAWriteThatWasNotAnsweredInTimeSaysSo(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply error
	}{
		{name: "the host's deadline", reply: context.DeadlineExceeded},
		{name: "the transport's", reply: status.Error(codes.DeadlineExceeded, "resource transport failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fixture := newRegistryFixture(t, 1, 1)
				requireActionConsent(fixture, false, sdkaction.EffectWrite)
				hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
				activities := usePipelineGuardRecorder(t, hub)
				hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return true, nil })))
				provider.replyErr = tc.reply

				_, err := hub.StartResourceAction(ctx, sdkactivity.StartResourceActionRequest{
					PluginID: pipelineGuardPlugin, Request: pipelineGuardRequest(fixture), Presentation: resourcev2.ActivityPresentation{Title: "Run action"},
				})
				require.NoError(t, err)
				synctest.Wait()

				records := activities.Snapshot().Records
				require.Len(t, records, 1)
				require.Equal(t, string(sdkaction.OutcomeUnknown), records[0].Task.State)
				said := records[0].Presentation.Message + " " + records[0].Presentation.Details
				require.Contains(t, said, "No answer in time.")
			})
		})
	}
}
