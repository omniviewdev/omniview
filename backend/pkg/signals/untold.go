package signals

// The ends that are told off the lock of the caller that retired their sessions: one queue, in the order that the sessions ended, and one goroutine that tells it while
// its head is ready.

// untoldEnd is an end that a sink is still to be told. Its place is taken when the session ends, and it is ready when no delivery of the session has the turn. A nil sink
// is told nothing. There are no more of them than sessions that have ended. Its members are guarded by the hub's lock.
type untoldEnd struct {
	sink  LiveSink
	cause EndCause
	ready bool
}

// RetireOffLock is [Hub.Retire] for a caller that holds a lock of its own, which a sink may need: nothing of what is retired is delivered once it returns, it calls no
// sink and no port, and the sinks are told on a goroutine of the hub, in the order that their sessions ended, a session whose delivery is still being made in its
// place. [Hub.Close] waits for them to be told, for [DrainTimeout] at most, and gives up those that are not told by then. What [Hub.OnRetired] registered is told
// before it returns, on the caller's goroutine, which it must not keep waiting.
func (h *Hub) RetireOffLock(plugin, connection string) {
	if told := h.retireUntoldOffLock(plugin, connection); told != nil {
		told(plugin, connection)
	}
}

func (h *Hub) retireUntoldOffLock(plugin, connection string) func(string, string) {
	cause := retiredBy(connection)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.forgetAllowedLocked(plugin, connection)
	var standing []*Live
	for l := range h.live {
		if l.cause == "" && (retires(plugin, connection, l.origin) || retires(plugin, connection, l.source)) {
			standing = append(standing, l)
		}
	}
	for _, l := range h.retireLocked(plugin, connection, cause, nil, "") {
		h.queueEndLocked(l, true)
	}
	// A delivery that has the turn owes its sink the end: the queue owes it instead, and the delivery says when it is ready.
	for _, l := range standing {
		if l.owesEnd {
			l.owesEnd = false
			h.queueEndLocked(l, false)
		}
	}
	h.tellLocked()
	return h.retired
}

func (h *Hub) queueEndLocked(l *Live, ready bool) {
	l.untold = &untoldEnd{sink: l.sink, cause: l.cause, ready: ready}
	h.untold = append(h.untold, l.untold)
	if h.idle == nil {
		h.idle = make(chan struct{})
	}
}

// tellLocked starts the goroutine that tells, when there is an end that it can tell and none runs.
func (h *Hub) tellLocked() {
	if !h.telling && len(h.untold) > 0 && h.untold[0].ready {
		h.telling = true
		go h.tellUntold()
	}
}

func (h *Hub) tellUntold() {
	for {
		sink, cause, more := h.nextUntold()
		if !more {
			return
		}
		if sink != nil {
			sink.End(cause)
		}
	}
}

func (h *Hub) nextUntold() (LiveSink, EndCause, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.untold) == 0 || !h.untold[0].ready {
		h.telling = false
		h.idleLocked()
		return nil, "", false
	}
	next := h.untold[0]
	h.untold[0] = nil
	h.untold = h.untold[1:]
	return next.sink, next.cause, true
}

// idleLocked says that nothing is queued or being told, when that is so.
func (h *Hub) idleLocked() {
	if len(h.untold) == 0 && !h.telling && h.idle != nil {
		close(h.idle)
		h.idle = nil
	}
}

// giveUpUntold drops for good what is not told yet. An end that its sink is already being told goes on.
func (h *Hub) giveUpUntold() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.untold = nil
	h.idleLocked()
}
