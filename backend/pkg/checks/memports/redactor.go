package memports

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
)

// errUnavailable is what a Redactor returns for a name that a test made it fail for.
var errUnavailable = errors.New("the redactor cannot answer")

// Redactor is a checks.Redactor that keeps every value, except for the names a test told it to withhold, which it refuses
// with ErrWithheld, and the names it was told to fail for, which it cannot answer for. It records every name it was asked
// about.
type Redactor struct {
	mu       sync.Mutex
	withheld map[string]struct{}
	failing  map[string]struct{}
	asked    []string
}

var _ checks.Redactor = (*Redactor)(nil)

// NewRedactor returns a redactor that keeps everything.
func NewRedactor() *Redactor {
	r := new(Redactor)
	r.withheld = make(map[string]struct{})
	r.failing = make(map[string]struct{})
	return r
}

// Withhold makes the redactor refuse the values of these names.
func (r *Redactor) Withhold(names ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		r.withheld[name] = struct{}{}
	}
}

// Fail makes the redactor fail to answer for these names.
func (r *Redactor) Fail(names ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, name := range names {
		r.failing[name] = struct{}{}
	}
}

// Redact implements checks.Redactor.
func (r *Redactor) Redact(_ context.Context, _ *checks.Subject, name string, value json.RawMessage) (json.RawMessage, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.asked = append(r.asked, name)
	if _, ok := r.withheld[name]; ok {
		return nil, checks.ErrWithheld
	}
	if _, ok := r.failing[name]; ok {
		return nil, errUnavailable
	}
	return value, nil
}

// Asked returns the names the redactor was asked about, in order.
func (r *Redactor) Asked() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.asked)
}
