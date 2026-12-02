package logsv2

import (
	"context"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	"github.com/omniviewdev/omniview/internal/telemetry"
	logging "github.com/omniviewdev/plugin-sdk/log"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// pluginStream is what the controller holds for a plugin that serves contract v2: its provider, what it supports and its one stream. A plugin has one stream for all its sessions, so one goroutine reads it.
type pluginStream struct {
	id        string
	provider  sdklogs.Provider
	resources []sdklogs.ResourceInfo
	cancel    context.CancelFunc
	// in is the input of the stream: closing it, as cancelling the context does, ends the stream and with it every session of the plugin.
	in   chan sdklogs.StreamInput
	done chan struct{} // closed when the goroutine that reads the stream has returned
	// down is set, under the controller's lock, when the stream ended while the plugin ran: the plugin can send no line or event, so it takes no session, and the controller opens the stream again.
	down bool
	// retry is the timer of the next attempt to open the stream again while it is down. It is the controller's, under its lock.
	retry   timer
	release sync.Once
}

// end releases the stream: its context is cancelled and its input closed, once, however often it is asked. It does not wait for the goroutine that reads the stream, so the reader itself may call it.
func (p *pluginStream) end() {
	p.release.Do(func() {
		p.cancel()
		close(p.in)
	})
}

// stop ends the stream and waits for the goroutine that reads it.
func (p *pluginStream) stop() {
	p.end()
	<-p.done
}

const (
	// reopenFirst is the wait before the first attempt to open a broken stream again; each attempt that fails doubles it, up to reopenMax.
	reopenFirst = time.Second
	reopenMax   = 30 * time.Second
	// reopenFactor is what each failed attempt multiplies the wait by.
	reopenFactor = 2
)

// readStream reads the stream of a plugin until it ends and hands each frame to the session it is about. It never waits for a consumer: a frame is handed to the sink of its session, which keeps it or drops it.
func (c *controller) readStream(ctx context.Context, stream *pluginStream, out <-chan sdklogs.StreamOutput) {
	defer close(stream.done)
	logger := c.logger.With(logging.Any("pluginID", stream.id))
	for {
		select {
		case <-ctx.Done():
			logger.Debugw(ctx, "log provider stream closed", "closeReason", "canceled")
			return
		case frame, ok := <-out:
			if !ok {
				if ctx.Err() == nil {
					logger.Warnw(ctx, "log provider stream closed unexpectedly")
					telemetry.RecordPluginStreamEvent(ctx, stream.id, "logs", "closed_error")
					c.streamLost(stream)
				}
				return
			}
			if frame.Err != nil {
				logger.Warnw(ctx, "log provider stream broke", "errorClass", telemetryutil.ErrorClass(frame.Err))
				telemetry.RecordPluginStreamEvent(ctx, stream.id, "logs", "closed_error")
				c.streamLost(stream)
				return
			}
			c.route(ctx, stream, frame)
		}
	}
}

// streamLost ends the sessions of a plugin whose stream ended while the plugin ran. No line or event of them can reach the host any more, and the plugin cannot say so: the window is told, with the cause
// connection-lost, and the sessions leave the index. The stream is released, and opened again while the plugin runs: the plugin is the manager's to stop, and takes no new session, and is not listed, while its stream is
// down.
func (c *controller) streamLost(stream *pluginStream) {
	c.mu.Lock()
	if c.plugins[stream.id] == stream {
		stream.down = true
		stream.end()
		c.armReopenLocked(stream, reopenFirst)
	}
	lost := c.takeSessionsLocked(stream.id)
	c.mu.Unlock()
	for _, s := range lost {
		s.sink.end(sdklogs.EndConnectionLost, messageConnectionLost)
	}
}

// route hands a frame to its session. A frame of a session the controller does not hold, one that was closed or retired, is expected after the close and is dropped; so is one of a session that belongs to
// another plugin, which a plugin has no business sending, and one that carries a payload this host does not know.
func (c *controller) route(ctx context.Context, stream *pluginStream, frame sdklogs.StreamOutput) {
	c.mu.RLock()
	s := c.sessions[frame.SessionID]
	c.mu.RUnlock()
	if s == nil || s.pluginID != stream.id {
		if frame.Batch != nil || frame.Event != nil {
			c.logger.Debugw(ctx, "dropped log output for unknown session", "sessionID", frame.SessionID, "errorClass", "NOT_FOUND")
		}
		return
	}
	switch {
	case frame.Batch != nil:
		s.sink.batch(frame.Batch)
	case frame.Event != nil:
		s.sink.event(frame.Event)
	}
}

// armReopenLocked arms the attempt to open the stream of a plugin that is down again, after delay.
func (c *controller) armReopenLocked(down *pluginStream, delay time.Duration) {
	down.retry = c.clock.AfterFunc(delay, func() { c.reopen(down, delay) })
}

// reopen opens the stream of a plugin whose stream is down. An attempt that fails arms the next, after twice the wait. A plugin that was retired meanwhile is left alone, and a stream that opened for it is released.
func (c *controller) reopen(down *pluginStream, delay time.Duration) {
	c.mu.RLock()
	current := c.plugins[down.id] == down
	c.mu.RUnlock()
	if !current {
		return
	}
	ctx := c.baseContext()
	logger := c.logger.With(logging.Any("pluginID", down.id))
	streamCtx, cancel := context.WithCancel(ctx)
	in := make(chan sdklogs.StreamInput)
	out, err := down.provider.Stream(streamCtx, in)
	if err != nil {
		cancel()
		logger.Warnw(ctx, "log provider stream could not be opened again", "errorClass", telemetryutil.ErrorClass(err), "retryAfter", min(reopenFactor*delay, reopenMax).String())
		c.mu.Lock()
		if c.plugins[down.id] == down {
			c.armReopenLocked(down, min(reopenFactor*delay, reopenMax))
		}
		c.mu.Unlock()
		return
	}
	fresh := &pluginStream{
		id: down.id, provider: down.provider, resources: down.resources, cancel: cancel, in: in, done: make(chan struct{}), down: false,
		retry: nil, release: sync.Once{},
	}
	c.mu.Lock()
	if c.plugins[down.id] != down {
		c.mu.Unlock()
		fresh.end()
		return
	}
	c.plugins[down.id] = fresh
	c.mu.Unlock()
	logger.Infow(ctx, "log provider stream opened again")
	go c.readStream(streamCtx, fresh, out)
}
