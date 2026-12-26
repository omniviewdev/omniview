package mcprelay

import (
	"context"
	"crypto/sha256"
	"sync"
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
	// number tells the newer of two calls.
	number uint64
	// plugin and connection are what its question is about, the plugin being the one that owns the connection.
	plugin, connection string
	// end ends its question; nil while none waits for an answer.
	end context.CancelCauseFunc
	// runs says that its write began.
	runs bool
	// replaced says that the agent asked for the same again, and that the later call got to its question or its write.
	replaced bool
}

// requests holds the calls of agents that are not over, and keeps one rule: an equal request is one question and one run. A call that asks or begins ends the question of
// an older equal one, which then goes no further at whatever stage it is; while an equal one runs, of any agent, it is refused; when that one is over, it is a request like any other.
type requests struct {
	mu     sync.Mutex
	number uint64
	calls  map[*agentCall]struct{}
}

// enter takes a call in, until leave.
func (r *requests) enter(of request) *agentCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.number++
	call := &agentCall{request: of, number: r.number, plugin: "", connection: "", end: nil, runs: false, replaced: false}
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
		if other != call && other.runs && other.request.change() == call.request.change() {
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
	call.end = nil
	return context.Cause(asked)
}

// begin has the call run its write, until it leaves.
func (r *requests) begin(call *agentCall) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.claimLocked(call); err != nil {
		return err
	}
	call.runs = true
	return nil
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
