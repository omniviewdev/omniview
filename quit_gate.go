package main

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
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
	drain    func()
	resume   func()
	// signals hears what Wails turns into a quit of its own.
	signals chan os.Signal
	again   chan struct{}
	// abandon ends the process of a quit that a signal asked for and that did not end by itself. It hears what held it.
	abandon func(during string)

	mu    sync.Mutex
	state quitState
	// doing is what the quit is at, for the line of a quit that is abandoned.
	doing string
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

// signalQuitLimit is how long the quit that a signal asks for may take in all. What that quit runs has bounds of its own below this one,
// and the process ends here when one of them did not hold.
const signalQuitLimit = 20 * time.Second

// at says what the quit is doing now.
func (q *quitGate) at(doing string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.doing = doing
}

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
	q.at("asking about the running operations")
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
		q.at("stopping the running operations")
		q.stopNow()
	}
	if q.drain != nil {
		q.drain()
	}
	q.mu.Lock()
	q.state = quitReady
	q.doing = "closing the application"
	q.mu.Unlock()
	q.resume()
}

// systemQuitLimit is what a logout, a restart or a shutdown waits for operations that were asked to stop. macOS asks the person about an
// app that takes long, and Windows ends one after five seconds.
const systemQuitLimit = 4 * time.Second

// guard has a quit ask about the operations it would cut off. It never depends on the answer of a window: with none to ask in, they are
// stopped and the quit goes on. A SIGTERM or a SIGINT, whenever it comes, has nobody to ask. The gate hears it itself, because the quit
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
		return err == nil
	}
}

// listen takes the signals once the application runs. Before that nothing can quit it, and a signal ends the process as it does any other.
func (q *quitGate) listen() {
	signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
	go q.hear()
}

func (q *quitGate) hear() {
	var bound sync.Once
	for range q.signals {
		// From the first signal on: a signal asks for an end, whatever holds the ordered way to it.
		bound.Do(func() {
			time.AfterFunc(signalQuitLimit, func() {
				if q.abandon == nil {
					return
				}
				q.mu.Lock()
				doing := q.doing
				q.mu.Unlock()
				q.abandon(doing)
			})
		})
		q.begin(true)
	}
}
