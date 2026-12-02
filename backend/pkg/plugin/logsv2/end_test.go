package logsv2

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// A session always ends for its window with a cause. The plugin says how a session ends when it can; when the plugin stops or its stream breaks it cannot, so the host says it: a cause and a message, after every line
// the plugin did send, and then the session leaves the index.

type theEnd struct {
	cause   string
	message string
}

// endsOf is the ends the window was told of one session.
func endsOf(t *testing.T, events []emitted, session string) []theEnd {
	t.Helper()
	var ends []theEnd
	for _, payload := range eventPayloads(events, session) {
		var event struct {
			Type    string `json:"type"`
			Cause   string `json:"cause"`
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal([]byte(payload), &event), payload)
		if event.Type == "ended" {
			ends = append(ends, theEnd{cause: event.Cause, message: event.Message})
		}
	}
	return ends
}

// sinkOf is the sink of a session of the index.
func (h *host) sinkOf(id string) *windowSink {
	h.t.Helper()
	h.ctrl.mu.RLock()
	defer h.ctrl.mu.RUnlock()
	s, ok := h.ctrl.sessions[id]
	require.True(h.t, ok)
	sink, ok := s.sink.(*windowSink)
	require.True(h.t, ok, "the sink of a session of a window")
	return sink
}

// awaitEnded returns the events once the window was told that the session ended.
func (h *host) awaitEnded(session string) []emitted {
	h.t.Helper()
	return h.window.await(h.t, "the end of the session "+session, func(e []emitted) bool { return len(endsOf(h.t, e, session)) > 0 })
}

func TestWhenAPluginStopsEverySessionOfItIsEndedWithItsCauseAndLeavesTheIndex(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	h.startOther("other-plugin")
	first, second := h.create(), h.create()
	theirs := h.createIn("other-plugin", testConnection)
	// The first session holds lines that the window was not sent yet.
	h.provider.send(batchOf(first, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "held")))
	h.provider.settle()

	require.NoError(t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))

	h.awaitEnded(first)
	events := h.awaitEnded(second)
	assert.Equal(t, []string{"lines", "ended"}, kindsOf(t, events, first), "the end comes after the lines that were held for the window")
	assert.Equal(t, []string{"held"}, textsOf(linesOf(t, events, first)))
	assert.Equal(t, []string{"ended"}, kindsOf(t, events, second))
	for _, id := range []string{first, second} {
		assert.Equal(t, []theEnd{{cause: "plugin-stopped", message: "The plugin stopped."}}, endsOf(t, events, id), "the SDK cannot tell the window the plugin stopped, so the host does")
		assert.False(t, h.indexed(id), "the session of a plugin that stopped is out of the index")
	}
	assert.True(t, h.indexed(theirs), "the sessions of another plugin are not touched")
	assert.Empty(t, endsOf(t, events, theirs))
	assert.Zero(t, h.clock.pending(), "the interval of the lines that were held is stopped")
}

func TestAPluginIsRetiredTheSameWayWhenItShutsDownAndWhenTheServiceDoes(t *testing.T) {
	for name, retire := range map[string]func(h *host){
		"shutdown": func(h *host) {
			require.NoError(t, h.ctrl.OnPluginShutdown(testPlugin, config.PluginMeta{ID: testPlugin}))
		},
		"service": func(h *host) { require.NoError(t, h.ctrl.ServiceShutdown()) },
		"restart": func(h *host) { h.startPlugin() },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHost(t)
			h.startPlugin()
			id := h.create()

			retire(h)

			events := h.awaitEnded(id)
			assert.Equal(t, []theEnd{{cause: "plugin-stopped", message: "The plugin stopped."}}, endsOf(t, events, id))
			assert.False(t, h.indexed(id))
		})
	}
}

func TestASessionThatEndedByItselfIsNotToldToEndAgainWhenItsPluginStops(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	sink := h.sinkOf(id)
	h.provider.send(eventOf(id, sdklogs.Event{Type: sdklogs.EventSessionEnded, Cause: sdklogs.EndCompleted, Message: "done"}))
	h.provider.settle()
	h.awaitEnded(id)

	require.NoError(t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))

	// The sink ended with the plugin's own end, so its sender is gone: anything the stop queued for it would stay queued.
	sink.mu.Lock()
	queued := len(sink.queue)
	sink.mu.Unlock()
	assert.Zero(t, queued, "the window is told once")
	assert.Equal(t, []theEnd{{cause: "completed", message: "done"}}, endsOf(t, h.window.all(), id), "and with the cause the plugin gave")
	assert.False(t, h.indexed(id))
}

func TestWhenTheStreamOfAPluginBreaksEverySessionOfItEndsAsAConnectionLost(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	otherProvider := h.startOther("other-plugin")
	first, second := h.create(), h.create()
	theirs := h.createIn("other-plugin", testConnection)
	h.provider.send(batchOf(first, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "held")))
	h.provider.settle()

	h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke"))

	h.awaitEnded(first)
	events := h.awaitEnded(second)
	assert.Equal(t, []string{"lines", "ended"}, kindsOf(t, events, first))
	for _, id := range []string{first, second} {
		assert.Equal(t, []theEnd{{cause: "connection-lost", message: "The connection to the plugin was lost."}}, endsOf(t, events, id))
		assert.False(t, h.indexed(id))
	}
	assert.True(t, h.indexed(theirs), "the stream of another plugin did not break")
	otherProvider.send(batchOf(theirs, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "still here")))
	h.clock.awaitTimers(t, 2) // the interval of the line that is held, and the one that opens the broken stream again
	h.clock.Advance(flushAfter)
	h.window.await(t, "the line of the other plugin", func(e []emitted) bool { return len(textsOf(linesOf(t, e, theirs))) == 1 })
}

func TestAStreamThatClosesWithoutAnErrorWhileThePluginRunsEndsItsSessionsAsAConnectionLost(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()

	h.provider.endStream()

	events := h.awaitEnded(id)
	assert.Equal(t, []theEnd{{cause: "connection-lost", message: "The connection to the plugin was lost."}}, endsOf(t, events, id))
	assert.False(t, h.indexed(id))
}

func TestAPluginWhoseStreamIsDownTakesNoSessionAndOpensItAgainWithGrowingDelays(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke"))
	h.awaitEnded(id)
	h.clock.awaitTimers(t, 1)

	_, err := h.ctrl.CreateSession(h.ctx(), testPlugin, testConnection, sdklogs.CreateSessionOptions{})
	assert.Equal(t, "CONNECTION_ERROR", resourcev2.ErrorCode(err), "a session of a plugin that can no longer send a line is not made: it would never show one")
	assert.Empty(t, h.provider.callsOf("CloseSession"))
	assert.Len(t, h.provider.callsOf("CreateSession"), 1, "the plugin is not asked to create it")
	assert.False(t, h.ctrl.HasPlugin(testPlugin), "a plugin that cannot send a line is not one that logs can be read from")
	plugins, listErr := h.ctrl.ListPlugins()
	require.NoError(t, listErr)
	assert.Empty(t, plugins)
	assert.True(t, h.provider.streamEnded(), "the broken stream is released")
	assert.True(t, h.provider.inputClosed(), "with its input")

	// The stream is asked for again after 1, 2, 4 ... seconds, and never after more than 30, for as long as the provider refuses it.
	h.provider.streamErr = resourcev2.NewError("CONNECTION_ERROR", "the plugin is not there")
	attempts := h.provider.streamAttempts()
	for _, seconds := range []int{1, 2, 4, 8, 16, 30, 30} {
		delay := time.Duration(seconds) * time.Second
		h.clock.Advance(delay - time.Millisecond)
		assert.Equal(t, attempts, h.provider.streamAttempts(), "no attempt before %s", delay)
		h.clock.Advance(time.Millisecond)
		attempts++
		assert.Equal(t, attempts, h.provider.streamAttempts(), "an attempt after %s", delay)
		h.clock.awaitTimers(t, 1)
		assert.False(t, h.ctrl.HasPlugin(testPlugin))
	}

	h.provider.streamErr = nil
	h.clock.Advance(30 * time.Second)

	assert.True(t, h.ctrl.HasPlugin(testPlugin), "a plugin whose stream opened again is served again")
	assert.Equal(t, 2, h.provider.streamsOpened())
	assert.Zero(t, h.clock.pending(), "nothing is asked for again once the stream is open")
	again := h.create()
	assert.True(t, h.indexed(again))
	h.provider.send(batchOf(again, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "back")))
	h.provider.settle()
	h.clock.awaitTimers(t, 1)
	h.clock.Advance(flushAfter)
	h.window.await(t, "the line of the new stream", func(e []emitted) bool { return len(textsOf(linesOf(t, e, again))) == 1 })
}

func TestAPluginRetiredWhileItsStreamIsDownIsNotOpenedAgain(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	h.provider.breakStream(resourcev2.NewError("CONNECTION_ERROR", "the stream broke"))
	h.awaitEnded(id)
	h.clock.awaitTimers(t, 1)
	attempts := h.provider.streamAttempts()

	require.NoError(t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))

	assert.Zero(t, h.clock.pending(), "the timer that would open the stream is stopped")
	h.clock.Advance(time.Hour)
	assert.Equal(t, attempts, h.provider.streamAttempts())
	assert.False(t, h.ctrl.HasPlugin(testPlugin))
	h.startPlugin()
	assert.True(t, h.indexed(h.create()), "a plugin that started again takes sessions")
}

func TestThePluginIsStoppedEvenWhenTheWindowDoesNotTakeWhatItIsSent(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "one")))
	h.provider.settle()
	release := h.window.holdBack()

	// The stop does not wait for the window: a window that is stuck does not hold a plugin's lifecycle.
	require.NoError(t, h.ctrl.OnPluginStop(testPlugin, config.PluginMeta{ID: testPlugin}))
	assert.False(t, h.ctrl.HasPlugin(testPlugin))
	assert.False(t, h.indexed(id))
	h.window.awaitHeld(t, 1)
	release()

	events := h.awaitEnded(id)
	assert.Equal(t, []string{"lines", "ended"}, kindsOf(t, events, id))
}

func TestTheHostLetsGoOfASessionBeforeItAsksThePluginToCloseItAndTheWindowIsToldNothingOfIt(t *testing.T) {
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	h.provider.send(batchOf(id, []sdklogs.SourceEntry{entry(1, "a", false)}, line(1, "held")))
	h.provider.settle()
	var indexedWhenAsked bool
	h.provider.closeSession = func(_ *sdktypes.PluginContext, closing string) error {
		indexedWhenAsked = h.indexed(closing)
		// The SDK ends a session it is asked to close with an ended event on the stream, before CloseSession returns. Whether that event is sent to the window must not depend on how fast the host is.
		h.provider.send(eventOf(closing, sdklogs.Event{Type: sdklogs.EventSessionEnded, Cause: sdklogs.EndClosed}))
		h.provider.settle()
		return nil
	}

	require.NoError(t, h.ctrl.CloseSession(h.ctx(), testPlugin, testConnection, id))

	assert.False(t, indexedWhenAsked, "the host forgets the session before it asks the plugin to close it: nothing the plugin says in between is the window's")
	h.clock.Advance(time.Hour)
	assert.Empty(t, h.window.all(), "the window asked for the close, so it is told no end, and the lines that were held for it are not sent")
}

func TestTheCloseOfASessionIsGivenAtLeastTheTimeTheSDKsManagerWaitsForTheSession(t *testing.T) {
	// The manager waits up to 10 s for the goroutines of a session before its CloseSession returns: a close that gives up sooner fails although it happened.
	h := newHost(t)
	h.startPlugin()
	id := h.create()
	var allowed time.Duration
	h.provider.closeSession = func(pc *sdktypes.PluginContext, _ string) error {
		deadline, bounded := pc.Context.Deadline()
		require.True(h.t, bounded, "the close is bounded")
		allowed = time.Until(deadline)
		return nil
	}

	require.NoError(t, h.ctrl.CloseSession(h.ctx(), testPlugin, testConnection, id))

	assert.Greater(t, allowed, sdkCloseWait)
}
