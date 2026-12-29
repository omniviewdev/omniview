package instance

import (
	"sync"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// Live holds the descriptor of the running instance as it is now. It is not bound to the page: nothing the page calls
// may replace the authoritative identity and readiness.
type Live struct {
	mu         sync.RWMutex
	descriptor devcontract.InstanceDescriptor
}

// NewLive retains a safe detached snapshot of the selected instance.
func NewLive(descriptor devcontract.InstanceDescriptor) *Live {
	return &Live{mu: sync.RWMutex{}, descriptor: Snapshot(descriptor)}
}

// Info returns authoritative runtime identity without credentials.
func (l *Live) Info() devcontract.InstanceDescriptor {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return Snapshot(l.descriptor)
}

// Update publishes the descriptor after endpoint transitions.
func (l *Live) Update(descriptor devcontract.InstanceDescriptor) {
	snapshot := Snapshot(descriptor)
	l.mu.Lock()
	l.descriptor = snapshot
	l.mu.Unlock()
}
