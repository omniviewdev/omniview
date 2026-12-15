package resource

import (
	"context"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	logging "github.com/omniviewdev/plugin-sdk/log"
)

// NewGraphHub returns the hub that reads the history for the host, over the admission its services share: what the caller may read is what the sources of the
// connection observe (the ingest's reach), every resource of an answer is admitted again as a resource of a call is, and the history is open to a call when the person
// has it on and records the connection and no clearing of it is under way.
func NewGraphHub(reader graphquery.Reader, admission *GraphHistoryAdmission) *graphquery.Hub {
	return graphquery.New(graphquery.Config{
		Reader: reader,
		Reach: func(ctx context.Context, _ invocation.Principal, target graphquery.Target) (graphquery.Reach, error) {
			return admission.ingest.reach(ctx, admission.boundary, target)
		},
		Admit:  admission.admitLocation,
		Gate:   graphQueryGate{settings: admission.settings, ingest: admission.ingest},
		Depth:  admission.settings.NeighbourhoodDepth,
		Report: graphQueryReporter{log: admission.log},
	})
}

// graphQueryGate is what the host says of the history to the hub: the person's switches, and the clearings of histories that its record holds.
type graphQueryGate struct {
	settings GraphHistorySettings
	ingest   *GraphIngest
}

func (g graphQueryGate) Active() bool { return g.settings.Active() }

func (g graphQueryGate) Enabled(pluginID, connection string) bool {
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
	r.log.Warnw(ctx, "graph history returned an answer that breaks the seam", "operation", operation, "rule", err.Error())
}
