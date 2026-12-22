package desktop_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/signals/hubtest"
	"github.com/omniviewdev/plugin-sdk/pkg/signals"
)

// The goldens are what a window's codec is written from: one session that says every shape a payload has.
func TestThePayloadsMatchTheirGoldens(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		queue, window := bounded(t, 1, 100)
		queue.Limits().BatchRows = 2
		f := &feed{}
		total, selected := 3, 2
		require.True(t, queue.Frame(f.logs(t, 2, ln{0, "one <line> \"quoted\""}, ln{1, "two\tcolumns"})))
		synctest.Wait()
		require.True(t, queue.Frame(f.logs(t, 0, ln{0, "lost"})))
		require.True(t, queue.Report(signals.SessionEvent{Kind: signals.SessionSource, Source: signals.SourceInfo{
			ID: "s0", Kind: "stream", Label: "first", Labels: []signals.Label{{Key: "zone", Value: "a"}}, Default: true,
			State: signals.StateWaiting, WaitingReason: signals.WaitingLimit, Selected: true,
		}}))
		for _, event := range []signals.SessionEvent{
			caughtUp("s0"),
			{Kind: signals.SessionSummary, Summary: signals.Summary{Total: &total, Selected: &selected, Streaming: 1, Limit: 20, Ceiling: 100, Revision: 7}},
			ready,
			{Kind: signals.SessionRetired, Retired: signals.Retirement{Sources: []uint32{1}}},
		} {
			require.True(t, queue.Report(event))
		}
		synctest.Wait()
		queue.Ack(7)
		require.True(t, queue.Frame((&feed{seq: f.seq, subjects: f.subjects}).events(t, ev{"a", 1, "once"})))
		synctest.Wait()
		queue.Ack(8)
		require.True(t, queue.Answer(
			[]signals.Frame{
				hubtest.NumericFrame(hubtest.Source(hubtest.Alpha), "cpu", []signals.QuerySubject{fixtureOrigin}, []float64{0.5}, 1),
				signals.NoData(signals.KindNumeric, signals.StatusDenied, "no"),
			},
			[]desktop.NoData{{Frame: 1, Subject: 0, Signal: 1}},
		))
		synctest.Wait()
		queue.End("reconfigured")
		synctest.Wait()

		window.read()
		sent := make([]json.RawMessage, 0, len(window.raw))
		for _, raw := range window.raw {
			sent = append(sent, json.RawMessage(raw))
		}
		assert.Len(t, sent, 10)
		golden(t, "payloads.json", sent)
	})
}
