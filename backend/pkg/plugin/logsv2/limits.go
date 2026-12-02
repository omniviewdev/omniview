package logsv2

import "time"

// The bounds of the output a session holds for its window. A payload to the window carries at most batchLines lines, and waits at most flushAfter for company. What the session has sealed and the window has
// not taken is bounded in batches and in bytes: when a bound is hit the oldest lines are dropped (see windowSink).
const (
	// batchLines is the most lines of a payload to the window.
	batchLines = 100
	// batchBytes is the text a payload to the window may reach before it is sent without waiting; a line that alone reaches it travels alone.
	batchBytes = 1 << 20
	// flushAfter is the longest a line waits for company before its payload is sent.
	flushAfter = 50 * time.Millisecond
	// pendingBatches is the most payloads of lines a session holds for a window that has not taken them.
	pendingBatches = 256
	// pendingBytes is the most text those payloads hold.
	pendingBytes = 8 << 20
	// lineOverhead is what a line of a payload costs against pendingBytes beyond its text: the fields of its frame.
	lineOverhead = 64
)

// The bound of a headless read (ReadResourceLogs) is the one of contract v1's headless read, which the consumers of the finite read were written against.
const (
	// headlessBytes is the most JSON the lines of a read take up: the 128 bytes kept back from 1 MiB are the envelope of the result.
	headlessBytes = (1 << 20) - 128
)

// limits are the bounds of one controller; a test gives a controller smaller ones.
type limits struct {
	batchLines    int
	batchBytes    int
	flushAfter    time.Duration
	pendingCount  int
	pendingBytes  int
	headlessBytes int
}

func defaultLimits() limits {
	return limits{
		batchLines:    batchLines,
		batchBytes:    batchBytes,
		flushAfter:    flushAfter,
		pendingCount:  pendingBatches,
		pendingBytes:  pendingBytes,
		headlessBytes: headlessBytes,
	}
}
