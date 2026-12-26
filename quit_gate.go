package main

import (
	"cmp"
	"context"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Wails maps false to NSTerminateCancel, and on the other platforms goes on running. Ask it again after the drain
// rather than waiting in applicationShouldTerminate: for work that can itself
// need the main run loop. Only the final request enters Wails cleanup.
type quitGate struct {
	approve func() bool
	// prepare asks about the operations that a quit would cut off and stops them. It returns false when the app must go on running. The end
	// of ctx ends the question and the wait. A signal on again is a person who asked to quit once more.
	prepare func(ctx context.Context, again <-chan struct{}) bool
	// stopNow does as much for a request of the system, in the time that one leaves, and asks nobody.
	stopNow func()
	// idle says that prepare and drain have nothing to do.
	idle func() bool
	// declined hears that the person took a quit back.
	declined func()
	// tell says to the person, in the app, why a quit that they asked for did not happen.
	tell   func(resourcev2.ActivityPresentation) error
	drain  func()
	resume func()
	// signals hears what Wails turns into a quit of its own.
	signals chan os.Signal
	again   chan struct{}

	mu    sync.Mutex
	state quitState
	// hurry ends the question or the wait that is open: the system will not wait for a person.
	hurry context.CancelFunc
}

type quitState uint8

const (
	quitIdle quitState = iota
	quitPreparing
	quitDraining
	quitReady
)

func newQuitGate(approve func() bool) *quitGate {
	q := new(quitGate)
	q.approve = approve
	q.again = make(chan struct{})
	q.signals = make(chan os.Signal, 1)
	return q
}

func (q *quitGate) shouldQuit(systemRequest bool) bool {
	q.mu.Lock()
	state, hurry := q.state, q.hurry
	q.mu.Unlock()
	if state == quitReady {
		return true
	}
	// A new application-only Quit cannot resume a cancelled logout, restart,
	// or shutdown. Let Wails finish the original request synchronously.
	if systemRequest {
		if q.approve != nil && !q.approve() {
			return false
		}
		// It ends here, so the quit that a person asked for has nothing left to do.
		q.mu.Lock()
		q.state = quitReady
		q.mu.Unlock()
		if hurry != nil {
			hurry()
		}
		if q.stopNow != nil {
			q.stopNow()
		}
		return true
	}
	if state != quitIdle {
		select {
		case q.again <- struct{}{}:
		default:
		}
		return false
	}
	if q.approve != nil && !q.approve() {
		return false
	}
	if q.idle != nil && q.idle() {
		return true
	}
	q.begin(false)
	return false
}

// begin prepares the quit and asks Wails for it again. With urgent it asks no person, and ends a question or a wait that is open.
func (q *quitGate) begin(urgent bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.state != quitIdle {
		if urgent && q.hurry != nil {
			q.hurry()
		}
		return
	}
	ctx, hurry := context.WithCancel(context.Background())
	if urgent {
		hurry()
	}
	q.state, q.hurry = quitPreparing, hurry
	go q.quit(ctx)
}

func (q *quitGate) quit(ctx context.Context) {
	allowed := q.prepare == nil || ctx.Err() == nil && q.prepare(ctx, q.again)
	q.mu.Lock()
	urgent := ctx.Err() != nil
	q.hurry()
	q.hurry = nil
	if q.state == quitReady {
		q.mu.Unlock()
		return
	}
	q.state = quitDraining
	if !allowed && !urgent {
		q.state = quitIdle
	}
	q.mu.Unlock()
	if !allowed && !urgent {
		return
	}
	if urgent && q.stopNow != nil {
		q.stopNow()
	}
	if q.drain != nil {
		q.drain()
	}
	q.mu.Lock()
	q.state = quitReady
	q.mu.Unlock()
	q.resume()
}

// systemQuitLimit is what a logout, a restart or a shutdown waits for operations that were asked to stop. macOS asks the person about an
// app that takes long, and Windows ends one after five seconds.
const systemQuitLimit = 4 * time.Second

// guard has a quit ask about the operations it would cut off. Where no window can ask, they are stopped and the quit goes on, unless
// something is unsaved: then the app stays open. A SIGTERM or a SIGINT, whenever it comes, has nobody to ask. The gate hears it itself, because the quit
// that Wails makes of the first one looks like a person's, and it makes none of the next.
func (q *quitGate) guard(endings *actions.Endings) {
	q.idle = func() bool { return q.drain == nil && endings.EndIdle() }
	q.stopNow = func() {
		ctx, cancel := context.WithTimeout(context.Background(), systemQuitLimit)
		defer cancel()
		endings.StopNow(ctx)
	}
	q.prepare = func(ctx context.Context, again <-chan struct{}) bool {
		var everything actions.EndScope
		_, err := endings.Prepare(ctx, actions.Ending{Scope: everything, Verb: "Quit", Do: "quit", Certain: true}, again)
		if err != nil && ctx.Err() == nil && q.declined != nil {
			q.declined()
		}
		if err != nil && ctx.Err() == nil && q.tell != nil && endings.Unsaved != nil && apperror.ForResource(err, "").Code == apperror.CodeConfirmationUnavailable {
			// A message that cannot be kept changes nothing: the app stays open all the same.
			_ = q.tell(notQuit(endings.Unsaved()))
		}
		return err == nil
	}
}

// namedTabs is how many tabs a refused quit names.
const namedTabs = 5

// notQuit says that a quit was refused because nothing could ask about what is unsaved, and where that is.
func notQuit(unsaved []actions.Draft) resourcev2.ActivityPresentation {
	titles := make([]string, 0, namedTabs)
	for _, draft := range unsaved[:min(len(unsaved), namedTabs)] {
		titles = append(titles, cmp.Or(strings.TrimSpace(draft.Title), "A tab with no title"))
	}
	where := strings.Join(titles, ", ")
	if more := len(unsaved) - namedTabs; more > 0 {
		where += " and " + strconv.Itoa(more) + " more"
	}
	var said resourcev2.ActivityPresentation
	said.Title = "Not quit: the question could not be shown."
	said.Message = "Save or discard your changes first: " + where
	return said
}

// listen takes the signals once the application runs. Before that nothing can quit it, and a signal ends the process as it does any other.
func (q *quitGate) listen() {
	signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
	go q.hear()
}

func (q *quitGate) hear() {
	for range q.signals {
		q.begin(true)
	}
}
