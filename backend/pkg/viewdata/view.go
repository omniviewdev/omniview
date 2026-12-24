package viewdata

import (
	"crypto/subtle"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Windows says which window serves an owner, as it is at the moment of asking: the realm of the windows is one. The host tells a window the events of its views through the window that
// this names then, and never through a window that was named when the view opened: a window that was replaced or retired is not the one it was, and a page of a browser whose socket is
// not registered is no other window.
type Windows interface {
	WindowOf(owner string) (application.Window, error)
}

// View is what the delivery asks of the view whose events it holds. Any arm that tells a window what a binding holds implements it for the views of its readers: the delivery
// keeps one queue for each window, whatever the arm, so that the order of what a window is told and the budget of its bytes are the window's, not the arm's.
//
// A View is asked at hand-off, under the window's queue lock and never the other way round: the lock order is emit before the window's queue before the view's own lock, and a view
// that is asked here takes no lock that is above the queue's.
type View interface {
	// ID is stable and unique within the window. It identifies the view for cancellation and for page cursors.
	ID() string
	// Owner is the window the view tells.
	Owner() string
	// Cursors are the view's private pull cursors. Only the queue of the view's window reads and advances them, under its lock.
	Cursors() *Cursors
	// Standing is what the view is at the moment of asking, read under the view's own lock.
	Standing() Standing
	// Detached says that the view was taken out of its upstream. It takes no lock, so that a queue can ask it under its own.
	Detached() bool
	// Admitter names the upstream of the rows. Add pins it to the item; every hand-off asks it for a fresh decision. A view without rows may return nil.
	Admitter() Admitter
}

// Admitter asks the host whether the owner may still be told the rows that an upstream holds. Its value must be comparable: items that carry the same upstream pointer share one
// decision per hand-off.
type Admitter interface {
	// AdmitDelivery uses the same principal, target, stamp validation and refusal path as the publication of the rows, but a batch belongs to only one window.
	AdmitDelivery(owner string) bool
}

// Standing is what a View says of itself under its own lock.
type Standing struct {
	// Closed says that the view was closed.
	Closed bool
	// Detached says that the view was taken out of its upstream.
	Detached bool
	// Unsubscribed says that the page that held the view closed it: it will not pull what is left.
	Unsubscribed bool
	// Revision is the view's delivery revision now. Reset, replacement, failure and close all retire the previous delivery by moving it on.
	Revision uint64
}

// Cursors are the pair of private pull cursors of a view: Current is the one the page holds, and Next the one its last reply offered. A cursor is an opaque, one-reply capability,
// never a Wails client id. The window queue's lock guards both: even after an outbox expires, a pull with the next cursor invalidates the previous one.
type Cursors struct {
	Current string
	Next    string
}

// acknowledge moves the view on to the cursor that its last reply offered, when the page presents it.
func (c *Cursors) acknowledge(cursor string) bool {
	if !sameCursor(cursor, c.Next) {
		return false
	}
	c.Current, c.Next = c.Next, ""
	return true
}

func sameCursor(got, want string) bool {
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}

// Item is one event of a view, given to the delivery of the view's window.
type Item struct {
	// View is the view that made the event.
	View View
	// Revision is the delivery revision of the view when it made the event: the event is of that delivery, and is not told once the view has moved on.
	Revision uint64
	// Event is what the window is told.
	Event Event
	// Bytes is what the event is taken to weigh: its estimated JSON bytes, and at least ControlBytes.
	Bytes int
	// Retained requests delivery of a denial even after retirement or replacement. Neither a denial nor a reset can retain rows, a count or coverage.
	Retained bool
	// Immediate says that the event is not to wait for the interval of the window: its arm has a rhythm of its own, and the data plane adds no second delay to it. It is told with what
	// is pending ahead of it, in order, within the budget of the window's bytes.
	Immediate bool
	// AwaitImmediate lets the next immediate item flush this one with it.
	// A short timer still drains the queue if the producer is interrupted.
	AwaitImmediate bool
	// Done gives back what the event holds (its members, its charge) when the window has been told it, or it is let go. It never calls back into the delivery.
	Done func()
}
