package main

import (
	"context"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// Wails maps false to NSTerminateCancel, and on the other platforms goes on running. Ask it again after the drain
// rather than waiting in applicationShouldTerminate: for work that can itself
// need the main run loop. Only the final request enters Wails cleanup.
type quitGate struct {
	approve func() bool
	// prepare asks about the operations that a quit would cut off and stops them. It returns false when the app must go on running. With
	// ask false it only stops them. A signal on again is a person who asked to quit once more.
	prepare func(ask bool, again <-chan struct{}) bool
	// stopNow does as much for a request of the system, in the time that one leaves.
	stopNow func()
	// idle says that prepare and drain have nothing to do.
	idle   func() bool
	drain  func()
	resume func()
	// signals hears what Wails turns into a quit of its own: a SIGTERM or a SIGINT has nobody to ask.
	signals chan os.Signal
	again   chan struct{}
	state   atomic.Uint32
}

const (
	quitIdle uint32 = iota
	quitDraining
	quitReady
)

func newQuitGate(approve func() bool) *quitGate {
	q := new(quitGate)
	q.approve = approve
	q.again = make(chan struct{})
	q.signals = make(chan os.Signal, 1)
	signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
	return q
}

// signaled says whether a signal asked for the quit. Stop returns once a signal that was on its way to Wails has come here too.
func (q *quitGate) signaled() bool {
	if q.signals == nil {
		return false
	}
	signal.Stop(q.signals)
	defer signal.Notify(q.signals, os.Interrupt, syscall.SIGTERM)
	select {
	case <-q.signals:
		return true
	default:
		return false
	}
}

func (q *quitGate) shouldQuit(systemRequest bool) bool {
	// A new application-only Quit cannot resume a cancelled logout, restart,
	// or shutdown. Let Wails finish the original request synchronously.
	if systemRequest {
		if q.approve != nil && !q.approve() {
			return false
		}
		if q.stopNow != nil && q.state.Load() != quitReady {
			q.stopNow()
		}
		return true
	}
	switch q.state.Load() {
	case quitReady:
		return true
	case quitDraining:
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
	ask := !q.signaled()
	if q.state.CompareAndSwap(quitIdle, quitDraining) {
		go func() {
			if q.prepare != nil && !q.prepare(ask, q.again) {
				q.state.Store(quitIdle)
				return
			}
			if q.drain != nil {
				q.drain()
			}
			q.state.Store(quitReady)
			q.resume()
		}()
	}
	return false
}

// systemQuitLimit is what a logout, a restart or a shutdown waits for operations that were asked to stop. macOS asks the person about an
// app that takes long, and Windows ends one after five seconds.
const systemQuitLimit = 4 * time.Second

// guard has a quit ask about the operations it would cut off. It never depends on the answer of a window: with none to ask in, they are
// stopped and the quit goes on.
func (q *quitGate) guard(endings *actions.Endings) {
	var everything actions.EndScope
	q.idle = func() bool { return q.drain == nil && len(endings.Running(everything)) == 0 }
	q.stopNow = func() {
		ctx, cancel := context.WithTimeout(context.Background(), systemQuitLimit)
		defer cancel()
		endings.StopNow(ctx, everything)
	}
	q.prepare = func(ask bool, again <-chan struct{}) bool {
		if !ask {
			q.stopNow()
			return true
		}
		_, err := endings.Prepare(context.Background(), actions.Ending{Scope: everything, Verb: "Quit", Do: "quit", Certain: true}, again)
		return err == nil
	}
}
