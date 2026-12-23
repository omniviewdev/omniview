package memports

import (
	"context"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/check/eval"
)

// boundKey names one binding of one subject.
type boundKey struct {
	connection, key, name string
}

// Asked is one binding that an engine asked a Bindings for.
type Asked struct {
	Connection, Key, Check, Name string
}

// Bindings is a checks.Bindings that answers from what a test set. A binding that was not set cannot be read, with the
// reason unavailable, as one that a host has not read yet. It records what it was asked and what it was told changed.
type Bindings struct {
	kinds []check.Kind

	mu      sync.Mutex
	values  map[boundKey]eval.BindingValue
	asked   []Asked
	changed []string
}

var _ checks.Bindings = (*Bindings)(nil)

// NewBindings returns bindings of these kinds with no values.
func NewBindings(kinds ...check.Kind) *Bindings {
	b := new(Bindings)
	b.kinds = slices.Clone(kinds)
	b.values = make(map[boundKey]eval.BindingValue)
	return b
}

// Kinds implements checks.Bindings.
func (b *Bindings) Kinds() []check.Kind { return slices.Clone(b.kinds) }

// Set gives the value of the binding name of the object key of a connection. The value is not copied: a test does not
// change its lists afterwards. It tells the engine nothing: see checks.Engine.Rejudge.
func (b *Bindings) Set(connection, key, name string, value eval.BindingValue) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.values[boundKey{connection: connection, key: key, name: name}] = value
}

// Binding implements checks.Bindings.
func (b *Bindings) Binding(_ context.Context, subject *checks.Subject, request eval.BindingRequest) (eval.BindingValue, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, Asked{Connection: subject.Connection, Key: subject.Key, Check: request.Check, Name: request.Name})
	value, ok := b.values[boundKey{connection: subject.Connection, key: subject.Key, name: request.Name}]
	if !ok {
		value.Reason = check.ReasonUnavailable
	}
	return value, nil
}

// Changed implements checks.Bindings.
func (b *Bindings) Changed(connection string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.changed = append(b.changed, connection)
}

// Asked returns what was asked since the last call of Asked, in the order it was.
func (b *Bindings) Asked() []Asked {
	b.mu.Lock()
	defer b.mu.Unlock()
	asked := b.asked
	b.asked = nil
	return asked
}

// Changes returns the connections that Changed named since the last call of Changes, in the order it did.
func (b *Bindings) Changes() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	changed := b.changed
	b.changed = nil
	return changed
}
