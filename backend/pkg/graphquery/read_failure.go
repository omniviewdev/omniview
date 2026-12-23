package graphquery

import "errors"

// ReadReason identifies the step that could not serve a graph read. Only the host assigns
// these reasons. The underlying error still determines the transport code and access rules.
type ReadReason string

const (
	ReadNotConnected         ReadReason = "not_connected"
	ReadObservationTimeout   ReadReason = "observation_timeout"
	ReadNotObserved          ReadReason = "not_observed"
	ReadHistoryUnavailable   ReadReason = "history_unavailable"
	ReadNotRecorded          ReadReason = "not_recorded"
	ReadCatalog              ReadReason = "catalog"
	ReadDeclarations         ReadReason = "declarations"
	ReadPopulationWait       ReadReason = "population_wait"
	ReadPopulationIncomplete ReadReason = "population_incomplete"
	ReadPopulationChanged    ReadReason = "population_changed"
	ReadTimeout              ReadReason = "read_timeout"
	ReadBusy                 ReadReason = "read_busy"
	// ReadOutsideGraph is not a step that failed: the kind has nothing a live walk reads.
	ReadOutsideGraph ReadReason = "outside_graph"
)

// Details gives the diagnostic stage and the sentence a window may show, never provider text.
func (r ReadReason) Details() (string, string) {
	const reachStage = "reach"
	switch r {
	case ReadNotConnected:
		return reachStage, "The connection is offline. Reconnect to load the graph."
	case ReadObservationTimeout:
		return reachStage, "Checking which resources the connection observes timed out. Retry in a few seconds."
	case ReadNotObserved:
		return reachStage, "The graph has no current listing for this resource type. Check recording status and permissions."
	case ReadHistoryUnavailable:
		return "history", "Graph history is unavailable. Check graph storage and the host logs."
	case ReadNotRecorded:
		return "history", "No history was recorded for this request. Check recording settings or try the current view."
	case ReadCatalog:
		return "live_catalog", "The resource catalog could not be loaded. Check the connection and retry."
	case ReadDeclarations:
		return "live_declarations", "The plugin did not supply relationship definitions. Check the connection and retry."
	case ReadPopulationWait:
		return "live_population", "Timed out waiting for a resource listing. Retry after the connection finishes loading."
	case ReadPopulationIncomplete:
		return "live_population", "A resource listing was incomplete. Check the connection and retry."
	case ReadPopulationChanged:
		return "live_projection", "Resources changed while the graph was being read. Retry to use the latest data."
	case ReadTimeout:
		return "query", "The graph read timed out. Retry when the connection is responsive."
	case ReadBusy:
		return "admission", "Too many graph requests are running. Retry in a moment."
	case ReadOutsideGraph:
		return "live_declarations", "Omniview has no live relationships for this kind."
	default:
		return "", ""
	}
}

type graphReadError struct {
	cause  error
	reason ReadReason
}

func (f *graphReadError) Error() string { return f.cause.Error() }
func (f *graphReadError) Unwrap() error { return f.cause }

// Wrap marks an error at its source without changing how callers classify it.
func (r ReadReason) Wrap(err error) error {
	if err == nil || r == "" {
		return err
	}
	return &graphReadError{cause: err, reason: r}
}

// ReadReasonOf returns only reviewed host reasons. Never infer one from an error string.
func ReadReasonOf(err error) ReadReason {
	var failure *graphReadError
	if errors.As(err, &failure) {
		if stage, _ := failure.reason.Details(); stage != "" {
			return failure.reason
		}
	}
	return ""
}
