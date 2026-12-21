package main

import "sync/atomic"

// Wails maps false to NSTerminateCancel. Ask AppKit again after the drain
// rather than waiting in applicationShouldTerminate: for work that can itself
// need the main run loop. Only the final request enters Wails cleanup.
type quitGate struct {
	approve func() bool
	drain   func()
	resume  func()
	state   atomic.Uint32
}

const (
	quitIdle uint32 = iota
	quitDraining
	quitReady
)

func (q *quitGate) shouldQuit(systemRequest bool) bool {
	// A new application-only Quit cannot resume a cancelled logout, restart,
	// or shutdown. Let Wails finish the original request synchronously.
	if systemRequest {
		return q.approve == nil || q.approve()
	}
	switch q.state.Load() {
	case quitReady:
		return true
	case quitDraining:
		return false
	}
	if q.approve != nil && !q.approve() {
		return false
	}
	if q.state.CompareAndSwap(quitIdle, quitDraining) {
		go func() {
			q.drain()
			q.state.Store(quitReady)
			q.resume()
		}()
	}
	return false
}
