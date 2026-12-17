package viewdata

import (
	jsonv2 "encoding/json/v2"
	"slices"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
)

// The graph arm tells a window with these kinds of event besides the reset and the control kinds that every arm shares. A view of a graph binding is built in generations, as a view of
// a source session is: an event that opens a generation has the sequence 1, and each later event of the generation has the next. The first event of a generation is an answer, or a
// status when the hub has given none yet.
const (
	// KindAnswer tells the answer of the read in full. For a feed it is the first page, and it opens the generation. An answer replaces what the reader holds.
	KindAnswer = "answer"
	// KindDelta tells one delta of the watch of a feed, after the first page and in the order the watch told its deltas.
	KindDelta = "delta"
	// KindStatus tells the state of the binding and nothing else.
	KindStatus = "status"
)

// DecodeRequest reads the request of the binding into the request value that the hub defines for its verb (the one of [graphquery]), with the strictness and the integers that the key
// reads it with: a member the value lacks is refused, and an integer may be written in the decimal or exponent forms that name one exactly. It is the one reading of the request, so
// that what the key says a read is, the arm reads.
func (b GraphBinding) DecodeRequest(into any) error {
	return jsonv2.Unmarshal(b.Request, into, jsonv2.RejectUnknownMembers(true), jsonv2.WithUnmarshalers(jsonv2.UnmarshalFunc(graphInteger)))
}

// GraphObservation is what the graph hub said of one read of a binding, in its own words, for [StateOfGraph].
type GraphObservation struct {
	// Answered says that the hub gave an answer that the reader holds.
	Answered bool
	// Followed says that the arm holds a watch of the hub for the binding, which tells the arm when what the read depends on changed.
	Followed bool
	// Degraded says that the window of the reader is over its budget of bytes: what it is told comes later.
	Degraded bool
	// Unavailable says that the hub answered that the history cannot be served (the answer of an info read that says it is not available).
	Unavailable bool
	// Paused says that every panel that reads the binding in the window is hidden: the arm reads nothing for it until one is shown, so what it holds is the last it read.
	Paused bool
	// Coverage, Truncation and Settled are what the answer says of how far to trust it, and for a feed what its deltas have said since. An info read says its skipped connections in the coverage
	// and nothing else.
	Coverage   graphquery.Coverage
	Truncation graphquery.Truncation
	Settled    graphquery.Instant
	// ReadAt is when the arm read the answer: the time that the state gives for an answer that says no instant of its own.
	ReadAt time.Time
	// Code and Reason describe the last failed read, and are empty after a successful read.
	Code   string
	Reason graphquery.ReadReason
}

// graphNotFound is the code of a subject that is gone, or never was; the hub says it alike of a resource that was never recorded, one the caller may not read and an incarnation
// that is not the one at the address.
const graphNotFound = codeNotFound

// StateOfGraph maps what the graph hub says of a read onto a [DataState], for the reader of the binding whose upstream key is key. The table, by what the hub said:
//
//	no answer, no error                 loading      stale  coverage unknown
//	an error, by its code               denied, unavailable or failed as the table of the sessions says; NOT_FOUND is not-found with no error; stale; coverage unknown
//	an answer                           ready        live when the arm follows it, the history can be served, no population it reads is unrecorded and the window is within its budget,
//	                                                 paused when that holds and every panel that reads it is hidden, and stale otherwise
//
// For an answer the table reads the coverage and the truncation that the hub gives with it, and the instant it settled at:
//
//	coverage    complete when the hub says it is not partial, skipped no connection and left no population unobserved; partial otherwise; unknown when the history cannot be served
//	truncated   budget when the work of the read was cut (scan); limit when another bound of the answer was; reach when a connection was skipped as not permitted; time when the read
//	            reaches before the history starts; none otherwise
//	asOf        the settled instant when the answer gives one, and the time the arm read it otherwise
//	unrecorded  a connection that the answer skips as never recorded: nothing the history records of it wakes the watch, so the state is stale, with the reason in the answer's own coverage
//
// An error after an answer is a failure with the answer kept: the phase says it, the freshness is stale, and the time is the last answer's.
func StateOfGraph(key Key, o GraphObservation) DataState {
	var s DataState
	s.Source = StateSource{Owner: OwnerGraph, Key: key.String()}
	s.Phase, s.Freshness, s.Coverage = PhaseLoading, FreshnessStale, CoverageUnknown
	if o.Answered {
		s.AsOf = graphAsOf(o)
	}
	switch {
	case o.Code == graphNotFound:
		s.Phase = PhaseNotFound
		s.AsOf = time.Time{}
	case o.Code != "":
		s.Phase, s.Error = failureOfCode(o.Code)
		if s.Phase == PhaseUnavailable || o.Code == "RESOURCE_LIMIT" && o.Reason == graphquery.ReadBusy {
			if _, message := o.Reason.Details(); message != "" {
				s.Error.Reason, s.Error.Message = string(o.Reason), message
			}
		}
		if s.Phase == PhaseDenied {
			// A denial tells nothing of what it withholds, not even when it was last read.
			s.AsOf = time.Time{}
		}
	case o.Answered:
		s.Phase = PhaseReady
		s.Coverage = graphCoverage(o)
		s.Truncated = graphTruncation(o)
		s.Freshness = FreshnessStale
		if o.Followed && !o.Degraded && !o.Unavailable && !graphUnrecorded(o.Coverage) {
			s.Freshness = FreshnessLive
			if o.Paused {
				s.Freshness = FreshnessPaused
			}
		}
	}
	return s
}

// graphAsOf is the time the hub says its answer is complete up to, and the time the arm read it when the answer says none.
func graphAsOf(o GraphObservation) time.Time {
	if micros, err := strconv.ParseInt(string(o.Settled), 10, 64); err == nil && micros > 0 {
		return time.UnixMicro(micros).UTC()
	}
	return o.ReadAt
}

func graphCoverage(o GraphObservation) Coverage {
	c := o.Coverage
	switch {
	case o.Unavailable:
		return CoverageUnknown
	case c.Partial || len(c.Skipped) > 0 || c.UnobservedTotal > 0:
		return CoveragePartial
	}
	return CoverageComplete
}

func graphTruncation(o GraphObservation) Truncation {
	switch {
	case o.Truncation.Truncated && slices.Contains(o.Truncation.Causes, graphquery.CauseScan):
		return TruncationBudget
	case o.Truncation.Truncated:
		return TruncationLimit
	case slices.ContainsFunc(o.Coverage.Skipped, func(s graphquery.Skipped) bool { return s.Reason == graphquery.SkipNotPermitted }):
		return TruncationReach
	case o.Coverage.BeforeHistoryStart:
		return TruncationTime
	}
	return TruncationNone
}

// graphUnrecorded says that the answer skips a connection because nothing of what it was asked is recorded of it.
func graphUnrecorded(c graphquery.Coverage) bool {
	return slices.ContainsFunc(c.Skipped, func(s graphquery.Skipped) bool { return s.Reason == graphquery.SkipNeverRecorded })
}
