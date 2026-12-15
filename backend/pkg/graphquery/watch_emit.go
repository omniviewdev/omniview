package graphquery

import (
	"cmp"
	"time"
)

// The nudges leave the registry here. The pump decides who is told, and never tells: it hands each nudge to the owner of the watch, and a goroutine of that owner's, which exists for
// as long as the owner has something to tell and no longer, calls the host's emitter. A window that does not hear holds up its own nudges and no other owner's, and the pump, the
// inputs of the host and the end of the registry never wait for an emitter.
//
// What an owner has waiting is bounded: one nudge for each token, in the order the tokens were first queued. A nudge carries no data, so that the ones that come for a token while its
// last has not been told are merged into it, and the window that reads when it is told reads what every one of them was for. The nudges that tell a watch ended, which nothing
// replaces, are bounded for each owner (see maxEndedPending): an owner that does not hear is refused room for what it lets go of, and no other owner is.

// outbox is what waits to be told to one owner.
type outbox struct {
	tokens []string
	nudges map[string]Nudge
	// sending says that a goroutine is telling the nudges of the owner, and ended how many of the nudges that wait tell a watch ended.
	sending bool
	ended   int
}

// endedWaitingLocked counts the nudges that tell a watch of the owner ended and have not been told.
func (r *registry) endedWaitingLocked(owner string) int {
	if box := r.outboxes[owner]; box != nil {
		return box.ended
	}
	return 0
}

// mergeNudges is the one nudge that stands for two of a token: what either was for, and the end of the watch when either says it.
func mergeNudges(held, later Nudge) Nudge {
	if ended := cmp.Or(held.Ended, later.Ended); ended != "" {
		return Nudge{Token: held.Token, Data: false, Recording: false, Record: false, Ended: ended}
	}
	return Nudge{
		Token: held.Token, Data: held.Data || later.Data, Recording: held.Recording || later.Recording, Record: held.Record || later.Record, Ended: "",
	}
}

// tellLocked queues a nudge for the owner of its watch, and starts the goroutine that tells it when the owner has none. A hub with no emitter, and a registry that is closed, tell
// nobody.
func (r *registry) tellLocked(owner string, n Nudge) {
	if r.nudge == nil || r.closed {
		return
	}
	box := r.outboxes[owner]
	if box == nil {
		box = &outbox{tokens: nil, nudges: make(map[string]Nudge), sending: false, ended: 0}
		r.outboxes[owner] = box
	}
	queued, found := box.nudges[n.Token]
	switch {
	case !found:
		box.tokens = append(box.tokens, n.Token)
	case queued.Ended != "":
		// Nothing is told of a watch after its end.
		return
	default:
		n = mergeNudges(queued, n)
	}
	if n.Ended != "" {
		box.ended++
	}
	box.nudges[n.Token] = n
	if !box.sending {
		box.sending = true
		r.senders.Add(1)
		go r.send(owner, box)
	}
}

// send tells the nudges of an owner, one at a time and in the order they were queued, until it has none or the registry is closed. The emitter is called with no lock held.
func (r *registry) send(owner string, box *outbox) {
	defer r.senders.Done()
	for {
		r.mu.Lock()
		if r.closed || len(box.tokens) == 0 {
			box.sending = false
			if r.outboxes[owner] == box {
				delete(r.outboxes, owner)
			}
			r.mu.Unlock()
			return
		}
		token := box.tokens[0]
		box.tokens = box.tokens[1:]
		n := box.nudges[token]
		delete(box.nudges, token)
		if n.Ended != "" {
			box.ended--
		}
		// The owner may have been blocked on another nudge when the entry was suspended.
		if w := r.tokens[token]; n.Data && w != nil && w.entry.suspended() {
			w.nudge |= flagData
			r.queueLocked(w)
			n.Data = false
			if !n.Recording && !n.Record {
				// Nothing left the outbox. The previous interval had already elapsed when we
				// queued this nudge, so the retry owes no wait once the reach is current.
				w.last = time.Time{}
				r.mu.Unlock()
				continue
			}
		}
		r.mu.Unlock()
		r.nudge(owner, n)
	}
}
