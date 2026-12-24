package logsv2

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	logging "github.com/omniviewdev/plugin-sdk/log"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogsv1 "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// A headless read is a session that the host's own consumers (the MCP relay) read to its end: a finite session on the plugin's one stream, answered in the output shape of contract v1's headless read, that no window names
// and no window is told of. The plugin here is the fake provider: it sends the frames a test writes, so that the order in which a frame and the reply to the creation reach the host is the test's. Where the host
// has to agree with what the SDK really sends (headless_sdk_test.go), the plugin is the SDK's own manager.

// aHeadlessRequest is what the relay asks for: the workload of the host's plugin, by its reference, on its route.
func aHeadlessRequest() HeadlessRequest {
	reference, route := aReference(), resourcev2.AccessRoute{Connection: testConnection}
	return HeadlessRequest{ResourceKey: "workload", ResourceID: "w1", Reference: &reference, Route: &route}
}

// admission is a reference that the native admission was asked to admit.
type admission struct {
	operation string
	plugin    string
	route     resourcev2.AccessRoute
	reference resourcev2.ResourceReference
}

// nativeAdmission is the admission the host binds to a headless read: it lets every reference through with a context that says it was admitted, and writes down what it was asked.
type nativeAdmission struct {
	mu    sync.Mutex
	asked []admission
}

func (a *nativeAdmission) admit(
	ctx context.Context, operation, plugin string, route resourcev2.AccessRoute, reference resourcev2.ResourceReference,
) (context.Context, error) {
	a.mu.Lock()
	a.asked = append(a.asked, admission{operation: operation, plugin: plugin, route: route, reference: reference})
	a.mu.Unlock()
	return context.WithValue(ctx, admittedKey{}, "admitted"), nil
}

func (a *nativeAdmission) all() []admission {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.asked)
}

// admitting binds that admission to the controller. The admission of a window is bound too, and fails the test when it is used: a read of the host's own is not admitted as a window.
func (h *host) admitting() *nativeAdmission {
	h.t.Helper()
	native := &nativeAdmission{}
	h.ctrl.SetReferenceAdmitter(native.admit)
	h.ctrl.SetUIReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
		h.t.Error("a headless read was admitted as a window")
		return ctx, resourcev2.NewError("FORBIDDEN", "The admission of a window is not the host's own.")
	})
	return native
}

// answers makes the plugin of the host reply to a creation with the frames it sent before the reply: the first lines of a source can reach the host before the reply does.
func (h *host) answers(frames func(session string) []sdklogs.StreamOutput) {
	h.t.Helper()
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		for _, frame := range frames(opts.SessionID) {
			h.provider.send(frame)
		}
		h.provider.settle()
		return &sdklogs.Session{ID: opts.SessionID, Options: opts.Options, Status: sdklogs.SessionActive}, nil
	}
}

func ended(session string, cause sdklogs.EndCause) sdklogs.StreamOutput {
	return eventOf(session, sdklogs.Event{Type: sdklogs.EventSessionEnded, Cause: cause, Message: "PLUGIN-TEXT the plugin's own words."})
}

func completed(session string) sdklogs.StreamOutput { return ended(session, sdklogs.EndCompleted) }

func failedSource(session, id, code string) sdklogs.StreamOutput {
	return eventOf(session, sdklogs.Event{Type: sdklogs.EventSourceState, Source: sdklogs.SourceInfo{
		Ref: sdklogs.SourceRef{ID: id}, Kind: "container", Label: id, State: sdklogs.StateFailed, Selected: true,
		FailureCode: code, FailureMessage: "PLUGIN-TEXT secret token=hunter2",
	}})
}

// failedLine is the line the SDK writes for a source that failed.
func failedLine(n uint32, text string) sdklogs.LogLine {
	marker := line(n, text)
	marker.Level, marker.Origin = sdklogs.LogLevelError, sdklogs.LogLineOriginSystem
	return marker
}

// reads is a headless read of the host's plugin as the relay makes it. The bound on the time it has is the failure of a test, a read that never ends, and never an outcome.
func (h *host) reads(request HeadlessRequest) (*hostlogs.HeadlessResult, error) {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(h.t.Context(), awaitLimit)
	defer cancel()
	return h.ctrl.ReadResourceLogs(ctx, testPlugin, request)
}

// readsLines starts the plugin and reads a session whose source "a" says the lines and then ends.
func (h *host) readsLines(request HeadlessRequest, texts ...string) (*hostlogs.HeadlessResult, error) {
	h.t.Helper()
	h.startPlugin()
	h.admitting()
	h.answers(func(id string) []sdklogs.StreamOutput {
		lines := make([]sdklogs.LogLine, len(texts))
		for i, text := range texts {
			lines[i] = line(1, text)
		}
		return []sdklogs.StreamOutput{batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, lines...), completed(id)}
	})
	return h.reads(request)
}

type readOutcome struct {
	result *hostlogs.HeadlessResult
	err    error
}

// reading is a read that goes on in the background while a test plays the plugin. created tells the ID of each session the plugin is asked to create.
type reading struct {
	t       *testing.T
	over    chan readOutcome
	created <-chan string
}

func (h *host) startsReading(ctx context.Context, request HeadlessRequest, created <-chan string) *reading {
	h.t.Helper()
	r := &reading{t: h.t, over: make(chan readOutcome, 1), created: created}
	go func() {
		result, err := h.ctrl.ReadResourceLogs(ctx, testPlugin, request)
		r.over <- readOutcome{result: result, err: err}
	}()
	return r
}

// holdsOpen makes the plugin reply to a creation and send nothing more: the session goes on. The ID of each session it creates is told on the channel that is returned.
func (h *host) holdsOpen() <-chan string {
	h.t.Helper()
	created := make(chan string, 4)
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		created <- opts.SessionID
		return &sdklogs.Session{ID: opts.SessionID, Options: opts.Options, Status: sdklogs.SessionActive}, nil
	}
	return created
}

// session is the ID of the next session the plugin was asked to create. A read that ends first is the failure of the test, and so is the bound, which is never an outcome.
func (r *reading) session() string {
	r.t.Helper()
	select {
	case id := <-r.created:
		return id
	case done := <-r.over:
		r.t.Fatalf("the read ended (%v) before the plugin was asked to create a session", done.err)
	case <-time.After(awaitLimit):
		r.t.Fatal("the plugin was not asked to create a session")
	}
	return ""
}

// outcome waits for the read to be over. The bound is the failure of a test and never an outcome.
func (r *reading) outcome() readOutcome {
	r.t.Helper()
	select {
	case o := <-r.over:
		return o
	case <-time.After(awaitLimit):
		r.t.Fatal("the read did not end")
	}
	return readOutcome{}
}

// going says that the read has not returned. A test asks it once it has settled what the host was sent, so that a read that was to return has: it can miss a read that returns too soon, and never fails a correct one.
func (r *reading) going() bool {
	select {
	case o := <-r.over:
		r.over <- o
		return false
	default:
		return true
	}
}

// createdWith is the options of the one session the plugin was asked to create.
func (h *host) createdWith() sdklogs.CreateSessionOptions {
	h.t.Helper()
	calls := h.provider.callsOf("CreateSession")
	require.Len(h.t, calls, 1)
	opts, ok := calls[0].arg.(sdklogs.CreateSessionOptions)
	require.True(h.t, ok)
	return opts
}

// assertClosed checks that the plugin was asked once to close the session, with a context that the end of the read's caller did not reach and that is bounded, and that the controller does not hold the session.
func (h *host) assertClosed(session string) {
	h.t.Helper()
	h.assertClosedWithTimers(session, 0)
}

// assertClosedWithTimers is assertClosed for a host that keeps timers of its own besides the time of the read: the one that opens a broken stream again.
func (h *host) assertClosedWithTimers(session string, timers int) {
	h.t.Helper()
	closed := h.provider.callsOf("CloseSession")
	require.Len(h.t, closed, 1, "the plugin is asked to close the session of a read, whatever became of it")
	assert.Equal(h.t, session, closed[0].session)
	assert.Equal(h.t, testConnection, closed[0].connection, "the close names the connection of the route")
	require.NoError(h.t, closed[0].ctxErr, "the close is not cancelled with the read it cleans up")
	deadline, bounded := closed[0].ctx.Deadline()
	assert.True(h.t, bounded, "the close is bounded")
	assert.LessOrEqual(h.t, time.Until(deadline), cleanupTimeout)
	assert.Greater(h.t, time.Until(deadline), sdkCloseWait, "the close is given the time the SDK's manager waits for the session")
	assert.Equal(h.t, "admitted", closed[0].ctx.Value(admittedKey{}), "the close keeps the identity of the caller")
	assert.False(h.t, h.indexed(session), "the session leaves the index")
	assert.Equal(h.t, timers, h.clock.pending(), "the time of the read is stopped with it")
}

func contentsOf(result *hostlogs.HeadlessResult) []string {
	texts := make([]string, 0, len(result.Lines))
	for _, l := range result.Lines {
		texts = append(texts, l.Content)
	}
	return texts
}

// ================================ The request ================================ //

func TestAHeadlessReadNeedsItsReferenceAndItsRouteBeforeAnythingIsAdmitted(t *testing.T) {
	for name, mutate := range map[string]func(*HeadlessRequest){
		"no reference": func(r *HeadlessRequest) { r.Reference = nil },
		"no route":     func(r *HeadlessRequest) { r.Route = nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			native := h.admitting()
			request := aHeadlessRequest()
			mutate(&request)

			result, err := h.reads(request)

			assert.Nil(t, result)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.Empty(t, native.all(), "a request the host cannot read is not admitted")
			assert.Empty(t, h.provider.callsOf("CreateSession"))
		})
	}
}

func TestATailOutsideOneToFiveThousandLinesIsRefusedBeforeAnythingIsAdmitted(t *testing.T) {
	for _, tail := range []int64{-1, 5001, math.MaxInt64} {
		t.Run(strconv.FormatInt(tail, 10), func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			native := h.admitting()
			request := aHeadlessRequest()
			request.TailLines = tail

			result, err := h.reads(request)

			assert.Nil(t, result)
			assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err))
			assert.Empty(t, native.all())
			assert.Empty(t, h.provider.callsOf("CreateSession"))
		})
	}
}

func TestTheTailOfAReadIsTheTailBudgetOfASessionThatDoesNotFollowAndAsksForNoReplayMarkers(t *testing.T) {
	// No tail is 200 lines, and 1 and 5000 are the least and the most that may be asked for.
	for asked, want := range map[int64]int64{0: 200, 1: 1, 37: 37, 5000: 5000} {
		t.Run(strconv.FormatInt(asked, 10), func(t *testing.T) {
			h := newHost(t)
			request := aHeadlessRequest()
			request.TailLines = asked
			_, err := h.readsLines(request)
			require.NoError(t, err)

			opts := h.createdWith()

			assert.Equal(t, want, opts.Options.TailBudget)
			assert.False(t, opts.Options.Follow, "a read is finite")
			assert.False(t, opts.Options.ReplayMarkers, "no window is behind a headless read to ask for replay markers")
			assert.Nil(t, opts.Options.SinceTime)
			assert.False(t, opts.Options.Previous)
			assert.Equal(t, sdklogs.DefaultSelection(), opts.Selection, "a read with no target reads the default sources")
			assert.Zero(t, opts.Limit, "the plugin's own limit of streamed sources")
		})
	}
}

func TestAReadCreatesOneSessionOfTheResourceByItsReferenceAndRouteUnderAnIDOfItsOwn(t *testing.T) {
	h := newHost(t)
	request := aHeadlessRequest()
	data := resourcev2.Value{Kind: "string", String: "the resource as the caller saw it"}
	request.ResourceData = &data
	_, err := h.readsLines(request)
	require.NoError(t, err)

	opts := h.createdWith()

	_, parseErr := uuid.Parse(opts.SessionID)
	require.NoError(t, parseErr, "the host makes the ID of a read: no window chose one")
	reference, route := aReference(), resourcev2.AccessRoute{Connection: testConnection}
	assert.Equal(t, []sdklogs.SourceOrigin{{
		ResourceKey: "workload", ResourceID: "w1", ResourceData: &data, Reference: &reference, Route: &route,
	}}, opts.Origins)
	calls := h.provider.callsOf("CreateSession")
	assert.Equal(t, testConnection, calls[0].connection, "the call carries the connection of the route")
	assert.Equal(t, opts.SessionID, calls[0].session)
}

func TestATargetSelectsTheSourcesWhoseDimensionHasItsValue(t *testing.T) {
	h := newHost(t)
	h.provider.resources = workloadResources()
	request := aHeadlessRequest()
	request.Target = "api"
	_, err := h.readsLines(request)
	require.NoError(t, err)

	opts := h.createdWith()

	// One rule for each dimension the resource declares: a source is read when its pod or its container is the target. Rules are alternatives. None is bound to the default sources: a target that names a container
	// the default rule leaves out is the one the caller wants.
	assert.Equal(t, sdklogs.SourceSelection{Rules: []sdklogs.SourceRule{
		{Where: []sdklogs.DimensionFilter{{Key: "pod", Values: []string{"api"}}}},
		{Where: []sdklogs.DimensionFilter{{Key: "container", Values: []string{"api"}}}},
	}}, opts.Selection)
}

func TestATargetOfAResourceWithNoDimensionsIsRefusedAsIsOneOfAResourceThePluginDoesNotSupport(t *testing.T) {
	for name, c := range map[string]struct {
		resources []sdklogs.ResourceInfo
		want      string
	}{
		"no dimensions": {[]sdklogs.ResourceInfo{{Resource: "workload"}}, "INVALID_REQUEST"},
		"no resource":   {[]sdklogs.ResourceInfo{{Resource: "another", Dimensions: []sdklogs.SourceDimension{{Key: "pod", Label: "Pod"}}}}, "UNSUPPORTED"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.provider.resources = c.resources
			h.startPlugin()
			h.admitting()
			request := aHeadlessRequest()
			request.Target = "api"

			result, err := h.reads(request)

			assert.Nil(t, result)
			assert.Equal(t, c.want, resourcev2.ErrorCode(err))
			assert.Empty(t, h.provider.callsOf("CreateSession"), "a target that no source can have is not sent to the plugin")
		})
	}
}

// ================================ Admission and the plugin ================================ //

func TestAReadIsAdmittedAsTheNativeLogLaneAndTheAdmittedContextIsTheOnePluginAndCloseAreCalledWith(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	native := h.admitting()
	h.answers(func(id string) []sdklogs.StreamOutput { return []sdklogs.StreamOutput{completed(id)} })

	_, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	assert.Equal(t, []admission{{
		operation: "logs.CreateSession", plugin: testPlugin, route: resourcev2.AccessRoute{Connection: testConnection}, reference: aReference(),
	}}, native.all(), "the operation of a log session, the one the authorisation policy is written for")
	calls := h.provider.callsOf("CreateSession")
	require.Len(t, calls, 1)
	assert.Equal(t, "admitted", calls[0].ctx.Value(admittedKey{}), "the plugin is called as the caller the host admitted")
	h.assertClosed(h.createdWith().SessionID)
}

func TestAReadWithNoNativeAdmissionBoundIsUnsupportedAndARefusedAdmissionEndsItBeforeThePluginIsCalled(t *testing.T) {
	t.Run("none bound", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()

		result, err := h.reads(aHeadlessRequest())

		assert.Nil(t, result)
		assert.Equal(t, "UNSUPPORTED", resourcev2.ErrorCode(err))
		assert.Empty(t, h.provider.callsOf("CreateSession"))
	})
	t.Run("refused", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()
		refusal := resourcev2.NewError("FORBIDDEN", "No.")
		h.ctrl.SetReferenceAdmitter(func(ctx context.Context, _, _ string, _ resourcev2.AccessRoute, _ resourcev2.ResourceReference) (context.Context, error) {
			return ctx, refusal
		})

		result, err := h.reads(aHeadlessRequest())

		assert.Nil(t, result)
		assert.Same(t, refusal, err)
		assert.Empty(t, h.provider.callsOf("CreateSession"))
		assert.Empty(t, h.provider.callsOf("CloseSession"), "nothing was made that needs closing")
		assert.Empty(t, h.ctrl.sessions)
	})
}

func TestAReadOfAPluginTheControllerDoesNotHoldIsNotFoundOnceTheCallerIsAdmitted(t *testing.T) {
	h := newHost(t)
	native := h.admitting()

	result, err := h.reads(aHeadlessRequest())

	assert.Nil(t, result)
	var app *apperror.AppError
	require.ErrorAs(t, err, &app)
	assert.Equal(t, apperror.TypePluginNotFound, app.Type)
	assert.Len(t, native.all(), 1, "the caller is admitted before anything is said of the plugin")
}

func TestAReadOfAPluginWhoseStreamIsDownIsRefusedAsACreationIs(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	h.create()
	h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke"))
	h.window.await(t, "the end of the session", func(e []emitted) bool { return len(e) == 1 })

	result, err := h.reads(aHeadlessRequest())

	assert.Nil(t, result)
	assert.Equal(t, "CONNECTION_ERROR", resourcev2.ErrorCode(err), "a read of a plugin that can no longer send a line would never show one")
	assert.Len(t, h.provider.callsOf("CreateSession"), 1, "the plugin is asked to create the window's session only")
}

// ================================ The lines ================================ //

func TestTheLinesOfAReadAreContractV1LinesWithTheStringIDAndLabelsOfTheirSource(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	var session string
	h.answers(func(id string) []sdklogs.StreamOutput {
		session = id
		previous := line(2, "b1")
		previous.Level, previous.Origin = sdklogs.LogLevelError, sdklogs.LogLineOriginPrevious
		marker := line(1, "restarted")
		marker.TimestampMicros, marker.Level, marker.Origin = 0, sdklogs.LogLevelWarn, sdklogs.LogLineOriginSystem
		return []sdklogs.StreamOutput{
			batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false), entry(2, "b", false)}, line(1, "a1"), previous, marker),
			batchOf(id, nil, line(2, "b2")),
			completed(id),
		}
	})

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	a, b := map[string]string{"pod": "a", "container": "main"}, map[string]string{"pod": "b", "container": "main"}
	assert.Equal(t, []sdklogsv1.LogLine{
		{SessionID: session, SourceID: "a", Labels: a, Timestamp: time.UnixMicro(1_764_000_000_000_001).UTC(), Content: "a1", Origin: sdklogsv1.LogLineOriginCurrent, Level: sdklogsv1.LogLevelInfo},
		{SessionID: session, SourceID: "b", Labels: b, Timestamp: time.UnixMicro(1_764_000_000_000_002).UTC(), Content: "b1", Origin: sdklogsv1.LogLineOriginPrevious, Level: sdklogsv1.LogLevelError},
		{SessionID: session, SourceID: "a", Labels: a, Timestamp: time.Time{}, Content: "restarted", Origin: sdklogsv1.LogLineOriginSystem, Level: sdklogsv1.LogLevelWarn},
		{SessionID: session, SourceID: "b", Labels: b, Timestamp: time.UnixMicro(1_764_000_000_000_002).UTC(), Content: "b2", Origin: sdklogsv1.LogLineOriginCurrent, Level: sdklogsv1.LogLevelInfo},
	}, result.Lines, "the lines keep the order the plugin sent them in, and a line that has no time has the zero time")
	assert.False(t, result.Truncated)
	assert.True(t, result.SourceMayBeTruncated, "the plugin's sources apply their own tail")
}

func TestTheJSONOfAReadIsTheOneOfContractV1(t *testing.T) {
	h := newHost(t)
	result, err := h.readsLines(aHeadlessRequest(), "a1")
	require.NoError(t, err)

	encoded, marshalErr := json.Marshal(result)

	require.NoError(t, marshalErr)
	assert.JSONEq(t, fmt.Sprintf(`{
		"lines": [{
			"session_id": %q, "source_id": "a", "labels": {"container": "main", "pod": "a"},
			"timestamp": %q, "content": "a1", "origin": 0, "level": 3
		}],
		"truncated": false,
		"source_may_be_truncated": true
	}`, h.createdWith().SessionID, time.UnixMicro(1_764_000_000_000_001).UTC().Format(time.RFC3339Nano)), string(encoded))
}

func TestTheLevelAndTheOriginOfALineAreTheOnesOfContractV1(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	levels := []struct {
		level sdklogs.LogLevel
		want  sdklogsv1.LogLevel
	}{
		{sdklogs.LogLevelUnspecified, sdklogsv1.LogLevelUnspecified}, {sdklogs.LogLevelTrace, sdklogsv1.LogLevelTrace},
		{sdklogs.LogLevelDebug, sdklogsv1.LogLevelDebug}, {sdklogs.LogLevelInfo, sdklogsv1.LogLevelInfo},
		{sdklogs.LogLevelWarn, sdklogsv1.LogLevelWarn}, {sdklogs.LogLevelError, sdklogsv1.LogLevelError},
		{sdklogs.LogLevelFatal, sdklogsv1.LogLevelFatal},
		{sdklogs.LogLevel(42), sdklogsv1.LogLevelUnspecified}, // a level that a newer plugin sends
	}
	origins := []struct {
		origin sdklogs.LogLineOrigin
		want   sdklogsv1.LogLineOrigin
	}{
		// Contract v1 has no origin of "none": a line that the plugin said nothing of is one of the source's instance.
		{sdklogs.LogLineOriginUnspecified, sdklogsv1.LogLineOriginCurrent}, {sdklogs.LogLineOriginCurrent, sdklogsv1.LogLineOriginCurrent},
		{sdklogs.LogLineOriginPrevious, sdklogsv1.LogLineOriginPrevious}, {sdklogs.LogLineOriginSystem, sdklogsv1.LogLineOriginSystem},
		{sdklogs.LogLineOrigin(42), sdklogsv1.LogLineOriginCurrent},
	}
	h.answers(func(id string) []sdklogs.StreamOutput {
		var lines []sdklogs.LogLine
		for _, c := range levels {
			l := line(1, "level")
			l.Level = c.level
			lines = append(lines, l)
		}
		for _, c := range origins {
			l := line(1, "origin")
			l.Origin = c.origin
			lines = append(lines, l)
		}
		return []sdklogs.StreamOutput{batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, lines...), completed(id)}
	})

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	require.Len(t, result.Lines, len(levels)+len(origins))
	for i, c := range levels {
		assert.Equal(t, c.want, result.Lines[i].Level, "level %d", c.level)
	}
	for i, c := range origins {
		assert.Equal(t, c.want, result.Lines[len(levels)+i].Origin, "origin %d", c.origin)
	}
}

func TestALineOfASourceNoBatchDescribedIsNotInTheReadAndIsToldOnce(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	h.answers(func(id string) []sdklogs.StreamOutput {
		return []sdklogs.StreamOutput{
			batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "ok"), line(9, "mystery"), line(0, "zero"), line(9, "again")),
			completed(id),
		}
	})

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	assert.Equal(t, []string{"ok"}, contentsOf(result), "a line that the read could not name a source for is not in it")
	warnings := 0
	for _, record := range h.logged.Records() {
		if record.Level == logging.LevelWarn && strings.Contains(record.Message, "undescribed") {
			warnings++
			for _, field := range record.Fields {
				assert.NotContains(t, fmt.Sprint(field.Value), "mystery", "the log says which source, never what the line said")
			}
		}
	}
	assert.Equal(t, 1, warnings, "the plugin's mistake is told once for a read, not once for each line")
}

// ================================ The end ================================ //

func TestTheReadWaitsForTheEndOfTheSessionAndEndsWithItKeepingWhatCameBefore(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	read := h.startsReading(t.Context(), aHeadlessRequest(), h.holdsOpen())
	id := read.session()

	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "first")))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionReady}))
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSummary, Summary: sdklogs.Summary{Limit: 20, Ceiling: 100, Revision: 1}}))
	h.provider.settle()
	assert.True(t, read.going(), "a session that has not ended is still being read: lines, readiness and counts are not its end")
	h.provider.send(batchOf(id, nil, line(1, "second")))
	h.provider.send(completed(id))
	h.provider.settle()

	done := read.outcome()
	require.NoError(t, done.err)
	assert.Equal(t, []string{"first", "second"}, contentsOf(done.result))
	assert.False(t, done.result.Truncated)
	h.assertClosed(id)
}

func TestWhatThePluginSentAfterTheEndOfTheSessionIsNotInTheRead(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	// The three frames reach the host before the reply to the creation does, so that the read is over, with the lines before the end, when it starts to wait.
	h.answers(func(id string) []sdklogs.StreamOutput {
		return []sdklogs.StreamOutput{
			batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "all of it")),
			completed(id),
			batchOf(id, nil, line(1, "after the end")),
		}
	})

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	assert.Equal(t, []string{"all of it"}, contentsOf(result))
	h.assertClosed(h.createdWith().SessionID)
}

func TestASessionThatSaidNothingIsAnEmptyReadAndNotAnError(t *testing.T) {
	h := newHost(t)

	result, err := h.readsLines(aHeadlessRequest())

	require.NoError(t, err)
	assert.Empty(t, result.Lines)
	assert.False(t, result.Truncated)
	assert.True(t, result.SourceMayBeTruncated)
}

func TestASessionThatDidNotCompleteIsNotAReadThatSucceededAndItsErrorNeverCarriesThePluginsWords(t *testing.T) {
	for name, c := range map[string]struct {
		cause sdklogs.EndCause
		want  string
	}{
		"the plugin ended it as failed":           {sdklogs.EndFailed, "INTERNAL"},
		"the plugin closed it":                    {sdklogs.EndClosed, "INTERNAL"},
		"a cause this host does not know":         {sdklogs.EndCause(42), "INTERNAL"},
		"the plugin says it is stopping":          {sdklogs.EndPluginStopped, "CONNECTION_ERROR"},
		"the plugin says the connection was lost": {sdklogs.EndConnectionLost, "CONNECTION_ERROR"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			h.admitting()
			h.answers(func(id string) []sdklogs.StreamOutput {
				return []sdklogs.StreamOutput{batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "partial")), ended(id, c.cause)}
			})

			result, err := h.reads(aHeadlessRequest())

			assert.Nil(t, result, "a read that did not complete is not a partial answer")
			assert.Equal(t, c.want, resourcev2.ErrorCode(err))
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "PLUGIN-TEXT")
			h.assertClosed(h.createdWith().SessionID)
		})
	}
}

func TestAPluginThatStopsOrStartsAgainOrWhoseStreamBreaksWhileItsLogsAreReadEndsTheReadAsAConnectionError(t *testing.T) {
	for name, interrupt := range map[string]func(h *host){
		"it stops": func(h *host) {
			require.NoError(h.t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))
		},
		"it starts again":   func(h *host) { h.startPlugin() },
		"its stream breaks": func(h *host) { h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke")) },
	} {
		// A stream that broke is opened again: its timer runs beside the time of the read, which is stopped.
		timers := 0
		if name == "its stream breaks" {
			timers = 1
		}
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			h.admitting()
			read := h.startsReading(t.Context(), aHeadlessRequest(), h.holdsOpen())
			id := read.session()
			h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "held")))
			h.provider.settle()

			interrupt(h)

			done := read.outcome()
			assert.Nil(t, done.result)
			assert.Equal(t, "CONNECTION_ERROR", resourcev2.ErrorCode(done.err))
			h.assertClosedWithTimers(id, timers)
		})
	}
}

// ================================ The bounds ================================ //

func TestALineOverTheTailLeavesTheOldestOutAndTheReadEndsWithItsSession(t *testing.T) {
	t.Run("one line more than the tail", func(t *testing.T) {
		h := newHost(t)
		request := aHeadlessRequest()
		request.TailLines = 2
		h.startPlugin()
		h.admitting()
		h.answers(func(id string) []sdklogs.StreamOutput {
			// The lines of one source have one time here, so that the oldest is the one that came first. The read goes on to the end of the session: the lines that come last may be the newest.
			return []sdklogs.StreamOutput{
				batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "1"), line(1, "2"), line(1, "3"), line(1, "4")), completed(id),
			}
		})

		result, err := h.reads(request)

		require.NoError(t, err)
		assert.Equal(t, []string{"3", "4"}, contentsOf(result), "the tail is the newest lines, and the ones that were left out are the oldest")
		assert.True(t, result.Truncated)
		assert.True(t, result.SourceMayBeTruncated)
		h.assertClosed(h.createdWith().SessionID)
	})
	t.Run("exactly the tail", func(t *testing.T) {
		h := newHost(t)
		request := aHeadlessRequest()
		request.TailLines = 2

		result, err := h.readsLines(request, "1", "2")

		require.NoError(t, err)
		assert.Equal(t, []string{"1", "2"}, contentsOf(result))
		assert.False(t, result.Truncated, "a session that ran out of lines at the tail is not evidence of lines that were left out")
	})
}

// at is a line of a source with a time, in microseconds.
func at(n uint32, text string, micros int64) sdklogs.LogLine {
	l := line(n, text)
	l.TimestampMicros = micros
	return l
}

// untimed is a line of a source with no time.
func untimed(n uint32, text string) sdklogs.LogLine { return at(n, text, 0) }

// readsFrames reads the host's plugin with a tail, the plugin sending the frames it is given and then ending the session.
func (h *host) readsFrames(tail int64, lines ...sdklogs.LogLine) (*hostlogs.HeadlessResult, error) {
	h.t.Helper()
	request := aHeadlessRequest()
	request.TailLines = tail
	h.startPlugin()
	h.admitting()
	h.answers(func(id string) []sdklogs.StreamOutput {
		return []sdklogs.StreamOutput{batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false), entry(2, "b", false)}, lines...), completed(id)}
	})
	return h.reads(request)
}

func TestTheLinesAReadKeepsAreTheNewestByTimeWhateverTheOrderTheyArrivedIn(t *testing.T) {
	h := newHost(t)

	// Source a sends all its lines, and then source b sends its own, some of which are older than the lines of a and some newer.
	result, err := h.readsFrames(3, at(1, "a1", 10), at(1, "a2", 20), at(1, "a3", 30), at(2, "b1", 15), at(2, "b2", 25), at(2, "b3", 35))

	require.NoError(t, err)
	assert.Equal(t, []string{"a3", "b2", "b3"}, contentsOf(result), "the newest three, in the order they arrived: a line is not kept for having come first")
	assert.True(t, result.Truncated)
}

func TestALineWithNoTimeIsAsOldAsTheLineBeforeItInItsSource(t *testing.T) {
	h := newHost(t)

	result, err := h.readsFrames(2, at(1, "a1", 10), untimed(1, "a2"), at(1, "a3", 30))

	require.NoError(t, err)
	assert.Equal(t, []string{"a2", "a3"}, contentsOf(result), "a2 came after a1, as the one before it in its source: it is not the oldest for having no time")
}

func TestLinesWithNoTimeAtAllAreLeftOutByArrival(t *testing.T) {
	h := newHost(t)

	result, err := h.readsFrames(2, untimed(1, "a1"), untimed(2, "b1"), untimed(1, "a2"), untimed(2, "b2"))

	require.NoError(t, err)
	assert.Equal(t, []string{"a2", "b2"}, contentsOf(result), "the lines that came last are the newest when no line says when it was written")
	assert.True(t, result.Truncated)
}

func TestALineThatAloneIsOverTheBoundOnBytesIsLeftOutAndTheLinesAroundItAreKept(t *testing.T) {
	cost := lineCost(t)
	h := newHost(t)
	h.ctrl.limits.headlessBytes = 2 * cost

	result, err := h.readsLines(aHeadlessRequest(), "aa", strings.Repeat("x", 3*cost), "bb")

	require.NoError(t, err)
	assert.Equal(t, []string{"aa", "bb"}, contentsOf(result), "a line that cannot fit however much is left out does not end the read, or take the lines that were kept with it")
	assert.True(t, result.Truncated)
}

// lineCost is what a line of two characters costs against the bound of a read on bytes: its JSON and a byte for the comma between lines.
func lineCost(t *testing.T) int {
	t.Helper()
	probe := newHost(t)
	first, err := probe.readsLines(aHeadlessRequest(), "aa")
	require.NoError(t, err)
	require.Len(t, first.Lines, 1)
	encoded, marshalErr := json.Marshal(first.Lines[0])
	require.NoError(t, marshalErr)
	return len(encoded) + 1
}

func TestTheJSONOfTheLinesOfAReadNeverPassesItsBoundOfOneMebibyteLessItsEnvelope(t *testing.T) {
	assert.Equal(t, (1<<20)-128, defaultLimits().headlessBytes, "the bound of contract v1's headless read, which its consumers were written against")

	// The lines here are of one size, which the first read tells, and of one time: the oldest is the one that came first.
	cost := lineCost(t)

	for name, c := range map[string]struct {
		bound     int
		want      []string
		truncated bool
		produced  []string
	}{
		"three lines fit exactly":                 {bound: 3 * cost, want: []string{"aa", "bb", "cc"}, truncated: false, produced: []string{"aa", "bb", "cc"}},
		"a byte less and the oldest is left out":  {bound: 3*cost - 1, want: []string{"bb", "cc"}, truncated: true, produced: []string{"aa", "bb", "cc"}},
		"a byte less than two and only one stays": {bound: 2*cost - 1, want: []string{"cc"}, truncated: true, produced: []string{"aa", "bb", "cc"}},
		"a line that alone is over the bound":     {bound: cost - 1, want: nil, truncated: true, produced: []string{"aa"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.ctrl.limits.headlessBytes = c.bound

			read, readErr := h.readsLines(aHeadlessRequest(), c.produced...)

			require.NoError(t, readErr)
			assert.Equal(t, c.want, append([]string(nil), contentsOf(read)...))
			assert.Equal(t, c.truncated, read.Truncated)
			total := 0
			for _, l := range read.Lines {
				raw, rawErr := json.Marshal(l)
				require.NoError(t, rawErr)
				total += len(raw) + 1
			}
			assert.LessOrEqual(t, total, c.bound)
		})
	}
}

func TestAReadThatTheSessionDoesNotEndInThirtySecondsOfTheControllersClockTimesOut(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	read := h.startsReading(t.Context(), aHeadlessRequest(), h.holdsOpen())
	id := read.session()
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "slow")))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)

	h.clock.Advance(30*time.Second - time.Nanosecond)
	assert.True(t, read.going(), "the clock has not reached the time of the read")
	h.clock.Advance(time.Nanosecond)

	done := read.outcome()
	assert.Nil(t, done.result, "a read that timed out is not a partial answer")
	assert.Equal(t, "TIMEOUT", resourcev2.ErrorCode(done.err))
	h.assertClosed(id)
}

func TestAPluginThatDoesNotAnswerTheCreationInTimeIsCutShortByTheSameTimeout(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	started := make(chan string, 1)
	h.provider.create = func(pc *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		started <- opts.SessionID
		<-pc.Context.Done()
		return nil, pc.Context.Err()
	}
	read := h.startsReading(t.Context(), aHeadlessRequest(), started)
	id := read.session()
	h.clock.awaitTimers(t, 1)

	h.clock.Advance(30 * time.Second)

	done := read.outcome()
	assert.Nil(t, done.result)
	assert.Equal(t, "TIMEOUT", resourcev2.ErrorCode(done.err), "the error says the time ran out, not that the call was cancelled")
	h.assertClosed(id)
}

func TestACallerThatGivesUpEndsTheReadAndItsSessionIsStillClosed(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	ctx, cancel := context.WithCancel(t.Context())
	read := h.startsReading(ctx, aHeadlessRequest(), h.holdsOpen())
	id := read.session()

	cancel()

	done := read.outcome()
	assert.Nil(t, done.result)
	require.ErrorIs(t, done.err, context.Canceled)
	h.assertClosed(id)
}

// ================================ A source that failed ================================ //

func TestASourceThatFailedAndGaveNoOutputGivesItsErrorClassAndNeverItsWords(t *testing.T) {
	for name, c := range map[string]struct{ code, want string }{
		"a class of the contract":         {"FORBIDDEN", "FORBIDDEN"},
		"another class of the contract":   {"NOT_FOUND", "NOT_FOUND"},
		"a class this host does not know": {"WEIRD_CLASS", "INTERNAL"},
		"no class":                        {"", "INTERNAL"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			h.admitting()
			h.answers(func(id string) []sdklogs.StreamOutput {
				// What the SDK sends for a source that failed: the line that says so, its state, and the end of a session that ran out of work.
				return []sdklogs.StreamOutput{
					batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, failedLine(1, "failed: "+c.code+": PLUGIN-TEXT secret token=hunter2")),
					failedSource(id, "a", c.code),
					completed(id),
				}
			})

			result, err := h.reads(aHeadlessRequest())

			assert.Nil(t, result, "the line that says a source failed is not output")
			assert.Equal(t, c.want, resourcev2.ErrorCode(err))
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "PLUGIN-TEXT")
			assert.NotContains(t, err.Error(), "hunter2")
		})
	}
}

func TestASourceThatFailedDoesNotTakeTheOutputOfTheOthersAway(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	h.answers(func(id string) []sdklogs.StreamOutput {
		return []sdklogs.StreamOutput{
			batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false), entry(2, "b", false)},
				failedLine(1, "failed: FORBIDDEN: Access to the logs of the source was denied."), line(2, "b says this")),
			failedSource(id, "a", "FORBIDDEN"),
			completed(id),
		}
	})

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	assert.Equal(t, []string{"failed: FORBIDDEN: Access to the logs of the source was denied.", "b says this"}, contentsOf(result),
		"the output of the sources that did not fail is the read, and the line that says one failed is in it")
}

// ================================ The session ================================ //

func TestTheSessionIsClosedAtThePluginWhateverTheReadMadeOfItAndTheCloseOutlivesTheCaller(t *testing.T) {
	t.Run("the plugin refuses the creation", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()
		h.admitting()
		h.provider.create = func(*sdktypes.PluginContext, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
			return nil, resourcev2.NewError("FORBIDDEN", "PLUGIN-TEXT secret token=hunter2")
		}

		result, err := h.reads(aHeadlessRequest())

		assert.Nil(t, result)
		assert.Equal(t, "FORBIDDEN", resourcev2.ErrorCode(err), "the caller is told the class of what the plugin said")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "PLUGIN-TEXT", "and none of its words: an agent may read the error")
		assert.NotContains(t, err.Error(), "hunter2")
		h.assertClosed(h.createdWith().SessionID) // the reply may have been lost after the plugin made the session
	})
	for name, reply := range map[string]func(opts sdklogs.CreateSessionOptions) *sdklogs.Session{
		"the plugin answers for another session": func(sdklogs.CreateSessionOptions) *sdklogs.Session { return &sdklogs.Session{ID: uuid.NewString()} },
		"the plugin answers with no session":     func(sdklogs.CreateSessionOptions) *sdklogs.Session { return nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			h.admitting()
			h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
				return reply(opts), nil
			}

			result, err := h.reads(aHeadlessRequest())

			assert.Nil(t, result)
			assert.Equal(t, "PROVIDER_ERROR", resourcev2.ErrorCode(err))
			h.assertClosed(h.createdWith().SessionID)
		})
	}
}

func TestAnErrorOfTheCreationOfAReadIsTheClassOfTheFailureWithATextOfTheHostsOwn(t *testing.T) {
	for name, c := range map[string]struct {
		failure error
		want    string
	}{
		"a class of the contract":         {resourcev2.NewError("NOT_FOUND", "PLUGIN-TEXT the pod is gone"), "NOT_FOUND"},
		"another class of the contract":   {resourcev2.NewError("CONNECTION_ERROR", "PLUGIN-TEXT dial tcp 10.0.0.1"), "CONNECTION_ERROR"},
		"a class this host does not know": {resourcev2.NewError("WEIRD_CLASS", "PLUGIN-TEXT"), "INTERNAL"},
		"an error with no class":          {errors.New("PLUGIN-TEXT secret"), "INTERNAL"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			h.admitting()
			h.provider.create = func(*sdktypes.PluginContext, sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
				return nil, c.failure
			}

			result, err := h.reads(aHeadlessRequest())

			assert.Nil(t, result)
			assert.Equal(t, c.want, resourcev2.ErrorCode(err))
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "PLUGIN-TEXT")
			assert.Contains(t, err.Error(), "Log session could not be created.")
		})
	}
}

func TestACallerThatGivesUpWhileThePluginMakesTheSessionIsToldItGaveUpAndNotWhatThePluginSaidOfIt(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	ctx, cancel := context.WithCancel(t.Context())
	h.provider.create = func(pc *sdktypes.PluginContext, _ sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		cancel()
		<-pc.Context.Done()
		return nil, resourcev2.NewError("PROVIDER_ERROR", "PLUGIN-TEXT the request was cancelled")
	}

	result, err := h.ctrl.ReadResourceLogs(ctx, testPlugin, aHeadlessRequest())

	assert.Nil(t, result)
	require.ErrorIs(t, err, context.Canceled, "the caller gave up, and that is what it is told")
	assert.NotContains(t, err.Error(), "PLUGIN-TEXT")
	h.assertClosed(h.createdWith().SessionID)
}

func TestACleanupThatFailsGivesInternalAndNoResultAndNotTheWordsOfTheFailure(t *testing.T) {
	cleanupFails := func(*sdktypes.PluginContext, string) error {
		return resourcev2.NewError("PROVIDER_ERROR", "PLUGIN-TEXT secret native cleanup diagnostic")
	}
	t.Run("the read succeeded", func(t *testing.T) {
		h := newHost(t)
		h.provider.closeSession = cleanupFails

		result, err := h.readsLines(aHeadlessRequest(), "output the caller never gets")

		assert.Nil(t, result, "a session that could not be closed is not a read to rely on")
		assert.Equal(t, "INTERNAL", resourcev2.ErrorCode(err))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cleanup failed")
		assert.NotContains(t, err.Error(), "secret")
		assert.False(t, h.indexed(h.createdWith().SessionID), "the host forgets the session whatever the plugin answered")
		logged := 0
		for _, record := range h.logged.Records() {
			if record.Level == logging.LevelError && strings.Contains(record.Message, "cleanup failed") {
				logged++
			}
		}
		assert.Equal(t, 1, logged, "the failure is in the log, as a class")
	})
	t.Run("the read failed too", func(t *testing.T) {
		h := newHost(t)
		h.startPlugin()
		h.admitting()
		h.answers(func(id string) []sdklogs.StreamOutput {
			return []sdklogs.StreamOutput{ended(id, sdklogs.EndPluginStopped)}
		})
		h.provider.closeSession = cleanupFails

		result, err := h.reads(aHeadlessRequest())

		assert.Nil(t, result)
		assert.Equal(t, "CONNECTION_ERROR", resourcev2.ErrorCode(err), "the failure of the read is the first thing the caller is told")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cleanup failed", "and the failure of the cleanup is not lost")
		assert.NotContains(t, err.Error(), "secret")
	})
	t.Run("the plugin no longer knows the session", func(t *testing.T) {
		h := newHost(t)
		h.provider.closeSession = func(*sdktypes.PluginContext, string) error {
			return resourcev2.NewError("NOT_FOUND", "Log session was not found.")
		}

		result, err := h.readsLines(aHeadlessRequest(), "kept")

		require.NoError(t, err, "a session that is gone is what a close asks for")
		assert.Equal(t, []string{"kept"}, contentsOf(result))
	})
}

func TestAHeadlessSessionIsNotAWindowsToTouchAndNothingIsSentToAWindowForIt(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		id := opts.SessionID
		session := &sdklogs.Session{ID: id, Options: opts.Options, Status: sdklogs.SessionActive}
		h.provider.mu.Lock()
		h.provider.sessions[id] = session
		h.provider.mu.Unlock()
		for _, frame := range []sdklogs.StreamOutput{
			batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "for the read only")),
			eventOf(id, sdklogs.Event{Type: sdklogs.EventSourceState, Source: sdklogs.SourceInfo{Ref: sdklogs.SourceRef{ID: "a"}, State: sdklogs.StateStreaming, Selected: true}}),
			eventOf(id, sdklogs.Event{Type: sdklogs.EventSummary, Summary: sdklogs.Summary{Limit: 20, Ceiling: 100, Revision: 1}}),
			eventOf(id, sdklogs.Event{Type: sdklogs.EventSourceCaughtUp, Ref: sdklogs.SourceRef{ID: "a"}}),
			eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionReady}),
			completed(id),
		} {
			h.provider.send(frame)
		}
		h.provider.settle()

		// While the read is in flight no window can touch the session, however its caller names it, and no line is held for a window: the only time that runs is the read's own.
		ctx := t.Context()
		for _, touch := range []struct {
			name string
			do   func() error
		}{
			{"GetSession", func() error { _, err := h.ctrl.GetSession(ctx, testPlugin, testConnection, id); return err }},
			{"UpdateSelection", func() error {
				_, err := h.ctrl.UpdateSelection(ctx, testPlugin, testConnection, id, sdklogs.DefaultSelection(), 0)
				return err
			}},
			{"ListSources", func() error {
				_, err := h.ctrl.ListSources(ctx, testPlugin, testConnection, id, sdklogs.ListSourcesRequest{})
				return err
			}},
			{"ListFacetValues", func() error {
				_, err := h.ctrl.ListFacetValues(ctx, testPlugin, testConnection, id, sdklogs.FacetValuesRequest{Key: "pod"})
				return err
			}},
			{"CloseSession", func() error { return h.ctrl.CloseSession(ctx, testPlugin, testConnection, id) }},
		} {
			var app *apperror.AppError
			if assert.ErrorAs(t, touch.do(), &app, touch.name) {
				assert.Equal(t, apperror.TypeSessionNotFound, app.Type, touch.name)
			}
		}
		listed, err := h.ctrl.ListSessions(ctx, testPlugin, testConnection)
		require.NoError(t, err)
		assert.Empty(t, listed, "a window does not list the reads of the host")
		assert.Equal(t, 1, h.clock.pending(), "the time of the read is the only time that runs: no line is held for a window")
		return session, nil
	}

	result, err := h.reads(aHeadlessRequest())

	require.NoError(t, err)
	assert.Equal(t, []string{"for the read only"}, contentsOf(result))
	// What a window is sent comes at once or after the interval of its lines. A session of a window that is told after the read shows that nothing was sent for the read before it.
	h.provider.mu.Lock()
	h.provider.create = nil
	h.provider.mu.Unlock()
	window := h.create()
	h.provider.send(batchOf(window, []sdklogs.SourceEntry{entry(1, "w", false)}, line(1, "for the window")))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter)
	events := h.window.await(t, "the line of the window's own session", func(e []emitted) bool { return len(textsOf(linesOf(t, e, window))) == 1 })
	for _, e := range events {
		assert.True(t, strings.HasSuffix(e.topic, window), "the window was told of its own session only, and not of the read: %s", e.topic)
	}
}

func TestTwoReadsAtOnceEachGetTheLinesOfTheirOwnSession(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.admitting()
	type made struct{ session, resource string }
	creating := make(chan made, 2)
	release := make(chan struct{})
	h.provider.create = func(_ *sdktypes.PluginContext, opts sdklogs.CreateSessionOptions) (*sdklogs.Session, error) {
		creating <- made{session: opts.SessionID, resource: opts.Origins[0].ResourceID}
		<-release
		return &sdklogs.Session{ID: opts.SessionID, Options: opts.Options, Status: sdklogs.SessionActive}, nil
	}
	first, second := aHeadlessRequest(), aHeadlessRequest()
	first.ResourceID, second.ResourceID = "first", "second"
	readFirst, readSecond := h.startsReading(t.Context(), first, nil), h.startsReading(t.Context(), second, nil)
	sessions := map[string]string{}
	for range 2 {
		select {
		case m := <-creating:
			sessions[m.resource] = m.session
		case done := <-readFirst.over:
			t.Fatalf("the first read ended (%v) before the plugin was asked to create its session", done.err)
		case done := <-readSecond.over:
			t.Fatalf("the second read ended (%v) before the plugin was asked to create its session", done.err)
		case <-time.After(awaitLimit):
			t.Fatal("a read did not reach the plugin")
		}
	}

	// Both sessions are open at the plugin, and what each says reaches the host before the replies do.
	for resource, id := range sessions {
		h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, resource, false)}, line(1, "line of "+resource)))
		h.provider.send(completed(id))
	}
	h.provider.settle()
	close(release)

	a, b := readFirst.outcome(), readSecond.outcome()
	require.NoError(t, a.err)
	require.NoError(t, b.err)
	assert.Equal(t, []string{"line of first"}, contentsOf(a.result))
	assert.Equal(t, []string{"line of second"}, contentsOf(b.result))
}
