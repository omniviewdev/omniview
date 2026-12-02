package logsv2

import (
	"context"
	"encoding/json"
	"maps"
	"sync"
	"time"

	hostlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdklogsv1 "github.com/omniviewdev/plugin-sdk/pkg/v1/logs"
	sdklogs "github.com/omniviewdev/plugin-sdk/pkg/v2/logs"
)

// headlessSource is what the lines of an n belong to, as a read of the host's own answers it: the ID of the source and its labels.
type headlessSource struct {
	id     string
	labels map[string]string
}

// headlessSink is the sink of a session the host reads for itself (ReadResourceLogs). It keeps the lines in the output shape of contract v1, with the string ID of their source from the table of the session, up to the
// bounds of a read, and it finishes the read when the session ends or a bound is reached. It sends nothing to a window: no window names the session, so nobody listens to it.
type headlessSink struct {
	ctrl      *controller
	pluginID  string
	sessionID string
	// limit is the most lines a read keeps, and maxBytes the most JSON they take up.
	limit    int64
	maxBytes int
	// done is closed when the read is over: the session ended, a bound was reached or the sink was stopped.
	done chan struct{}

	mu       sync.Mutex
	finished bool
	err      error
	result   hostlogs.HeadlessResult
	bytes    int
	// sources is the table of the session: what each n that a line names belongs to.
	sources map[uint32]headlessSource
	// output says that a line a source wrote arrived, and not only the lines the SDK writes about the lifecycle of a source.
	output bool
	// failure is the error of the first source that failed.
	failure error
	// warned says that the plugin's use of a source it did not describe was told in the log.
	warned bool
}

var _ sink = (*headlessSink)(nil)

func newHeadlessSink(c *controller, pluginID, sessionID string, limit int64) *headlessSink {
	return &headlessSink{
		ctrl: c, pluginID: pluginID, sessionID: sessionID, limit: limit, maxBytes: c.limits.headlessBytes, done: make(chan struct{}),
		mu: sync.Mutex{}, finished: false, err: nil, bytes: 0, sources: make(map[uint32]headlessSource), output: false, failure: nil, warned: false,
		// The plugin's sources apply their own tail before the host reads what they send.
		result: hostlogs.HeadlessResult{Lines: nil, Truncated: false, SourceMayBeTruncated: true},
	}
}

// outcome is the answer of the read once it is over: its lines, or the error that ended it.
func (h *headlessSink) outcome() (*hostlogs.HeadlessResult, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err != nil {
		return nil, h.err
	}
	result := h.result
	return &result, nil
}

// finishLocked ends the read, with an error or with none. The first end is the one: whatever the session sends after it is not the read's.
func (h *headlessSink) finishLocked(err error) {
	if h.finished {
		return
	}
	h.finished, h.err = true, err
	close(h.done)
}

// batch takes a batch of the plugin: its new table rows first, then its lines.
func (h *headlessSink) batch(b *sdklogs.LogLineBatch) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.finished {
		return
	}
	for i := range b.Sources {
		h.describeLocked(&b.Sources[i])
	}
	for i := range b.Lines {
		if !h.takeLocked(&b.Lines[i]) {
			return
		}
	}
}

// describeLocked records a row of the table. An n is described once; a row that repeats one is the plugin's mistake, and the first stands.
func (h *headlessSink) describeLocked(e *sdklogs.SourceEntry) {
	if _, described := h.sources[e.N]; described || e.N == 0 {
		return
	}
	h.sources[e.N] = headlessSource{id: e.Ref.ID, labels: maps.Clone(e.Labels)}
}

// takeLocked keeps a line, and reports whether the read goes on: it does not once a bound was reached or the line cannot be answered.
func (h *headlessSink) takeLocked(l *sdklogs.LogLine) bool {
	source, described := h.sources[l.N]
	if !described {
		// The read could not name the source of this line, and the plugin was to describe it before: the line is dropped.
		if !h.warned {
			h.warned = true
			h.ctrl.logger.Warnw(context.Background(), "dropped log lines of an undescribed source",
				"pluginID", h.pluginID, "sessionID", h.sessionID, "n", l.N)
		}
		return true
	}
	out := sdklogsv1.LogLine{
		SessionID: h.sessionID, SourceID: source.id, Labels: source.labels, Timestamp: timeOf(l.TimestampMicros),
		Content: string(l.Content), Origin: originV1Of(l.Origin), Replay: l.Replay, Level: levelV1Of(l.Level),
	}
	encoded, err := json.Marshal(&out)
	if err != nil {
		h.finishLocked(resourcev2.NewError("INTERNAL", "Log source returned invalid output."))
		return false
	}
	// A line costs its JSON and the comma between it and the next.
	size := len(encoded) + 1
	if int64(len(h.result.Lines)) >= h.limit || size > h.maxBytes-h.bytes {
		h.result.Truncated = true
		h.finishLocked(nil)
		return false
	}
	h.bytes += size
	h.result.Lines = append(h.result.Lines, out)
	h.output = h.output || l.Origin != sdklogs.LogLineOriginSystem
	return true
}

// event takes an event of the session. A source that failed is told, to answer with its class if no output comes; the end of the session ends the read; the rest is for a window.
func (h *headlessSink) event(ev *sdklogs.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.finished {
		return
	}
	switch ev.Type {
	case sdklogs.EventSourceState:
		if ev.Source.State == sdklogs.StateFailed && h.failure == nil {
			h.failure = failureOf(ev.Source.FailureCode)
		}
	case sdklogs.EventSessionEnded:
		h.finishLocked(h.endErrorLocked(ev.Cause))
	case sdklogs.EventSourceCaughtUp, sdklogs.EventSummary, sdklogs.EventSessionReady:
	}
}

// end finishes the read of a session whose plugin cannot end it, because the plugin stopped or its stream broke.
func (h *headlessSink) end(cause sdklogs.EndCause, _ string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.finishLocked(h.endErrorLocked(cause))
}

// discard finishes the read of a session nobody waits for any more.
func (h *headlessSink) discard() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.finishLocked(context.Canceled)
}

// endErrorLocked is what the end of the session makes of the read: a session that completed is a read, unless a source failed and none gave any output, and then the read has the class of the failure. A session that
// ended any other way did not complete. The error never carries the plugin's words: they are the plugin's, and an agent may read this one.
func (h *headlessSink) endErrorLocked(cause sdklogs.EndCause) error {
	switch cause {
	case sdklogs.EndCompleted:
		if h.output {
			return nil
		}
		return h.failure
	case sdklogs.EndPluginStopped:
		return resourcev2.NewError("CONNECTION_ERROR", "Log provider stopped.")
	case sdklogs.EndConnectionLost:
		return resourcev2.NewError("CONNECTION_ERROR", "Log provider connection lost.")
	case sdklogs.EndClosed, sdklogs.EndFailed:
	}
	return resourcev2.NewError("INTERNAL", "Log session did not complete.")
}

// failureOf is the error of a source that failed with a class: the class when it is one of the contract's, and never the words of the plugin.
func failureOf(class string) error {
	if !resourcev2.IsErrorCode(class) {
		class = "INTERNAL"
	}
	return resourcev2.NewError(class, "Log source failed.")
}

// timeOf is the time of a line: the zero time for a line with none, as contract v1 gives it.
func timeOf(micros int64) time.Time {
	if micros == 0 {
		return time.Time{}
	}
	return time.UnixMicro(micros).UTC()
}

// originV1Of is the origin of a line in contract v1, which has none for "unspecified": a line the plugin said nothing of belongs to the instance of its source, and so does one with an origin a newer plugin sends.
func originV1Of(o sdklogs.LogLineOrigin) sdklogsv1.LogLineOrigin {
	switch o {
	case sdklogs.LogLineOriginPrevious:
		return sdklogsv1.LogLineOriginPrevious
	case sdklogs.LogLineOriginSystem:
		return sdklogsv1.LogLineOriginSystem
	case sdklogs.LogLineOriginUnspecified, sdklogs.LogLineOriginCurrent:
	}
	return sdklogsv1.LogLineOriginCurrent
}

// levelV1Of is the level of a line in contract v1, whose levels are numbered as contract v2's; a level a newer plugin sends is none.
func levelV1Of(l sdklogs.LogLevel) sdklogsv1.LogLevel {
	if l < sdklogs.LogLevelUnspecified || l > sdklogs.LogLevelFatal {
		return sdklogsv1.LogLevelUnspecified
	}
	return sdklogsv1.LogLevel(l)
}
