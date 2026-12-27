package activity

import (
	"cmp"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// windowFeedInterval is the least time between two sends to one window. A window that has been quiet for that long is told at once.
const windowFeedInterval = 100 * time.Millisecond

// WindowFeeds joins the changes the service publishes into one feed for each attached window. A record that changed more than once
// since the last send is sent once, in its newest view.
type WindowFeeds struct {
	broadcast func(topic string, change Change)

	mu    sync.Mutex
	feeds map[string]*windowFeed
}

type windowFeed struct {
	// send is held across a send, so that a slow one is never overtaken by the next. It is taken before WindowFeeds.mu, which guards
	// every other member and is never held across a send.
	send     sync.Mutex
	window   application.Window
	revision uint64
	records  map[string]Record
	removed  map[string]struct{}
	timer    *time.Timer
	next     time.Time
}

// NewWindowFeeds makes the feeds of a host. A native host gives no broadcast: each window is sent its own feed and no other. A server
// host cannot address one page and gives the way it reaches them all; there the topic, which only one page listens to, separates them.
func NewWindowFeeds(broadcast func(topic string, change Change)) *WindowFeeds {
	return &WindowFeeds{broadcast: broadcast, mu: sync.Mutex{}, feeds: make(map[string]*windowFeed)}
}

// Deliver is the emit of a [Service], which calls it with its lock held: it records the change and never sends.
func (f *WindowFeeds) Deliver(topic string, change Change) {
	f.mu.Lock()
	defer f.mu.Unlock()
	feed := f.feeds[topic]
	if feed == nil {
		return // The subscription ended.
	}
	feed.merge(change)
	if feed.timer == nil {
		feed.timer = time.AfterFunc(time.Until(feed.next), func() { f.flush(topic) })
	}
}

// bind names the window a subscription is sent through. It comes before the subscription is armed.
func (f *WindowFeeds) bind(subscription string, window application.Window) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, topic := range topicsOf(subscription) {
		feed := f.feeds[topic]
		if feed == nil {
			feed = new(windowFeed)
			f.feeds[topic] = feed
		}
		feed.window = window
	}
}

// topicsOf are the topics that a subscription may be sent on. It is sent on one of them.
func topicsOf(subscription string) [2]string {
	return [...]string{changeTopic(subscription), textTopic(subscription)}
}

func (f *WindowFeeds) flushAll(subscription string) {
	for _, topic := range topicsOf(subscription) {
		f.flush(topic)
	}
}

// flush sends what the subscription's window has not been told.
func (f *WindowFeeds) flush(topic string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	feed := f.feeds[topic]
	f.mu.Unlock()
	if feed == nil {
		return
	}
	feed.send.Lock()
	defer feed.send.Unlock()

	f.mu.Lock()
	if f.feeds[topic] != feed || feed.timer == nil {
		f.mu.Unlock()
		return // Closed, or sent by another flush.
	}
	feed.timer.Stop()
	feed.timer = nil
	feed.next = time.Now().Add(windowFeedInterval)
	change, window := feed.take(), feed.window
	f.mu.Unlock()

	if f.broadcast != nil {
		f.broadcast(topic, change)
		return
	}
	window.DispatchWailsEvent(&application.CustomEvent{Name: topic, Data: change, Sender: ""})
}

// close ends the feed of a subscription. What was not sent is dropped.
func (f *WindowFeeds) close(subscription string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, topic := range topicsOf(subscription) {
		f.closeLocked(topic)
	}
}

func (f *WindowFeeds) closeAll() {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for topic := range f.feeds {
		f.closeLocked(topic)
	}
}

func (f *WindowFeeds) closeLocked(topic string) {
	if feed := f.feeds[topic]; feed != nil && feed.timer != nil {
		feed.timer.Stop()
	}
	delete(f.feeds, topic)
}

// merge adds a change that follows what is pending. The last view of a record wins, at an equal revision too: that is how a control is withdrawn.
func (w *windowFeed) merge(change Change) {
	w.revision = change.Revision
	for i := range change.Records {
		if w.records == nil {
			w.records = make(map[string]Record)
		}
		w.records[change.Records[i].ID] = change.Records[i]
	}
	for _, id := range change.RemovedIDs {
		if w.removed == nil {
			w.removed = make(map[string]struct{})
		}
		w.removed[id] = struct{}{}
		delete(w.records, id)
	}
}

func (w *windowFeed) take() Change {
	change := Change{Revision: w.revision, Records: nil, RemovedIDs: slices.Sorted(maps.Keys(w.removed))}
	if len(w.records) != 0 {
		change.Records = slices.SortedFunc(maps.Values(w.records), func(a, b Record) int {
			return cmp.Compare(a.Revision, b.Revision)
		})
	}
	w.records, w.removed = nil, nil
	return change
}
