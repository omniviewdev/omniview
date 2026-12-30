package telemetry

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// missPings sends n pings that nobody answers.
func (h *heartbeatHarness) missPings(t *testing.T, n int) []Ping {
	t.Helper()
	pings := make([]Ping, 0, n)
	for range n {
		h.advance(HeartbeatInterval)
		pings = append(pings, h.ping(t))
	}
	return pings
}

func TestHeartbeatThreeMissesWhileVisibleAreOneUnresponsiveEpisode(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	// The first tick has no earlier ping to miss; the misses count from the second tick on, so
	// the page is unresponsive at the fourth tick, 15 s after the first ping.
	h.missPings(t, 3)
	assert.Zero(t, h.unresponsive.Load(), "two misses are not enough")
	h.missPings(t, 1)
	assert.EqualValues(t, 1, h.unresponsive.Load())

	// A page that stays quiet is the same episode.
	h.missPings(t, 4)
	assert.EqualValues(t, 1, h.unresponsive.Load(), "one event for an episode")
}

func TestHeartbeatAnswerEndsAnEpisodeAndResetsTheCount(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	pings := h.missPings(t, 4)
	assert.EqualValues(t, 1, h.unresponsive.Load())

	// The late pong of an old ping is an answer: the page is alive.
	h.hb.Pong(pings[0].Seq, true)
	// Two misses after the answer are not three.
	h.missPings(t, 2)
	assert.EqualValues(t, 1, h.unresponsive.Load())
	// A new quiet spell fires again, once.
	h.missPings(t, 2)
	assert.EqualValues(t, 2, h.unresponsive.Load(), "a new episode")
}

func TestHeartbeatPromptPongsNeverMiss(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	for range 10 {
		h.advance(HeartbeatInterval)
		p := h.ping(t)
		h.hb.Pong(p.Seq, true)
	}
	assert.Zero(t, h.unresponsive.Load())
}

func TestHeartbeatHiddenPageNeverCountsAsUnresponsive(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)

	// The page answers once, hidden; Linux keeps pinging a hidden window and the webview
	// throttles it, so a quiet hidden page is not an episode.
	h.advance(HeartbeatInterval)
	p := h.ping(t)
	h.hb.Pong(p.Seq, false)
	h.missPings(t, 8)
	assert.Zero(t, h.unresponsive.Load())

	// It is again when the page says it is visible and then goes quiet.
	h.advance(HeartbeatInterval)
	p = h.ping(t)
	h.hb.Pong(p.Seq, true)
	h.missPings(t, 4)
	assert.EqualValues(t, 1, h.unresponsive.Load())
}

func TestHeartbeatHidingTheWindowEndsTheEpisode(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	h.missPings(t, 3)

	// The window goes away and comes back: the count starts again.
	h.hb.SetVisible(false)
	h.hb.SetVisible(true)
	h.missPings(t, 3)
	assert.Zero(t, h.unresponsive.Load())
	h.missPings(t, 1)
	assert.EqualValues(t, 1, h.unresponsive.Load())
}

func TestHeartbeatLevelOffStopsDetection(t *testing.T) {
	h := newHeartbeatHarness(t)
	h.running(t)
	h.missPings(t, 2)
	h.hb.SetLevel(privacy.LevelOff)
	assert.False(t, h.hb.Running())
	h.hb.SetLevel(privacy.LevelLocal)
	h.missPings(t, 3)
	assert.Zero(t, h.unresponsive.Load())
}
