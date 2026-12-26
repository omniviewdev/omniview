package main

import (
	"context"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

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
	// started is closed once the application runs. A signal that comes before waits for it: nothing can quit the application yet.
	started chan struct{}
	start   sync.Once
	// save writes, at a signal, what the ordered way would write at its end.
	save func()
	// unready says that the gate does not stand yet: what a quit runs is not there, and a signal ends the process with exit.
	unready atomic.Bool
	exit    func()
	// closing is what must be closed before that exit. It is set while signals are already heard.
	closing atomic.Pointer[func()]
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

// signalQuitLimit is how long the quit that a signal asks for may take in all, and the process ends here when it has not. What that quit
// runs has bounds of its own, which in a row come to 15 s: the running operations 4 s (systemQuitLimit), the MCP server 5 s, then the
// plugins (5 s for all their remote work, the ending of credential leases in it) and the terminals (5 s) side by side, and 1 s for
// telemetry. Not bounded by themselves: the controllers' own steps of a plugin's stop and the plugins' lifecycle locks.
const signalQuitLimit = 20 * time.Second

// abandonLimit is how long the last words of an abandoned quit may take.
const abandonLimit = 2 * time.Second

// beforeExit names what a signal that ends the process before the gate stands must close first.
func (q *quitGate) beforeExit(closing func()) { q.closing.Store(&closing) }

// stand says that all a quit runs is there.
func (q *quitGate) stand() { q.unready.Store(false) }

// running says that the application runs. A platform can say so again: GTK's "activate" comes with another launch too.
func (q *quitGate) running() { q.start.Do(func() { close(q.started) }) }

// takeSignals has the gate, and not Wails, hear SIGTERM and SIGINT: the quit that Wails makes of one looks like a person's. Until the
// gate stands, one ends the process: a start that hangs must not ignore it.
func (q *quitGate) takeSignals(options *application.Options) {
	options.DisableDefaultSignalHandler = true
	q.unready.Store(true)
	signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
	go q.hear()
}

// endNow says what held a quit, ends what would outlive it and exits, in abandonLimit whether or not the first two came to an end: a disk
// that hangs holds a log line, and the records that the ending of processes is locked behind.
func endNow(report, kill, exit func()) {
	var last sync.WaitGroup
	last.Go(report)
	last.Go(kill)
	done := make(chan struct{})
	go func() {
		defer close(done)
		last.Wait()
	}()
	select {
	case <-done:
	case <-time.After(abandonLimit):
	}
	exit()
}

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
	q.started = make(chan struct{})
	q.exit = func() { os.Exit(1) }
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
	if ctx.Err() != nil && q.started != nil {
		q.at("waiting for the application to start")
		<-q.started
	}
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

func (q *quitGate) hear() {
	var bound sync.Once
	for range q.signals {
		if q.unready.Load() {
			if closing := q.closing.Load(); closing != nil {
				(*closing)()
			}
			q.exit()
			continue
		}
		// From the first signal on: a signal asks for an end, whatever holds the ordered way to it.
		bound.Do(func() {
			if q.save != nil {
				go q.save()
			}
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
