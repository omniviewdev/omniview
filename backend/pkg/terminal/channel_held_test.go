//go:build !windows

package terminal

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// WHAT A PAGE THAT STOPS ACKNOWLEDGING IS SENT (#698 item 22).
//
// The page credits the host only for what its reader parsed, so a page that parses slower than the shell writes, or does not parse at
// all (a hidden tab whose emulator does not drain), holds back its own credit. The question is whether the host's stall release, which
// lets the SHELL go past a page that made no progress, also lets the SENDER go past the window: it does not. The stall frees the pump
// (the shell's reads into the ring, which overwrites its oldest bytes and says so in a gap); what is handed to the stream is cut to
// the credit (creditLeft), from the first acknowledgement on. So the bytes the page holds, sent and not acknowledged, never exceed
// ChannelInflightBytes, whatever the number of stall releases, and the page's backlog (held output) is bounded by the same window.

// A page that acknowledged once (of nothing, as the feed does when its stream is ready) and then takes frames and acknowledges only a
// little, round after round, through several stall releases while the shell writes several rings: at every round the page was
// handed exactly the window plus what it acknowledged, and never a byte more, so that what it holds unparsed is never more than the
// window.
func TestAPageThatStopsAcknowledgingIsNeverSentPastTheWindowAcrossStallReleases(t *testing.T) {
	m, _ := newChannelManager(t, smallChannel)
	clock := withFakeClock(m)
	hold := newGate(t)
	info := m.startChannel(t, countingScript(-1, hold), Options{})
	s := m.chanOf(t, info)
	f := newFakeChannel(t)
	page := m.attachOn(t, f, info.Cap, nil, 0)
	ready := page.waitReady()
	require.Zero(t, ready.Start)

	// The first acknowledgement, of nothing, turns the window on; the child starts only once the host has taken it.
	require.Eventually(t, func() bool { return f.recvWaiting() == 1 }, settle, time.Millisecond, "the host is not waiting for the page's next frame")
	before := f.recvCalls()
	page.ack(0)
	require.Eventually(t, func() bool { return f.recvCalls() > before }, settle, time.Millisecond, "the host never took the first acknowledgement")
	hold.release(t)

	window := uint64(m.channel.inflight)
	ring := uint64(m.channel.ring)
	// What the page was handed of output: a gap moves its offset and is not output, so the bytes are counted frame by frame.
	delivered := func() uint64 {
		var n uint64
		for _, seg := range page.state().segs {
			n += uint64(len(seg.data))
		}
		return n
	}
	var acked uint64
	// Each stall release lets the shell go until the sender has sent the page the gap that says what the ring overwrote: that is
	// progress, the page is alive again, and the pump waits again until the next stall. So a release is one advance of the clock past
	// the stall; it is made again until the host counts the release, because the sender's stamp of the gap's progress may come after
	// an advance (an advance that finds nobody waiting is harmless: it only makes the page idler).
	acks := []uint64{0, 4096, 1, 17000, 513, 20000}
	const cycles = 4
	waitSenderParked(t, f)
	for round := range cycles * len(acks) {
		ack := acks[round%len(acks)]
		page.waitBytes(int(window + acked))
		releases := s.channelStats().stallReleases
		waitHost(t, s, page, "the stall never let the shell go", func(st channelStats) bool {
			if st.stallReleases > releases {
				return true
			}
			clock.Advance(m.channel.stall) // the page made no progress for the stall: the shell is let go
			return false
		})
		guarded(t, "past-the-window", func() {
			assert.LessOrEqual(t, delivered(), window+acked, "round %d: the page was handed more than the window and what it acknowledged after the stall let the shell go", round)
			assert.Equal(t, window+acked, delivered(), "round %d: and it was handed all of that", round)
		})
		if ack > 0 {
			page.ack(uint32(ack))
			acked += ack
		}
	}

	// How much the shell wrote is a count and not a time: the writer is driven, a release at a time, until it has written more than
	// four rings, and only then is the precondition checked. (How much it writes between two releases depends on the load: a run
	// under load wrote 3.9 rings in the 24 releases above.)
	waitHost(t, s, page, "the shell never wrote more than four rings", func(st channelStats) bool {
		if st.end > 4*ring {
			return true
		}
		clock.Advance(m.channel.stall)
		return false
	})
	stats := s.channelStats()
	assert.GreaterOrEqual(t, stats.stallReleases, uint64(cycles*len(acks)), "the shell was let go once for each round")
	assert.Greater(t, stats.end, 4*ring, "and wrote more than four rings, so that the ring overwrote")
	t.Logf("shell wrote %d bytes (%.1f rings), let go %d times, ring overwrote %d; page handed %d, acknowledged %d, window %d", stats.end, float64(stats.end)/float64(ring), stats.stallReleases, stats.overwritten, delivered(), acked, window)
	guarded(t, "past-the-window", func() {
		assert.LessOrEqual(t, stats.sentBytes-stats.acked, window, "what the host counts as handed and not acknowledged is within the window")
	})
	require.NoError(t, m.CloseChannel(info.Cap))
}
