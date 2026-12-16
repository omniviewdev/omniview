package resource

import "time"

// What a window may be told. The host tells a window the events of its views in batches (source_delivery.go), and a window that is sent more bytes than it can draw holds up what
// every view of it is told next. So each window has a budget: it may be told a burst at once, and after that a sustained number of bytes in a second. The budget is charged with
// each event's existing estimate (pendingViewEvent.bytes) on native dispatch or on every private pull reply, including retries. A bare notice costs no tokens.
//
// Nothing is dropped to keep a window in its budget. A batch is taken only as far as the budget holds, and what it cannot hold waits where it is: in the window's pending events,
// which are bounded (sourcePendingBytes), and behind them in the queue of each view, which is bounded too, and whose overflow is a reset and a resync as it was.

const (
	// sourceBurstBytes is how many bytes a window may be told at once. A snapshot of 5,000 Pods is 10.7 MiB: it fits. One of 20,000 Pods is 43 MiB, and the rest of it is told at the
	// sustained rate.
	sourceBurstBytes = 16 << 20
	// sourceSustainedBytes is how many bytes in a second a window is told once its burst is used. It is the bytes of one batch (sourceBatchBytes) in the widest interval
	// (sourceIntervalSlow), so a window in that interval is held to it by the size of a batch alone.
	sourceSustainedBytes = 4 << 20
	// sourceIntervalWide and sourceIntervalSlow are the intervals between two batches of a window that is over its budget: after the interval of the delivery (100 ms), these.
	sourceIntervalWide = 250 * time.Millisecond
	sourceIntervalSlow = time.Second
	// sourceBillionth is how many parts a byte is kept in: the bucket is kept in billionths of a byte, so that what the time between two uses fills is exact.
	sourceBillionth = int64(time.Second)
)

// How far a window's interval is widened: not at all while it is within its budget, and by a step for each time that its budget holds back a change for longer than its interval.
const (
	sourceWithinBudget int32 = iota
	sourceOverBudget
	sourceFarOverBudget
)

// sourceBudget is what a window may still be told: a bucket that holds up to burst bytes, fills at rate bytes in a second, and empties by the bytes of each batch that is taken. It
// reads the time it is given, which a test moves.
type sourceBudget struct {
	// rate is bytes in a second, burst is bytes.
	rate, burst int64
	// held is what the bucket holds, in billionths of a byte, and at is when it was last brought up to date.
	held int64
	at   time.Time
}

// newSourceBudget is a full bucket at now.
func newSourceBudget(rate, burst int64, now time.Time) sourceBudget {
	return sourceBudget{rate: rate, burst: burst, held: burst * sourceBillionth, at: now}
}

// fill brings the bucket up to date at now.
func (b *sourceBudget) fill(now time.Time) {
	elapsed := int64(now.Sub(b.at))
	if elapsed <= 0 {
		return
	}
	b.at = now
	room := b.burst*sourceBillionth - b.held
	if elapsed >= (room+b.rate-1)/b.rate {
		b.held = b.burst * sourceBillionth
		return
	}
	b.held += elapsed * b.rate
}

// bytes is how many whole bytes the bucket holds.
func (b *sourceBudget) bytes() int64 {
	return max(0, b.held/sourceBillionth)
}

// take empties the bucket by the bytes of a batch.
func (b *sourceBudget) take(bytes int64) {
	b.held -= bytes * sourceBillionth
}

// need is how many bytes the bucket must hold for an event of that many to be taken: an event that is larger than the bucket is taken when the bucket is full, and leaves it empty.
func (b *sourceBudget) need(bytes int64) int64 {
	return min(bytes, b.burst)
}

// until is how long it is before the bucket holds what an event of that many bytes needs: nothing, when it holds it now.
func (b *sourceBudget) until(bytes int64) time.Duration {
	missing := b.need(bytes)*sourceBillionth - b.held
	if missing <= 0 {
		return 0
	}
	return time.Duration((missing + b.rate - 1) / b.rate)
}

// used is how many bytes of its burst the window has used.
func (b *sourceBudget) used() int64 {
	return b.burst - b.bytes()
}
