package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type queuedEditorSurface struct {
	*changeSurface
	kind      string
	queued    chan struct{}
	deliver   context.Context
	delivered chan bool
}

func (q *queuedEditorSurface) send(packet any, current func() bool) bool {
	if packet.(map[string]any)["event"] != q.kind {
		return q.changeSurface.send(packet, current)
	}
	close(q.queued)
	<-q.deliver.Done()
	sent := q.changeSurface.send(packet, current)
	q.delivered <- sent
	return sent
}

func TestResourceEditorQueuedSensitiveDeliveryCannotOutliveReceipt(t *testing.T) {
	for _, event := range []string{"session", "preview", "schema"} {
		t.Run(event, func(t *testing.T) {
			f := newChangeFixture(t, "native::Pod", nil)
			s, events := f.session(t)
			delivery, release := context.WithCancel(t.Context())
			defer release()
			surface := &queuedEditorSurface{changeSurface: s.surface.(*changeSurface), kind: event,
				queued: make(chan struct{}), deliver: delivery, delivered: make(chan bool, 1)}
			s.surface = surface
			b := s.snapshot
			switch event {
			case "session":
				go s.sendSnapshot(b, s.initial)
			case "preview":
				s.handle(resourceEditorPacketFor(s, "apply", "name: draft"))
			case "schema":
				go s.sendSnapshot(b, map[string]any{"event": "schema", "snapshotId": b.id, "schemaKey": b.schemaKey, "schema": "private schema"})
			}
			select {
			case <-surface.queued:
			case <-time.After(2 * time.Second):
				t.Fatal("the sensitive payload was not queued")
			}
			f.advance(t)
			require.ErrorIs(t, context.Cause(b.ctx), errResourceEditorAdvanced)
			require.NoError(t, s.ctx.Err(), "only the exact snapshot was withdrawn")
			release()
			select {
			case published := <-surface.delivered:
				require.False(t, published, "a queued old payload must not reach the private document")
			case <-time.After(2 * time.Second):
				t.Fatal("the native delivery turn did not finish")
			}
			// Result-only acknowledgments remain deliverable after a hide.
			s.visibility(false)
			s.sendResult("old lease", 99, "OUTCOME_UNKNOWN")
			for {
				response := nextEditorEvent(t, events)
				require.NotEqual(t, event, response["event"])
				if response["requestId"] == uint32(99) {
					require.Equal(t, "OUTCOME_UNKNOWN", response["code"])
					break
				}
			}
		})
	}
}
