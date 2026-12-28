package quit

import (
	"cmp"
	"context"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Wails maps false to NSTerminateCancel, and on the other platforms goes on running. Ask it again after the drain
// rather than waiting in applicationShouldTerminate: for work that can itself
// need the main run loop. Only the final request enters Wails cleanup.
type Gate struct {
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
	// system says that a quit the system asked for was heard.
	system atomic.Bool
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

// SignalLimit is how long the quit that a signal asks for may take in all, and the process ends here when it has not. What that quit
// runs has bounds of its own, which in a row come to 15 s: the running operations 4 s (systemQuitLimit), the MCP server 5 s, then the
// plugins (5 s for all their remote work, the ending of credential leases in it) and the terminals (5 s) side by side, and 1 s for
// telemetry. Not bounded by themselves: the controllers' own steps of a plugin's stop and the plugins' lifecycle locks.
const SignalLimit = 20 * time.Second

// abandonLimit is how long the last words of an abandoned quit may take.
const abandonLimit = 2 * time.Second

// BeforeExit names what a signal that ends the process before the gate stands must close first.
func (q *Gate) BeforeExit(closing func()) { q.closing.Store(&closing) }

// Stand says that all a quit runs is there.
func (q *Gate) Stand() { q.unready.Store(false) }

// Running says that the application runs. A platform can say so again: GTK's "activate" comes with another launch too.
func (q *Gate) Running() { q.start.Do(func() { close(q.started) }) }

// takeSignals has the gate, and not Wails, hear SIGTERM and SIGINT: the quit that Wails makes of one looks like a person's. Until the
// gate stands, one ends the process: a start that hangs must not ignore it.
func (q *Gate) takeSignals(options *application.Options) {
	options.DisableDefaultSignalHandler = true
	q.unready.Store(true)
	signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
	go q.hear()
}

// EndNow says what held a quit, ends what would outlive it and exits, in abandonLimit whether or not the first two came to an end: a disk
// that hangs holds a log line, and the records that the ending of processes is locked behind.
func EndNow(report, kill, exit func()) {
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

// Leaving says that a quit is under way that nobody can take back any more.
func (q *Gate) Leaving() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.state == quitDraining || q.state == quitReady
}

// BySystem says that the system asked for a quit, by a signal or a session's end: nothing may start the app again after it.
func (q *Gate) BySystem() bool { return q.system.Load() }

// At says what the quit is doing now.
func (q *Gate) At(doing string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.doing = doing
}

// Steps are what the host does as a quit goes on.
type Steps struct {
	Declined func()
	Tell     func(resourcev2.ActivityPresentation) error
	Drain    func()
	Abandon  func(during string)
	Resume   func()
}

// SetSteps gives the gate the host's steps. The host calls it once, before the gate stands.
func (q *Gate) SetSteps(steps Steps) {
	if q.resume != nil {
		panic("the steps of the quit are set twice")
	}
	q.declined, q.tell, q.drain, q.abandon, q.resume = steps.Declined, steps.Tell, steps.Drain, steps.Abandon, steps.Resume
}

// SetSave gives the gate what writes the session when a signal ends the app. The host calls it once, before the gate stands.
func (q *Gate) SetSave(save func()) {
	if q.save != nil {
		panic("the save of the quit is set twice")
	}
	q.save = save
}

func newQuitGate(approve func() bool) *Gate {
	q := new(Gate)
	q.approve = approve
	q.again = make(chan struct{})
	q.started = make(chan struct{})
	q.exit = func() { os.Exit(1) }
	q.signals = make(chan os.Signal, 1)
	return q
}

func (q *Gate) shouldQuit(systemRequest bool) bool {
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
		q.system.Store(true)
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
func (q *Gate) begin(urgent bool) {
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

func (q *Gate) quit(ctx context.Context) {
	if ctx.Err() != nil && q.started != nil {
		q.At("waiting for the application to start")
		<-q.started
	}
	q.At("asking about the running operations")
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
		q.At("stopping the running operations")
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

// Guard has a quit ask about the operations it would cut off. Where no window can ask, they are stopped and the quit goes on, unless
// something is unsaved: then the app stays open. A SIGTERM or a SIGINT, whenever it comes, has nobody to ask. The gate hears it itself, because the quit
// that Wails makes of the first one looks like a person's, and it makes none of the next.
func (q *Gate) Guard(endings *actions.Endings) {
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
	// Short, so that a row of the bell does not cut it.
	said.Title = "Not quit"
	said.Message = "The question could not be shown. Save or discard your changes first: " + where
	return said
}

func (q *Gate) hear() {
	var bound sync.Once
	for range q.signals {
		if q.unready.Load() {
			if closing := q.closing.Load(); closing != nil {
				(*closing)()
			}
			q.exit()
			continue
		}
		q.system.Store(true)
		// From the first signal on: a signal asks for an end, whatever holds the ordered way to it.
		bound.Do(func() {
			if q.save != nil {
				go q.save()
			}
			time.AfterFunc(SignalLimit, func() {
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
