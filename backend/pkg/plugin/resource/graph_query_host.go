package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// NewGraphHub returns the hub that reads the history for the host, over the admission its services share: what the caller may read is what the policy says of the
// connections the ingest observes, every resource of an answer is admitted again as a resource of a call is, and the history is open to a call when the person has it
// on and records the connection and no clearing of it is under way. A connection that the history holds nothing of is walked by live, as the connection shows it now, and the
// types of a connection that its plan holds and the ingest does not observe are told from the plan of the ingest. The hub's registry of watches is fed by the ingest: the hub returns
// its inputs to this call, which hands them to the ingest (see [GraphIngest.attachWatches]) and to nothing else, and the registry tells a window that a watch of its has something to
// read through the window's own, and no other's (see [EventGraphWatchChanged]).
func NewGraphHub(reader graphquery.Reader, admission *GraphHistoryAdmission, policy *access.Policy, live graphquery.Live) *graphquery.Hub {
	return newGraphHub(reader, admission, policy, nil, live)
}

// newGraphHub is NewGraphHub over the clock the registry of watches reads and waits on: a test steps one, and the system's is used when it is nil.
func newGraphHub(reader graphquery.Reader, admission *GraphHistoryAdmission, policy *access.Policy, clock graphquery.Clock, live graphquery.Live) *graphquery.Hub {
	var holders graphquery.Holders
	var state graphquery.StateReader
	var linkSource graphquery.LinkSource
	var keys graphquery.KeyPolicy
	var ticks graphquery.Ticks
	if admission.ingest != nil {
		ticks = newGraphWatchTicks(admission.ingest.ctrl, hostWindowsOf(admission.realm))
		holders = admission.ingest
		state = admission.ingest.watchSnapshot
		source := graphLinkSource{ingest: admission.ingest}
		linkSource, keys = source, source
	}
	windows := newGraphWatchWindows(clock)
	hub, upkeep := graphquery.New(graphquery.Config{
		Reader:          reader,
		Policy:          policy,
		Admit:           admission.admitLocation,
		WholePopulation: admission.wholePopulation,
		Gate:            graphQueryGate{settings: admission.settings, ingest: admission.ingest},
		Depth:           admission.settings.NeighbourhoodDepth,
		Report:          graphQueryReporter{log: admission.log},
		Clock:           clock,
		Nudge:           windows.tell,
		State:           state,
		Live:            live,
		Holders:         holders,
		Links:           linkSource,
		Keys:            keys,
		Ticks:           ticks,
	})
	if ingest := admission.ingest; ingest != nil {
		ingest.attachWatches(&graphWatchFeed{upkeep: upkeep, windows: windows, state: newGraphWatchState(ingest, upkeep, ingest.clock)})
	}
	return hub
}

// graphQueryGate is what the host says of the history to the hub: the person's switches, and the clearings of histories that its record holds.
type graphQueryGate struct {
	settings GraphHistorySettings
	ingest   *GraphIngest
}

func (g graphQueryGate) Active() bool { return g.settings.Active() }

func (g graphQueryGate) Enabled(pluginID, connection string) bool {
	// What the host records of itself follows the person's switch of the history as a whole, and no switch of a connection.
	if pluginID == access.HostPlugin && connection == access.HostConnection {
		return true
	}
	return g.settings.Enabled(pluginID, connection)
}

func (g graphQueryGate) ClearedIn(environments []graphhistory.Environment) graphhistory.Instant {
	if g.ingest == nil {
		return ""
	}
	return g.ingest.details.clearedIn(environments)
}

func (g graphQueryGate) ClearingIn(environment graphhistory.Environment) bool {
	if g.ingest == nil {
		return false
	}
	return g.ingest.details.clearingIn(environment)
}

// graphQueryReporter logs what the hub does not tell a window: the class of a failure of the history, and which rule of the seam an answer broke, never the text of an
// error, which may name a path.
type graphQueryReporter struct{ log logging.Logger }

func (r graphQueryReporter) Failed(ctx context.Context, operation string, err error) {
	r.log.Warnw(ctx, "graph history failed", "operation", operation, "errorClass", telemetryutil.ErrorClass(err))
}

func (r graphQueryReporter) Broke(ctx context.Context, operation string, err error) {
	// The text of the error says which rule of the seam was broken in fixed words, and holds nothing of the answer.
	telemetryutil.LogError(ctx, r.log, logging.LevelWarn, "graph history returned an answer that breaks the seam", err, "operation", operation)
}
