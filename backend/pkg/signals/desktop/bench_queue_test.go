package desktop_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/signals/desktop"
)

// The cost of one frame of 100 lines on the way to a window: one that takes each payload and acknowledges it, and one that takes none, so that the queue drops.
func BenchmarkQueueLines(b *testing.B) {
	for name, acknowledges := range map[string]bool{"window keeps up": true, "window stalled": false} {
		b.Run(name, func(b *testing.B) {
			sent := make(chan struct{}, 1)
			queue, err := desktop.NewQueue(desktop.QueueConfig{
				Emit: func(string) {
					if acknowledges {
						sent <- struct{}{}
					}
				},
				AfterFunc: func(d time.Duration, f func()) desktop.Timer { return time.AfterFunc(d, f) },
			})
			require.NoError(b, err)
			defer func() {
				queue.Close()
				queue.Wait()
			}()
			lines := make([]ln, 100)
			for i := range lines {
				lines[i] = ln{source: 0, body: "GET /healthz 200 1.2ms request_id=0123456789abcdef"}
			}
			f := &feed{}
			require.True(b, queue.Frame(f.logs(b, 1, ln{source: 0, body: "first"})))
			frame := f.logs(b, 0, lines...)
			b.ReportAllocs()

			var seq uint64
			for b.Loop() {
				if !queue.Frame(frame) {
					b.Fatal("the queue took nothing")
				}
				if acknowledges {
					<-sent
					seq++
					queue.Ack(seq)
				}
			}
		})
	}
}
