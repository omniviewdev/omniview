package resource

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
)

// graphHistoryCloseTimeout is how long shutdown waits for the history to write what it holds.
const graphHistoryCloseTimeout = 5 * time.Second

// GraphHistoryAdminService is what a person does to the history, at a window of the host: clears the history a
// connection recorded into, removes or keeps the details recorded of a type before its plugin declared it sensitive,
// and gives the room of deleted history back to the disk. It also keeps the history within the retention and the size
// the person set, in a loop that starts and ends with the service, and it is the one service that closes the history
// when the host shuts down.
//
// Only a window of the host may call it: a call from any other caller is refused before it touches the history or the
// host's record. What it lists it reads from the host's own record, and no call of it reads a resource of the history.
//
// It shares one admission with [GraphHistoryService], which reads the history: the same slots, the same deadlines and
// the same words for what failed.
type GraphHistoryAdminService struct {
	*GraphHistoryAdmission
	activity      GraphHistoryActivity
	maintenance   graphHistoryMaintenance
	redactTimeout time.Duration
	diskFree      func() (uint64, error)
}

// NewGraphHistoryAdminService returns the service over the admission it shares with the service that reads the
// history. The activity, which may be nil, shows the long work of the history in the host's activity list.
func NewGraphHistoryAdminService(
	admission *GraphHistoryAdmission, activity GraphHistoryActivity, options ...GraphHistoryAdminOption,
) *GraphHistoryAdminService {
	service := &GraphHistoryAdminService{
		GraphHistoryAdmission: admission, activity: activity,
		maintenance:   graphHistoryMaintenance{mu: sync.Mutex{}, cancel: nil, done: nil, wake: make(chan struct{}, 1)},
		redactTimeout: graphHistoryRedactTimeout, diskFree: nil,
	}
	for _, option := range options {
		option(service)
	}
	if admission.ingest != nil {
		wake := service.wakeMaintenance
		admission.ingest.settingsChanged.Store(&wake)
	}
	return service
}

// ServiceShutdown stops maintenance and drains ingest before flushing and closing the backend.
// The relay and resource controller shut down first to publish terminal action observations.
func (s *GraphHistoryAdminService) ServiceShutdown() error {
	s.stopMaintenance()
	ctx, cancel := context.WithTimeout(context.Background(), graphHistoryCloseTimeout)
	defer cancel()
	ingestErr := s.ingest.Shutdown(ctx)
	if err := s.backend.Flush(ctx); err != nil &&
		!errors.Is(err, graphhistory.ErrUnavailable) && !errors.Is(err, graphhistory.ErrClosed) {
		s.log.Warnw(ctx, "graph history could not write what it held", "errorClass", telemetryutil.ErrorClass(err))
	}
	return errors.Join(ingestErr, s.backend.Close(ctx))
}
