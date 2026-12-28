package mcprelay

import (
	"context"
	"crypto/sha256"
	"maps"
	"sync"
	"time"
)

// request is what an agent asked for: the same for an equal request of the same agent, whatever a group of tools finds for it later.
type request struct {
	session, tool, connection string
	arguments                 [sha256.Size]byte
}

// change is the request without who asks: an agent that connected anew asks from another session.
func (r request) change() request {
	r.session = ""
	return r
}

// agentCall is one call of a request. It goes on, asks a person, or runs its write; requests holds which.
type agentCall struct {
	request request
	// client is the name of the program that sent it.
	client string
	// long says that its question has the long time.
	long bool
	// number tells the newer of two calls.
	number uint64
	// plugin and connection are what its question is about, the plugin being the one that owns the connection.
	plugin, connection string
	// end ends its question; nil while none waits for an answer.
	end context.CancelCauseFunc
	// runs says that its write began.
	runs bool
	// over, where the call has a record of its own, says that its write has ended: the record can end before the call returns from it.
	over func() bool
	// replaced says that the agent asked for the same again, and that the later call got to its question or its write.
	replaced bool
	// said is when a person said yes to its change.
	said time.Time
}

// requests holds the calls of agents that are not over, and keeps one rule: an equal request is one question and one run. A call that asks or begins ends the question of
// an older equal one, which then goes no further at whatever stage it is; while an equal one runs, of any agent, it is refused; when that one is over, it is a request like any other, but for one that a person stopped (stoppedFor).
type requests struct {
	mu     sync.Mutex
	number uint64
	calls  map[*agentCall]struct{}
	// stopped holds when a person stopped a change, whoever asked for it.
	stopped map[request]time.Time
	// refused holds how often a person said no to an agent in a row.
	refused map[asker]refusals
}

// asker is whom a person said no to: the program, by its name, which every session of it has, and the session only where it
// gives no name. A client may begin a session for each call and need not end any, so a count by session never comes to a pause.
type asker struct{ client, session string }

func askerOf(call *agentCall) asker {
	if call.client != "" {
		return asker{client: call.client, session: ""}
	}
	return asker{client: "", session: call.request.session}
}

// refusals are the nos in a row to one asker.
type refusals struct {
	count int
	// last is when the latest of them was said.
	last time.Time
}

const (
	// refusalLimit is how many nos in a row pause an agent. A question that nobody answered is no no: it says that nobody was there.
	refusalLimit = 3
	// refusalPause is how long the pause is, and how long a no counts.
	refusalPause = 10 * time.Minute
)

// lapsed says that the latest no is so long ago that none of them counts.
func (r refusals) lapsed() bool { return time.Since(r.last) >= refusalPause }

// said counts the answer of a person to an agent.
func (r *requests) said(call *agentCall, yes bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if yes {
		delete(r.refused, askerOf(call))
		return
	}
	maps.DeleteFunc(r.refused, func(_ asker, held refusals) bool { return held.lapsed() })
	held := r.refused[askerOf(call)]
	if held.count == refusalLimit {
		return // to a question that was open when the pause began
	}
	held.count++
	held.last = time.Now()
	if r.refused == nil {
		r.refused = map[asker]refusals{}
	}
	r.refused[askerOf(call)] = held
}

// pausedLocked says that nobody is asked for the agent of a call.
func (r *requests) pausedLocked(call *agentCall) bool {
	held := r.refused[askerOf(call)]
	return held.count == refusalLimit && !held.lapsed()
}

// waitsLong gives the call the one long question that an agent has, unless another call of it has that. The rest have the short time, so
// that a few agents do not hold every place in the line.
func (r *requests) waitsLong(call *agentCall) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for other := range r.calls {
		if other != call && other.long && !other.replaced && other.request.session == call.request.session {
			return false
		}
	}
	call.long = true
	return true
}

// stoppedFor is how long the Stop of a person is a no: an equal change is asked about until then, whatever the rules let run, since the first may still be at work.
const stoppedFor = 10 * time.Minute

// enter takes a call in, until leave.
func (r *requests) enter(of request, client string) *agentCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.number++
	call := &agentCall{request: of, client: client, long: false, number: r.number, plugin: "", connection: "", end: nil, runs: false, over: nil, replaced: false, said: time.Time{}}
	if r.calls == nil {
		r.calls = map[*agentCall]struct{}{}
	}
	r.calls[call] = struct{}{}
	return call
}

func (r *requests) leave(call *agentCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.calls, call)
}

// claimLocked is the rule, for a call that is to ask or to begin. It answers whether the question of another call ended for it.
func (r *requests) claimLocked(call *agentCall) (bool, error) {
	if call.replaced {
		return false, errConsentRepeated
	}
	for other := range r.calls {
		if other != call && other.runs && (other.over == nil || !other.over()) && other.request.change() == call.request.change() {
			return false, errConsentRunning
		}
	}
	ended := false
	for other := range r.calls {
		if other.request == call.request && other.number < call.number {
			other.replaced = true
			if other.end != nil {
				other.end(errConsentRepeated)
				ended = true
			}
		}
	}
	return ended, nil
}

// ask has the call wait for a person's answer about a connection of a plugin, until answered. end ends the question.
func (r *requests) ask(call *agentCall, plugin, connection string, end context.CancelCauseFunc) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pausedLocked(call) {
		return false, errConsentPaused
	}
	ended, err := r.claimLocked(call)
	if err == nil {
		call.plugin, call.connection, call.end = plugin, connection, end
	}
	return ended, err
}

// answered ends the wait of a call, and answers why its question ended before, if something but the answer ended it.
func (r *requests) answered(asked context.Context, call *agentCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	call.end, call.long = nil, false
	return context.Cause(asked)
}

// begin has the call run its write, until it leaves.
func (r *requests) begin(call *agentCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.claimLocked(call); err != nil {
		return err
	}
	if at := r.stoppedAtLocked(call); !at.IsZero() {
		if !call.said.After(at) {
			return errConsentStopped
		}
		delete(r.stopped, call.request.change())
	}
	call.runs = true
	return nil
}

// records takes what says that the write of a call has ended (actions.AgentRun.Ended), before the call begins it.
func (r *requests) records(call *agentCall, over func() bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	call.over = over
}

// ran says that the write of a call is over, though the call has not left.
func (r *requests) ran(call *agentCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	call.runs = false
}

// moved ends the questions that wait about a connection.
func (r *requests) moved(plugin, connection string, why error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for call := range r.calls {
		if call.end != nil && connection != "" && call.plugin == plugin && call.connection == connection {
			call.end(why)
		}
	}
}

// stop keeps that a person stopped the write of a call.
func (r *requests) stop(call *agentCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped == nil {
		r.stopped = map[request]time.Time{}
	}
	for change, at := range r.stopped {
		if time.Since(at) >= stoppedFor {
			delete(r.stopped, change)
		}
	}
	r.stopped[call.request.change()] = time.Now()
}

// stoppedAt is when a person stopped an equal change within stoppedFor, or zero.
func (r *requests) stoppedAt(call *agentCall) time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stoppedAtLocked(call)
}

func (r *requests) stoppedAtLocked(call *agentCall) time.Time {
	at, held := r.stopped[call.request.change()]
	if !held || time.Since(at) >= stoppedFor {
		return time.Time{}
	}
	return at
}

// approved keeps the yes of a person to the change of a call.
func (r *requests) approved(call *agentCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	call.said = time.Now()
}
