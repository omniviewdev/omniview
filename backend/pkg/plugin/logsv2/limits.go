package logsv2

import "time"

// The bounds of the output a session holds for its window. A payload to the window carries at most batchLines lines, and waits at most flushAfter for company. What the session has sent and the window has not
// acknowledged, with what it holds back, is bounded in payloads and in bytes: at the bound it sends no more lines, and drops the oldest of those it holds (see windowSink).
const (
	// batchLines is the most lines of a payload to the window.
	batchLines = 100
	// batchBytes is the text a payload to the window may reach before it is sent without waiting; a line that alone reaches it travels alone.
	batchBytes = 1 << 20
	// flushAfter is the longest a line waits for company before its payload is sent.
	flushAfter = 50 * time.Millisecond
	// pendingBatches is the most payloads of lines a session holds for a window that has not taken them in: those it has sent and the window has not acknowledged, and those it has not sent.
	pendingBatches = 256
	// pendingBytes is the most text those payloads hold.
	pendingBytes = 8 << 20
	// lineOverhead is what a line of a payload costs against pendingBytes beyond its text: the fields of its frame.
	lineOverhead = 64
)

// The bound of a headless read (ReadResourceLogs) is the one of contract v1's headless read, which the consumers of the finite read were written against: the JSON of its lines may be 1 MiB less the 128 bytes that
// the rest of the result takes.
const (
	mebibyte         = 1 << 20
	headlessEnvelope = 128
	// headlessBytes is the most JSON the lines of a read take up.
	headlessBytes = mebibyte - headlessEnvelope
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
