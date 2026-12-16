package viewdata

import (
	"sync"
	"time"
)

// HiddenPause is how long the panel of a view stays hidden before the host closes the view. A panel that is shown again within it loses nothing: the view was never touched. A panel that
// stays hidden longer is a reader that nobody looks at, and the host stops telling it (it gets no delta, and is charged no bytes), frees what the view held and gives back its place in the
// window. When its panel is shown again the reader asks for a view again, and is told the upstream's current snapshot: the view that it held answers not found, as any view that is gone does.
//
// The three clocks of a list that its page left are this one, the linger of the upstream that its last reader leaves (30 s: it holds its rows for a reader that returns) and the runtime's own
// linger of the view's rows (300 s). A page that left is a panel that is hidden, so the upstream closes about 35 s after it, and the runtime keeps the rows it last held, stale, until its linger
// ends or the page returns.
const HiddenPause = 5 * time.Second

// Hidden is the clock of one view's panel. A panel is shown until its reader says that it is hidden; the pause that follows is the one timer that the view holds, and it exists only while the
// panel is hidden: a panel that is shown holds none, however many there are.
//
// The zero value is a panel that is shown. A Hidden is safe for concurrent use. It holds its own lock and calls no one while it holds it but the clock that arms the timer, so that an arm
// calls it under any of its own locks or under none.
type Hidden struct {
	mu sync.Mutex
	// hidden says that the panel is hidden, and the pause is running or has ended.
	hidden bool
	// gone says that the view is over: no pause is armed for it again.
	gone bool
	// expired says that the pause ended with the panel hidden: the view is to be closed, and a panel that is shown after that finds it closed.
	expired bool
	// epoch counts the pauses, so that a timer that ends after its panel was shown and hidden again is told from the pause that runs.
	epoch uint64
	// stop cancels the timer of the running pause.
	stop func() bool
}

// Hide says that the panel is hidden, and arms the pause on the clock after, unless it is already hidden: a panel that says it again does not move the pause on. When the pause ends with the
// panel still hidden, due is called once, holding no lock of the Hidden: it closes the view, as the reader's own close does. A view that is gone arms nothing.
func (h *Hidden) Hide(after func(time.Duration, func()) func() bool, due func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.hidden || h.gone || h.expired {
		return
	}
	h.hidden = true
	h.epoch++
	epoch := h.epoch
	h.stop = after(HiddenPause, func() {
		if h.expire(epoch) {
			due()
		}
	})
}

// expire says that the pause of the epoch ended with its panel hidden. A pause that was cancelled, and one that a later pause replaced, did not.
func (h *Hidden) expire(epoch uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.hidden || h.gone || h.expired || h.epoch != epoch {
		return false
	}
	h.stop = nil
	h.expired = true
	return true
}

// Show says that the panel is shown: a pause that has not ended is cancelled, and the timer goes with it. It says false when the pause had ended: the view is closed or is being closed, and a
// reader that is told so asks for a view again. The answer is decided under the same lock as the end of the pause, so a reader is never told that its panel is shown on a view that is then closed.
func (h *Hidden) Show() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.expired {
		return false
	}
	h.hidden = false
	h.cancelLocked()
	return true
}

// Stop says that the view is over, whatever its panel did: the timer is cancelled and none is armed again. It is how a view lets go of its timer on every path that ends it.
func (h *Hidden) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gone = true
	h.cancelLocked()
}

func (h *Hidden) cancelLocked() {
	if h.stop != nil {
		h.stop()
		h.stop = nil
	}
}

// Armed says that a pause is running: the panel is hidden and the pause has not ended.
func (h *Hidden) Armed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.stop != nil
}
