package desktop

import (
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	hub "github.com/omniviewdev/omniview/backend/pkg/signals"
)

// Observe is how the service asks the hub for a watch.
type Observe = func(invocation.Principal, hub.ObserveRequest, hub.Sink) (*hub.Interest, error)

// WrapObserve puts a step of a test around the service's asking the hub for a watch. It is called before any watch is. It is no method, so that the service of a test has the
// methods of the one that is bound.
func WrapObserve(s *Service, wrap func(Observe) Observe) { s.observe = wrap(s.observe) }
