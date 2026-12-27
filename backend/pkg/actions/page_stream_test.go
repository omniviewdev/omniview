package actions

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	hostactivity "github.com/omniviewdev/omniview/backend/pkg/activity"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// pageStreamProvider is a plugin whose streaming action is run by the test.
type pageStreamProvider struct {
	*pipelineGuardProvider
	run func(context.Context, chan<- actionStreamEvent) error
	// stops has the id of each run that the host asked the plugin to stop.
	stops chan string
	// stopTakes is how long the plugin takes to answer that request.
	stopTakes time.Duration
}

// Features states the native stop, so that the host names each run and can ask the plugin to stop it.
func (p *pageStreamProvider) Features(ctx context.Context) (resourcev2.FeatureSet, error) {
	features, err := p.pipelineGuardProvider.Features(ctx)
	features.Traits = append(features.Traits, resourcev2.FeatureActionCancellation)
	return features, err
}

func (p *pageStreamProvider) CancelAction(_ context.Context, id string) (bool, error) {
	p.stops <- id
	time.Sleep(p.stopTakes)
	return true, nil
}

func (p *pageStreamProvider) StreamActionPrepared(ctx context.Context, _ resourcev2.ActionRequest, _ resourcev2.ResourceType, out chan<- actionStreamEvent) error {
	p.dispatches.Add(1)
	return p.run(ctx, out)
}

// pageStreamController is the hub as the service's controller, for the calls of a page's lanes.
type pageStreamController struct {
	wailsController
	hub *Hub
}

func (c pageStreamController) RunPageAction(ctx context.Context, pluginID string, request resourcev2.ActionRequest) (resourcev2.Value, string, error) {
	return c.hub.RunPageAction(ctx, pluginID, request)
}

// pageStreamFixture is a window's service over a real hub and activity service, and one streaming action that is run by run. approve answers each question.
func pageStreamFixture(t *testing.T, effect sdkaction.Effect, approve func() bool, run func(context.Context, chan<- actionStreamEvent) error) (*Service, *hostactivity.Service, *pageStreamProvider, [2]context.Context) {
	t.Helper()
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect, fixture.list[0].Streaming, fixture.list[0].Cancellation = effect, true, sdkaction.CancellationStop
	if effect == sdkaction.EffectDestructive {
		fixture.list[0].Confirmation = pageLaneConfirmation()
	}
	hub, guard, _ := newPipelineGuardHub(t, fixture, nil)
	provider := &pageStreamProvider{pipelineGuardProvider: guard, run: run, stops: make(chan string, 4), stopTakes: 0}
	host, ok := hub.host.(diagnosticHost)
	require.True(t, ok)
	host.source.Provider = provider
	hub.host = host
	records := usePipelineGuardRecorder(t, hub)
	hub.SetBroker(NewBroker(pipelineConsentApprover(func(context.Context, access.Confirmation) (bool, error) { return approve(), nil })))
	service, windows := twoWindowService(t, pageStreamController{wailsController: nil, hub: hub})
	return service, records, provider, windows
}

func yes() bool { return true }

// pageStreamIntent is a request that asks for something else for each n.
func pageStreamIntent(t *testing.T, n int) string {
	t.Helper()
	return pageLaneRequestJSON(t, func(r *resourcev2.ActionRequest) {
		r.Input = resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{"name": {Kind: "string", String: strconv.Itoa(n)}}}
	})
}

// untilEnd is a plugin whose run is ready at once and ends well when end is closed.
func untilEnd(end <-chan struct{}) func(context.Context, chan<- actionStreamEvent) error {
	return func(ctx context.Context, out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		select {
		case <-end:
			out <- actionStreamEvent{Type: sdkaction.EventComplete}
		case <-ctx.Done():
		}
		return ctx.Err()
	}
}

func requireOneState(t *testing.T, records *hostactivity.Service, state string) {
	t.Helper()
	require.Eventually(t, func() bool {
		all := records.Snapshot().Records
		return len(all) == 1 && all[0].Task.State == state
	}, 5*time.Second, time.Millisecond, "the record never became %s", state)
}

// The question of a page's run of a streaming action says that a page of the plugin asks, as the unary run's does.
func TestTheQuestionOfAPagesStreamSaysWhosePageAsks(t *testing.T) {
	end := make(chan struct{})
	close(end)
	service, records, _, windows := pageStreamFixture(t, sdkaction.EffectDestructive, yes, untilEnd(end))
	controller, ok := service.controller.(pageStreamController)
	require.True(t, ok)
	asked := make(chan string, 1)
	controller.hub.SetBroker(NewBroker(pipelineConsentApprover(func(_ context.Context, question access.Confirmation) (bool, error) {
		asked <- question.PageOf
		return true, nil
	})))
	_, err := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
	require.NoError(t, err)
	require.Equal(t, "p1", <-asked)
	requireOneState(t, records, "succeeded")
}

// A page's run of a streaming action is answered when the plugin is ready. The work goes on without the page, and its record ends by the plugin's word.
func TestRunLaneAnswersAStreamAtReadyAndItsRecordEndsByThePluginsWord(t *testing.T) {
	for state, last := range map[string]actionStreamEvent{
		"succeeded": {Type: sdkaction.EventComplete},
		"failed":    {Type: sdkaction.EventError, Error: &resourcev2.ResourceOperationError{Code: "CONFLICT", Message: "The object changed."}},
	} {
		t.Run(state, func(t *testing.T) {
			finish := make(chan struct{})
			service, records, _, windows := pageStreamFixture(t, sdkaction.EffectDestructive, yes, func(ctx context.Context, out chan<- actionStreamEvent) error {
				out <- actionStreamEvent{Type: sdkaction.EventReady}
				select {
				case <-finish:
					out <- last
				case <-ctx.Done():
				}
				return ctx.Err()
			})
			page, leave := context.WithCancel(windows[0])
			result, err := service.Run(page, "p1", laneRun, pageLaneRequestJSON(t, nil))
			require.NoError(t, err)
			require.Equal(t, valueKindNull, result.Value.Kind)
			require.Equal(t, records.Snapshot().Records[0].ID, result.ActivityID)
			leave()
			requireOneState(t, records, "running")
			require.Empty(t, records.Snapshot().Records[0].FinishedAt)
			close(finish)
			requireOneState(t, records, state)
		})
	}
}

// A run holds its place in the window's count until it is ready, not until it ends.
func TestRunLaneGivesThePlaceOfAStreamBackAtReady(t *testing.T) {
	service, records, _, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(ctx context.Context, out chan<- actionStreamEvent) error {
		out <- actionStreamEvent{Type: sdkaction.EventReady}
		<-ctx.Done()
		return ctx.Err()
	})
	for i := range actionPageRunQuota + 1 {
		_, err := service.Run(windows[0], "p1", laneRun, pageStreamIntent(t, i))
		require.NoError(t, err)
	}
	require.Len(t, records.Snapshot().Records, actionPageRunQuota+1)
}

// A decline starts nothing, is a refusal before dispatch, and is remembered, as it is for a finite run.
func TestRunLaneDeclineStartsNoStream(t *testing.T) {
	var asked atomic.Int32
	service, records, provider, windows := pageStreamFixture(t, sdkaction.EffectDestructive, func() bool { asked.Add(1); return false }, nil)
	for range 2 {
		_, err := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
		refusal := requireActionBindingFailure(t, err)
		require.Equal(t, actionDeclinedCode, refusal.Code)
		require.True(t, refusal.NotDispatched)
	}
	require.EqualValues(t, 1, asked.Load())
	require.Zero(t, provider.dispatches.Load())
	requireOneState(t, records, string(sdkaction.OutcomeDenied))
}

// Until the plugin is ready the page's call is the run: a page that stops it stops the work, and a plugin that refuses answers the page.
func TestRunLaneStreamBeforeReadyIsThePagesCall(t *testing.T) {
	t.Run("the page stops it", func(t *testing.T) {
		started, stopped := make(chan struct{}), make(chan struct{})
		service, records, provider, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(ctx context.Context, _ chan<- actionStreamEvent) error {
			close(started)
			<-ctx.Done()
			close(stopped)
			return ctx.Err()
		})
		page, leave := context.WithCancel(windows[0])
		go func() { <-started; leave() }()
		_, err := service.Run(page, "p1", laneRun, pageLaneRequestJSON(t, nil))
		require.Equal(t, "CANCELLED", requireActionBindingFailure(t, err).Code)
		<-stopped
		requireOneState(t, records, string(sdkaction.OutcomeUnknown))
		require.Equal(t, records.Snapshot().Records[0].ID, <-provider.stops, "the plugin was asked to stop, and not only left")
	})
	t.Run("the host waits too long", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var provider *pageStreamProvider
			service, _, made, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(context.Context, chan<- actionStreamEvent) error {
				<-provider.stops
				return resourcev2.NewError("CANCELLED", "The action was cancelled.")
			})
			provider, made.stopTakes = made, time.Second // The run ends first.
			_, err := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
			require.Equal(t, "TIMEOUT", requireActionBindingFailure(t, err).Code, "nobody cancelled it, though the plugin was asked to stop")
			time.Sleep(2 * provider.stopTakes) // The plugin's answer to the stop comes after the page's.
		})
	})
	t.Run("the plugin refuses", func(t *testing.T) {
		service, records, _, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(context.Context, chan<- actionStreamEvent) error {
			return resourcev2.NewError("CONFLICT", "The object changed.")
		})
		_, err := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
		refusal := requireActionBindingFailure(t, err)
		require.Equal(t, "CONFLICT", refusal.Code)
		require.False(t, refusal.NotDispatched, "it reached the plugin")
		requireOneState(t, records, string(sdkaction.OutcomeFailed))
	})
}

// A streaming read leaves no record, so a page could never learn how it ended.
func TestPageLanesRefuseAStreamThatReads(t *testing.T) {
	service, records, provider, windows := pageStreamFixture(t, sdkaction.EffectRead, yes, nil)
	for _, lane := range []string{laneRun, laneRead} {
		_, err := service.Run(windows[0], "p1", lane, pageLaneRequestJSON(t, nil))
		refusal := requireActionBindingFailure(t, err)
		require.Equal(t, "UNSUPPORTED", refusal.Code)
		require.True(t, refusal.NotDispatched)
	}
	require.Zero(t, provider.dispatches.Load())
	require.Empty(t, records.Snapshot().Records)
}

// The same intent of one page is one run: a call that comes while it goes on, or whose answer nobody could hear, is answered with it.
func TestRunLaneDoesNotStartTheSameIntentTwice(t *testing.T) {
	t.Run("while it goes on, and at the same time", func(t *testing.T) {
		end := make(chan struct{})
		service, records, provider, windows := pageStreamFixture(t, sdkaction.EffectDestructive, yes, untilEnd(end))
		ids := make([]string, 3)
		var calls sync.WaitGroup
		for i := range ids {
			calls.Go(func() {
				result, err := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
				assert.NoError(t, err)
				ids[i] = result.ActivityID
			})
		}
		calls.Wait()
		require.Len(t, records.Snapshot().Records, 1)
		require.EqualValues(t, 1, provider.dispatches.Load())
		id := records.Snapshot().Records[0].ID
		require.Equal(t, []string{id, id, id}, ids)

		// Other input, and the same input from another window, are other intents.
		_, err := service.Run(windows[0], "p1", laneRun, pageStreamIntent(t, 1))
		require.NoError(t, err)
		_, err = service.Run(windows[1], "p1", laneRun, pageLaneRequestJSON(t, nil))
		require.NoError(t, err)
		require.EqualValues(t, 3, provider.dispatches.Load())

		// It ended and its answer was heard: asking again is a new run.
		close(end)
		require.Eventually(t, func() bool {
			result, runErr := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
			return runErr == nil && result.ActivityID != id
		}, 5*time.Second, time.Millisecond)
	})

	t.Run("after an answer that nobody heard", func(t *testing.T) {
		streams := &pageStreams{mu: sync.Mutex{}, held: nil}
		now := time.Unix(1_000_000, 0)
		owner, key := pageStreamOwner{plugin: "p1"}, pageDeclineKey{place: "one"}
		run, first, err := streams.enter(owner, key, now)
		require.NoError(t, err)
		require.True(t, first)
		streams.end(run, now)
		streams.started(run, "id-1", false, now)

		again, first, err := streams.enter(owner, key, now.Add(pageDeclineMemory-time.Second))
		require.NoError(t, err)
		require.False(t, first)
		require.Equal(t, "id-1", again.id)
		streams.heard(again)
		_, first, err = streams.enter(owner, key, now)
		require.NoError(t, err)
		require.True(t, first, "it was told once, so the next press is a new run")
	})
}

// answerWhen is a person who answers each question once ready is closed.
func answerWhen(ready <-chan struct{}, approve bool, asked *atomic.Int32) pipelineConsentApprover {
	return func(ctx context.Context, _ access.Confirmation) (bool, error) {
		asked.Add(1)
		select {
		case <-ready:
			return approve, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

// Calls that wait for the same run take its answer when it does not start: the person is asked once, and the plugin is sent it once.
// Only when the caller they waited for has left does one of them start its own.
func TestRunLaneGivesWaitingCallsTheAnswerOfTheFirst(t *testing.T) {
	for name, test := range map[string]struct {
		approve, leaves   bool
		code              string
		asked, dispatched int32
	}{
		"the person declines":     {approve: false, leaves: false, code: actionDeclinedCode, asked: 1, dispatched: 0},
		"the plugin refuses":      {approve: true, leaves: false, code: "CONFLICT", asked: 1, dispatched: 1},
		"the first caller leaves": {approve: true, leaves: true, code: "CONFLICT", asked: 2, dispatched: 1},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var asked atomic.Int32
				answer := make(chan struct{})
				service, _, provider, windows := pageStreamFixture(t, sdkaction.EffectDestructive, yes, func(context.Context, chan<- actionStreamEvent) error {
					return resourcev2.NewError("CONFLICT", "The release is locked.")
				})
				controller, ok := service.controller.(pageStreamController)
				require.True(t, ok)
				controller.hub.SetBroker(NewBroker(answerWhen(answer, test.approve, &asked)))
				first, leave := context.WithCancel(windows[0])
				defer leave()
				errs := make([]error, 3)
				var calls sync.WaitGroup
				for i, ctx := range []context.Context{first, windows[0], windows[0]} {
					calls.Go(func() { _, errs[i] = service.Run(ctx, "p1", laneRun, pageLaneRequestJSON(t, nil)) })
					synctest.Wait()
				}
				require.EqualValues(t, 1, asked.Load())
				if test.leaves {
					leave()
					synctest.Wait()
				}
				close(answer)
				calls.Wait()
				for _, err := range errs[1:] {
					refusal := requireActionBindingFailure(t, err)
					require.Equal(t, test.code, refusal.Code)
					require.Equal(t, test.dispatched == 0, refusal.NotDispatched)
				}
				require.Equal(t, test.asked, asked.Load())
				require.Equal(t, test.dispatched, provider.dispatches.Load())
			})
		})
	}
}

// A caller that leaves is not held by a plugin that does not answer the request to stop.
func TestRunLaneWaitsOnlyAWhileForTheStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		service, _, provider, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, func(ctx context.Context, _ chan<- actionStreamEvent) error {
			<-ctx.Done()
			return ctx.Err()
		})
		provider.stopTakes = time.Hour
		page, leave := context.WithTimeout(windows[0], time.Second)
		defer leave()
		start := time.Now()
		_, err := service.Run(page, "p1", laneRun, pageLaneRequestJSON(t, nil))
		require.Error(t, err)
		require.Equal(t, time.Second+streamStopGrace, time.Since(start))
		time.Sleep(provider.stopTakes) // The plugin answers long after.
	})
}

// A caller that leaves as its run becomes ready is answered with the run: the host does not say that a run that goes on was cancelled.
func TestRunLaneAnswersAStartedRunToACallerThatLeft(t *testing.T) {
	service, _, provider, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, untilEnd(nil))
	page, leave := context.WithCancel(windows[0])
	controller, ok := service.controller.(pageStreamController)
	require.True(t, ok)
	now := controller.hub.registry.now
	controller.hub.registry.now = func() time.Time {
		if provider.dispatches.Load() == 1 {
			leave() // The hub reads its clock once the run was started, and not between the send and that.
		}
		return now()
	}
	result, err := service.Run(page, "p1", laneRun, pageLaneRequestJSON(t, nil))
	require.Error(t, page.Err())
	require.NoError(t, err)
	require.NotEmpty(t, result.ActivityID)
}

// The runs of one plugin's pages that go on are bounded, so that they cannot take every stream of their window. The refusal comes before anything is asked,
// recorded or sent. A run that ended gives its place back.
func TestRunLaneBoundsTheStreamsThatGoOn(t *testing.T) {
	end := make(chan struct{})
	service, records, provider, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, untilEnd(end))
	for i := range pageStreamQuota {
		_, err := service.Run(windows[0], "p1", laneRun, pageStreamIntent(t, i))
		require.NoError(t, err)
	}
	_, err := service.Run(windows[0], "p1", laneRun, pageStreamIntent(t, pageStreamQuota))
	refusal := requireActionBindingFailure(t, err)
	require.Equal(t, "RESOURCE_LIMIT", refusal.Code)
	require.Equal(t, pageStreamsFullText, refusal.Detail)
	require.True(t, refusal.NotDispatched)
	require.Len(t, records.Snapshot().Records, pageStreamQuota)
	require.EqualValues(t, pageStreamQuota, provider.dispatches.Load())

	_, err = service.Run(windows[1], "p1", laneRun, pageStreamIntent(t, 0))
	require.NoError(t, err, "another window has its own places")

	close(end)
	require.Eventually(t, func() bool {
		_, err = service.Run(windows[0], "p1", laneRun, pageStreamIntent(t, pageStreamQuota+1))
		return err == nil
	}, 5*time.Second, time.Millisecond)
}

// The window that started a page's run can stop it from Activity after the page was answered.
func TestAPagesRunCanBeStoppedFromActivity(t *testing.T) {
	service, records, provider, windows := pageStreamFixture(t, sdkaction.EffectWrite, yes, untilEnd(nil))
	result, err := service.Run(windows[0], "p1", laneRun, pageLaneRequestJSON(t, nil))
	require.NoError(t, err)
	front := hostactivity.FrontendService{Service: records, Realm: service.windows}
	_, err = front.RequestCancellation(windows[0], result.ActivityID)
	require.NoError(t, err)
	require.Equal(t, result.ActivityID, <-provider.stops)
}

// Only a page's run goes the way of its descriptor. Every other finite call of a streaming action is refused.
func TestAFiniteCallOfAStreamingActionIsRefused(t *testing.T) {
	fixture := newRegistryFixture(t, 1, 1)
	fixture.list[0].Effect, fixture.list[0].Streaming = sdkaction.EffectWrite, true
	hub, provider, ctx := newPipelineGuardHub(t, fixture, nil)
	usePipelineGuardRecorder(t, hub)
	_, err := hub.Action(ctx, pipelineGuardPlugin, pipelineGuardRequest(fixture))
	requirePipelineCode(t, err, "UNSUPPORTED")
	require.Zero(t, provider.dispatches.Load())
}
