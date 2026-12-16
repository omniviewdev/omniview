package plugin

import (
	"context"
	"sync"

	logging "github.com/omniviewdev/plugin-sdk/log"
)

// phaseWatch tells those that watch the plugins that the phase of a plugin changed. It holds no goroutine and no timer: a change calls each subscriber where it happened. Its zero value works.
type phaseWatch struct {
	mu   sync.Mutex
	next uint64
	subs map[uint64]func()
}

// subscribe adds changed to those that are told, and answers the function that takes it away again. The function may be called more than once.
func (w *phaseWatch) subscribe(changed func()) func() {
	w.mu.Lock()
	w.next++
	id := w.next
	if w.subs == nil {
		w.subs = make(map[uint64]func())
	}
	w.subs[id] = changed
	w.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			w.mu.Lock()
			delete(w.subs, id)
			w.mu.Unlock()
		})
	}
}

// notify calls each subscriber. No lock of the watch is held while it does, so that a subscriber may subscribe, or stop itself, in its call.
func (w *phaseWatch) notify(logger logging.Logger) {
	w.mu.Lock()
	told := make([]func(), 0, len(w.subs))
	for _, changed := range w.subs {
		told = append(told, changed)
	}
	w.mu.Unlock()
	for _, changed := range told {
		callPhaseObserver(logger, changed)
	}
}

func callPhaseObserver(logger logging.Logger, changed func()) {
	defer func() {
		if recover() != nil {
			logger.Warnw(context.Background(), "plugin phase observer panicked")
		}
	}()
	changed()
}

// OnPluginPhaseChange calls changed after the phase of a plugin changed: the plugin started, stopped, failed or was replaced. It answers the function that stops the calls.
//
// What a plugin may borrow of the connections of another follows which plugins run, and what each declares ([pluginManager.BorrowedConnections]), so the MCP relay lists the tools of a borrowing plugin by it
// and wants to know when it changes. The callback runs synchronously after the record and state machine locks are released.
func (pm *pluginManager) OnPluginPhaseChange(changed func()) func() {
	return pm.phases.subscribe(changed)
}
