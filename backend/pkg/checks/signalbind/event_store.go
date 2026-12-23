package signalbind

import (
	"container/heap"
	"time"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

const (
	// maxEvents is the most events held of a connection, and eventsKept how long one is.
	maxEvents  = 10_000
	eventsKept = time.Hour
	// maxEventBytes is the most bytes of the texts and ids of the events held of a connection.
	maxEventBytes = 16 << 20
)

// eventID names an event: its source gives the id, which it upserts by.
type eventID struct{ signal, id string }

// storedEvent is one event of a connection.
type storedEvent struct {
	id    eventID
	about eventSubject
	// at is when the event last happened, in microseconds.
	at    int64
	value check.EventValue
	place int
}

func (e *storedEvent) same(o *storedEvent) bool {
	return e.at == o.at && e.value.Count == o.value.Count && e.value.Severity == o.value.Severity &&
		e.value.Reason == o.value.Reason && e.value.Message == o.value.Message && e.about.key == o.about.key &&
		sameIncarnation(e.about.incarnation, o.about.incarnation)
}

// size is the bytes that an event counts against the store.
func (e *storedEvent) size() int { return len(e.value.Message) + len(e.value.Reason) + len(e.id.id) }

// oldestFirst orders the events for the heap that gives up the oldest.
type oldestFirst []*storedEvent

func (h oldestFirst) Len() int           { return len(h) }
func (h oldestFirst) Less(i, j int) bool { return h[i].at < h[j].at }

func (h oldestFirst) Swap(i, j int) {
	h[i], h[j] = h[j], h[i]
	h[i].place, h[j].place = i, j
}

func (h *oldestFirst) Push(x any) {
	event, _ := x.(*storedEvent)
	event.place = len(*h)
	*h = append(*h, event)
}

func (h *oldestFirst) Pop() any {
	old := *h
	event := old[len(old)-1]
	old[len(old)-1] = nil
	*h = old[:len(old)-1]
	return event
}

// eventStore holds the events of one connection, by id and by what they are about.
type eventStore struct {
	byID      map[eventID]*storedEvent
	bySubject map[string]map[eventID]*storedEvent
	oldest    oldestFirst
	bytes     int
	// lost is when the latest event that was given up for room happened.
	lost int64
}

func newEventStore() eventStore {
	return eventStore{
		byID: make(map[eventID]*storedEvent), bySubject: make(map[string]map[eventID]*storedEvent), oldest: nil, bytes: 0,
		lost: 0,
	}
}

// put upserts an event, and reports whether the store says something else than before: a new event, one that grew, or
// one that there is no room for.
func (s *eventStore) put(event *storedEvent) bool {
	if held := s.byID[event.id]; held != nil {
		if held.same(event) {
			return false
		}
		s.remove(held)
	}
	for len(s.byID) >= maxEvents || s.bytes+event.size() > maxEventBytes {
		oldest := s.oldest[0]
		if event.at < oldest.at {
			s.lost = max(s.lost, event.at)
			return true
		}
		s.lost = max(s.lost, oldest.at)
		s.remove(oldest)
	}
	s.byID[event.id] = event
	s.bytes += event.size()
	of := s.bySubject[event.about.key]
	if of == nil {
		of = make(map[eventID]*storedEvent, 1)
		s.bySubject[event.about.key] = of
	}
	of[event.id] = event
	heap.Push(&s.oldest, event)
	return true
}

func (s *eventStore) remove(event *storedEvent) {
	heap.Remove(&s.oldest, event.place)
	delete(s.byID, event.id)
	s.bytes -= event.size()
	of := s.bySubject[event.about.key]
	delete(of, event.id)
	if len(of) == 0 {
		delete(s.bySubject, event.about.key)
	}
}

// expire drops the events from before an instant, which no window reaches.
func (s *eventStore) expire(before int64) {
	for len(s.oldest) > 0 && s.oldest[0].at < before {
		s.remove(s.oldest[0])
	}
}

// drop drops what one signal brought.
func (s *eventStore) drop(signal string) {
	for id, event := range s.byID {
		if id.signal == signal {
			s.remove(event)
		}
	}
}
