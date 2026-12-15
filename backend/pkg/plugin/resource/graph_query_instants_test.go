package resource

import (
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// boundInstant is an instant of the history as a window is sent it.
func boundInstant(at graphhistory.Instant) graphquery.Instant { return graphquery.Instant(at) }

// boundInstantOf is an instant of the clock as the history names it and a window is sent it.
func boundInstantOf(at time.Time) graphquery.Instant { return boundInstant(graphhistory.InstantOf(at)) }
