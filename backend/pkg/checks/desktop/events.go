package desktop

import (
	"fmt"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// Topic is the event that says findings changed. It carries a revision alone: a window reads again what it shows.
const Topic = "checks:findings"

// quiet is how long after a change it is told, and so the least time between two events.
const quiet = 100 * time.Millisecond

// Events gathers changes into one event.
type Events struct {
	emit func(topic, payload string)

	mu       sync.Mutex
	revision uint64
	// timer is set while a change waits to be told.
	timer  *time.Timer
	closed bool
}

// NewEvents returns what tells the windows through emit, which does not block.
func NewEvents(emit func(topic, payload string)) *Events {
	return &Events{emit: emit, mu: sync.Mutex{}, revision: 0, timer: nil, closed: false}
}

// Changed says that findings changed. It returns at once.
func (e *Events) Changed() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.revision++
	if e.timer == nil {
		e.timer = time.AfterFunc(quiet, e.tell)
	}
}

func (e *Events) tell() {
	e.mu.Lock()
	revision, closed := e.revision, e.closed
	e.timer = nil
	e.mu.Unlock()
	if !closed {
		e.emit(Topic, fmt.Sprintf(`{"revision":%d}`, revision))
	}
}

func (e *Events) close() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.closed = true
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
}

func routeOf(of resource.CheckWatched) resourcev2.AccessRoute {
	return resourcev2.AccessRoute{Connection: of.Connection}
}

// lentTo is the plugin of a check that is not the connection's plugin, and empty for that one's and for a person's own.
func lentTo(connectionPlugin, owner string) string {
	if owner == connectionPlugin || owner == "user" {
		return ""
	}
	return owner
}

func findingAnswer(of resource.CheckWatched, f *checks.Finding) Finding {
	answer := Finding{
		Plugin: of.PluginID, Connection: of.Connection, ID: f.ID, Check: f.Check, CheckVersion: f.Version, Type: f.Type,
		SubjectKey: f.Key, Part: f.Part, Severity: string(f.Severity), DeclaredSeverity: string(f.Declared),
		Message: f.Message, State: string(f.State), StaleCause: "", StaleAt: nil, SuppressedBy: f.SuppressedBy,
		FirstSeen: f.FirstSeen, LastSeen: f.LastSeen, ResolvedAt: nil, Count: int(f.Count), Resolution: "",
	}
	answer.By = lentTo(of.PluginID, f.Plugin)
	if f.Stale != nil {
		at := f.Stale.At
		answer.StaleCause, answer.StaleAt = string(f.Stale.Cause), &at
	}
	if f.State == checks.StateResolved {
		at := f.Resolved
		answer.ResolvedAt = &at
		if n := len(f.Transitions); n != 0 {
			answer.Resolution = string(f.Transitions[n-1].Kind)
		}
	}
	return answer
}

// Wake is what a change of the findings of a connection wakes: what shows its badges, and the windows.
func Wake(badges func(pluginID, connection string), windows *Events) func(pluginID, connection string) {
	return func(pluginID, connection string) {
		badges(pluginID, connection)
		windows.Changed()
	}
}
