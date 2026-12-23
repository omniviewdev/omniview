package resource

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// snapshotBytes is what a window was told of the records of one view: the bytes of its events, how many records they held, and the bytes of the records with their bodies emptied.
type snapshotBytes struct{ total, records, envelope int }

// Section 12.2 after the record changed (V3, PR 9): bytes of a snapshot of 5,000 Pods, as the bridge carries it (the JSON of each view event), for a reader that takes whole records and for a reader
// whose projection names five columns, which is cut in Go. Both read one upstream. TestViewsBaselineSnapshotBytes cuts the columns in the test instead.
func TestViewsBaselineProjectedSnapshotBytes(t *testing.T) {
	viewsBaselineOnly(t)
	const pods = 5000
	ctrl, emitter, provider := viewsBaselineFixture(t)
	emitter.sized = true
	// Keep a single window's bucket from refilling. Its increase in Used across each snapshot is the actual charge,
	// including the control events. Enlarge it so measuring a long snapshot never waits for tokens.
	now := time.Now()
	ctrl.sources.delivery = viewdata.NewDelivery(ctrl.sources.resyncOwner, ctrl.sources.announceOwner,
		viewdata.WithInterval(0), viewdata.WithBudget(1<<32, 1<<32), viewdata.WithClock(func() time.Time { return now }, viewdata.AfterFunc))
	ctrl.sources.delivery.SetWindows(testViewWindows{emitter: emitter})
	window := invocation.NewScope(invocation.KindWindow)
	ctx := window.Context(context.Background())
	defer ctrl.RetireSourceOwner(window.Principal().Owner())
	target := viewsBaselineTarget(t, ctrl, "")
	open := func(projection viewdata.Projection) viewdata.Opened {
		view, err := ctrl.openView(ctx, "p1", HostSourceViewRequest{TargetID: target.TargetID, Target: target.Target, Updates: "ifSupported", projection: projection})
		require.NoError(t, err)
		require.NoError(t, ctrl.syncView(ctx, "p1", view.ViewID))
		return view
	}
	// The five values a Pods table draws first, as pointers into the body of a Pod: name, namespace, node, IP and the Ready condition.
	columns := []string{"/metadata/name", "/metadata/namespace", "/spec/nodeName", "/status/podIP", "/status/conditions/0/status"}
	whole := open(viewdata.Projection{})
	upstream := sourceNextOpen(t, provider)
	for start := 0; start < pods; start += defaultSourceMaxBatchItems {
		count := min(defaultSourceMaxBatchItems, pods-start)
		observations := make([]resourcev2.SourceObservation, count)
		for i := range observations {
			observations[i] = hostSourceProfilePod(target.Target, start+i)
		}
		sourceSend(upstream.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observations}})
	}
	sourceSend(upstream.stream, sourceBoundary(resourcev2.EnumerationExhausted))
	end := func(e viewdata.Event) bool { return e.Kind == "snapshotEnd" }
	emitter.await(t, 0, []string{whole.ViewID}, end)
	wholeCharge := ctrl.sources.delivery.Stats().Used
	projected := open(viewdata.Projection{Fields: columns})
	emitter.await(t, 0, []string{projected.ViewID}, end)
	projectedCharge := ctrl.sources.delivery.Stats().Used - wholeCharge

	emitter.mu.Lock()
	events := append([]baselineArrival(nil), emitter.arrived...)
	emitter.mu.Unlock()
	// The envelope is the bytes of a record with its body emptied: what a record costs besides what the reader takes of the object.
	measure := func(view viewdata.Opened) snapshotBytes {
		var told snapshotBytes
		for _, arrival := range events {
			if arrival.topic != view.ViewID {
				continue
			}
			told.total += arrival.bytes
			for _, record := range arrival.event.Records {
				told.records++
				record.Record.Body, record.Record.BodyKinds = json.RawMessage("null"), nil
				encoded, err := json.Marshal(record)
				require.NoError(t, err)
				told.envelope += len(encoded)
			}
		}
		return told
	}
	full, cut := measure(whole), measure(projected)
	require.Equal(t, pods, full.records)
	require.Equal(t, pods, cut.records)
	viewsBaselineLinef(t, "12.2 window charges for %d Pods: whole %d bytes, five columns %d bytes", pods, wholeCharge, projectedCharge)
	require.GreaterOrEqual(t, wholeCharge, int64(full.total))
	require.GreaterOrEqual(t, projectedCharge, int64(cut.total))
	require.Less(t, projectedCharge, wholeCharge)
	require.LessOrEqual(t, projectedCharge, int64(viewdata.BurstBytes), "the five-column snapshot fits the burst")
	viewsBaselineLinef(t, "12.2 snapshot of %d Pods through the host's view events: whole records %d bytes (%.0f B per Pod, %.0f B of it the record without its body); five columns cut in Go %d bytes (%.0f B per Pod, %.0f B of it the record without its body); ratio %.3f",
		pods, full.total, float64(full.total)/pods, float64(full.envelope)/pods, cut.total, float64(cut.total)/pods, float64(cut.envelope)/pods, float64(cut.total)/float64(full.total))
	for _, arrival := range events {
		if arrival.topic != projected.ViewID || len(arrival.event.Records) == 0 {
			continue
		}
		record := arrival.event.Records[0]
		size := func(value any) int {
			encoded, err := json.Marshal(value)
			require.NoError(t, err)
			return len(encoded)
		}
		viewsBaselineLinef(t, "12.2 the members of one five-column record, in bytes: key %d, addressKey %d, reference %d, representation %d, coverage %d, sourceRevision %d, body %d",
			size(record.Key), size(record.AddressKey), size(record.Record.Reference), size(record.Record.Representation), size(record.Record.Coverage), size(record.Record.SourceRevision), size(record.Record.Body))
		break
	}
}
