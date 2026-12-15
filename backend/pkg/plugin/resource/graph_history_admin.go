package resource

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
)

// graphHistoryCloseTimeout is how long shutdown waits for the history to write what it holds.
const graphHistoryCloseTimeout = 5 * time.Second

// graphHistoryStore is what the admin service keeps the history with: the sink it flushes and closes, and the maintenance it asks to expire, clear, redact and
// compact. It reads nothing of the graph: what it needs to know of the history it asks the hub.
type graphHistoryStore interface {
	graphhistory.Sink
	graphhistory.Maintenance
}

// GraphHistoryAdminService is what a person does to the history, at a window of the host: clears the history a
// connection recorded into, removes or keeps the details recorded of a type before its plugin declared it sensitive,
// and gives the room of deleted history back to the disk. It also keeps the history within the retention the person set,
// in a loop that starts and ends with the service, and it is the one service that closes the history when the host shuts
// down. The size the person set is the history's to keep, one environment at a time: the ingest gives it as the cap of each.
//
// Only a window of the host may call it: a call from any other caller is refused before it touches the history or the
// host's record. What it lists it reads from the host's own record, and no call of it reads a resource of the history.
//
// It shares one admission with [GraphQueryService], which reads the history: the same slots, the same deadlines and
// the same words for what failed.
type GraphHistoryAdminService struct {
	*GraphHistoryAdmission
	hub *graphquery.Hub
	// presence is the host's own question of the history, which this service alone asks: it is no read for a caller and is handed to nothing that reads for a window.
	presence      *graphquery.Presence
	store         graphHistoryStore
	activity      GraphHistoryActivity
	maintenance   graphHistoryMaintenance
	redactTimeout time.Duration
	diskFree      func() (uint64, error)
	// openFailed says that the history failed the last time what keeps it asked whether it is open, so that a failure no class names is reported when the history begins to fail and
	// not at every pass of the loop that asks again.
	openFailed atomic.Bool
}

// NewGraphHistoryAdminService returns the service over the admission it shares with the service that reads the
// graph, the hub that tells it whether the history can be used, and the host's own question of the history ([graphquery.Presence]), which no service that reads for a
// window is given. The activity, which may be nil, shows the long work of the history in the host's activity list.
func NewGraphHistoryAdminService(
	admission *GraphHistoryAdmission, hub *graphquery.Hub, presence *graphquery.Presence, store graphHistoryStore, activity GraphHistoryActivity,
	options ...GraphHistoryAdminOption,
) *GraphHistoryAdminService {
	service := &GraphHistoryAdminService{
		GraphHistoryAdmission: admission, hub: hub, presence: presence, store: store, activity: activity,
		maintenance:   graphHistoryMaintenance{mu: sync.Mutex{}, cancel: nil, done: nil, wake: make(chan struct{}, 1)},
		redactTimeout: graphHistoryRedactTimeout, diskFree: nil, openFailed: atomic.Bool{},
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
	if err := s.store.Flush(ctx); err != nil &&
		!errors.Is(err, graphhistory.ErrUnavailable) && !errors.Is(err, graphhistory.ErrClosed) {
		s.log.Warnw(ctx, "graph history could not write what it held", "errorClass", telemetryutil.ErrorClass(err))
	}
	return errors.Join(ingestErr, s.store.Close(ctx))
}

// serve runs a call of the person's choices about the history, and of the reads that show what a choice is about. Only a window the host created itself may make it:
// a page of a browser and a session of the audit gateway are refused, as is every other kind of caller.
func (s *GraphHistoryAdminService) serve(
	ctx context.Context, operation string, target graphquery.Target, timeout time.Duration, run func(context.Context, *graphHistoryCall) error,
) error {
	return s.serveWith(ctx, s.realm, operation, target, timeout, true, s.requireHost, run)
}

// requireHost is the caller rule of the service: only a window the host created itself may ask.
func (s *GraphHistoryAdminService) requireHost(ctx context.Context) error {
	return requireHostWindow(ctx, s.realm)
}

// open says whether the history can be used by what keeps it: the person has it on and it is open. What keeps the history works in no caller's call, so it asks the host's own
// question, which is no read of a caller and is told to no window. A failure that no class names is reported once, when the history begins to fail, and not at every pass of the
// loop that asks again: the hub words it, and reports what it cannot class.
func (s *GraphHistoryAdminService) open(ctx context.Context) bool {
	if !s.settings.Active() {
		return false
	}
	open, err := s.presence.Open(ctx)
	if err != nil {
		if ctx.Err() == nil && !s.openFailed.Swap(true) {
			_ = s.hub.Words(ctx, graphquery.OperationInfo, err)
		}
		return false
	}
	s.openFailed.Store(false)
	return open
}

// available says whether the history can serve the connection of a call: the hub says the same to a window that asked first, so that a window that asked is never
// refused. What it answers is in the host's words.
func (s *GraphHistoryAdminService) available(ctx context.Context, operation string, target graphquery.Target) error {
	info, err := s.hub.Info(ctx, principalOf(ctx), graphquery.InfoRequest{PluginID: target.PluginID, Route: target.Route})
	if err != nil {
		return err
	}
	if !info.Available {
		return s.hub.Words(ctx, operation, graphhistory.Unavailable(graphhistory.Reason(info.Reason)))
	}
	return nil
}

// backendError turns what the history returned into the host's words: the hub's, so that a window is told one thing whichever service it asked.
func (s *GraphHistoryAdminService) backendError(ctx context.Context, operation string, err error) error {
	return s.hub.Words(ctx, operation, err)
}
