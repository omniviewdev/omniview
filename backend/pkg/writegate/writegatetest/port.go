// Package writegatetest is a protected connection for the tests of the lanes that ask the gate.
package writegatetest

import (
	"context"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/writegate"
)

// Refusal is what a person reads of a refused send, whichever lane it was in.
const (
	Reason  = "prod-eu is read-only."
	Refusal = Reason + " Nothing was changed."
)

// Cancelled is what a person reads of a send whose caller gave up while the gate was asked.
const Cancelled = "Cancelled before it was sent. Nothing was changed."

// Port refuses every write and every session on one connection, and lets through what only reads and what is on any other.
type Port struct {
	// During runs while the host waits for each answer. The caller can give up in it.
	During func()

	Owner, Connection string
	// After is how many writes and sessions pass before the connection is protected.
	After int

	mu    sync.Mutex
	asked []writegate.Ask
}

// Check is the answer to one send.
func (p *Port) Check(_ context.Context, ask writegate.Ask) error {
	if p.During != nil {
		p.During()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, ask)
	if ask.Owner != p.Owner || ask.Connection != p.Connection || ask.Effect == writegate.Read {
		return nil
	}
	if p.After > 0 {
		p.After--
		return nil
	}
	return writegate.Refuse(Reason)
}

// Asked is every send that was asked about, in order.
func (p *Port) Asked() []writegate.Ask {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}
