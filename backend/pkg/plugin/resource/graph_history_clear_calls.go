package resource

import (
	"context"
	"errors"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// graphHistoryWhole is the target of a call about the history as a whole, which names no connection.
func graphHistoryWhole() graphquery.Target {
	return graphquery.Target{PluginID: "", Route: resourcev2.AccessRoute{Connection: ""}, Reference: nil}
}

// ListClearable says, for every connection the host knows a history of, whether its history is being cleared, was cleared, or neither,
// and which other connections have the same history, so that a window offers to clear it and says whom the choice is for. The host
// keeps which histories a connection recorded into whether its recording is on or off, so a connection whose recording is off is
// listed. A connection that never recorded is not. It reads the host's record and nothing of the history, but whether the history can
// be used now: a history that cannot be used cannot be cleared, so ClearHistory refuses it, and no connection is clearable while that
// holds. What stands of a clearing is told as it is.
func (s *GraphHistoryAdminService) ListClearable(ctx context.Context) ([]GraphHistoryConnectionClear, error) {
	var listed []GraphHistoryConnectionClear
	err := s.serve(ctx, "graphhistory.ListClearable", graphHistoryWhole(), s.readTimeout,
		func(ctx context.Context, call *graphHistoryCall) error {
			listed = s.details().clearListing()
			if s.available(ctx, call.operation, graphHistoryWhole()) != nil {
				for i := range listed {
					listed[i].Clearable = false
				}
			}
			return nil
		})
	return listed, err
}

// ClearHistory is a person's choice to clear the history a connection recorded into: everything recorded in it is deleted for good, the
// resources, their relationships, the coverage and the label keys, and so is the host's record of the older details of it. Every other
// connection that has the history is cleared with it, whether it records now or not, and the request names the ones the person was
// shown: a request that does not name exactly the connections that have the history now is refused, and nothing is deleted. A
// connection whose recording is off is cleared like any other; one the host knows no history of has none to clear.
//
// The choice is written before it returns, and from then on the history is closed: no connection reads anything from it, and no source
// writes into it. The host deletes it a few rows at a time, in the loop that maintains the history, and goes on after a restart; the
// answer says that the clearing has begun and does not wait for it. When the host has finished, each connection that records the
// history lists its resources again, which is its first record from then on, and recording goes on if it is on. A person who turns
// recording off meanwhile has it off. The files of the history keep the bytes of what was deleted until the history is compacted.
//
// It answers what stands of the connection after the choice.
func (s *GraphHistoryAdminService) ClearHistory(ctx context.Context, request GraphHistoryClearRequest) (GraphHistoryConnectionClear, error) {
	var none GraphHistoryConnectionClear
	shown, err := validateGraphHistoryClear(request)
	if err != nil {
		return none, err
	}
	target := request.Target
	var result GraphHistoryConnectionClear
	err = s.serve(ctx, "graphhistory.ClearHistory", target, s.readTimeout, func(ctx context.Context, call *graphHistoryCall) error {
		if availableErr := s.available(ctx, call.operation, graphHistoryWhole()); availableErr != nil {
			return availableErr
		}
		details := s.details()
		if details == nil {
			return s.backendError(ctx, call.operation, errClearNoRecord)
		}
		if claimErr := details.claimClear(target.PluginID, target.Route.Connection, shown, s.clock.Now()); claimErr != nil {
			return s.clearError(ctx, call.operation, claimErr)
		}
		// The choice closed the history to every read. The connections that record it end their sources now, and the loop begins to delete.
		s.ingest.decideAgain()
		s.wakeMaintenance()
		result = details.clearOf(target.PluginID, target.Route.Connection)
		return nil
	})
	return result, err
}

// RetryClearing asks the loop that maintains the history to go on with the clearing of the histories of a connection now, and not at its next
// look. It chooses nothing: it names no history, claims none and deletes nothing that a person was not asked about, so a history that the
// connection came to after the person chose to clear, or that nobody chose to clear, is as it was. A connection none of whose histories is
// being cleared has nothing to retry. It answers what stands of the connection.
func (s *GraphHistoryAdminService) RetryClearing(ctx context.Context, target graphquery.Target) (GraphHistoryConnectionClear, error) {
	var none GraphHistoryConnectionClear
	if err := graphquery.ValidateTarget(target, graphquery.TargetConnection); err != nil {
		return none, err
	}
	var result GraphHistoryConnectionClear
	err := s.serve(ctx, "graphhistory.RetryClearing", target, s.readTimeout, func(ctx context.Context, call *graphHistoryCall) error {
		details := s.details()
		if !details.clearingOfConnection(target.PluginID, target.Route.Connection) {
			return s.clearError(ctx, call.operation, errClearIdle)
		}
		s.wakeMaintenance()
		result = details.clearOf(target.PluginID, target.Route.Connection)
		return nil
	})
	return result, err
}

// StopClearing is a person's choice to stop the clearing of the histories a connection has when it cannot go on: when it has failed several looks in a
// row, or its last look found the history unavailable. It deletes nothing and chooses nothing about what is recorded: it ends the deleting. The choice is
// written before it returns, and the history stays closed until the loop has told the history to abandon the clearing and it has answered, which
// is at once when it can and at the first look when it cannot, so that a history that still hides what it holds is never opened to the host's reads.
// Then the history is open again as it is: what the clearing had deleted stays deleted, what it had not is read, and recording goes on, which the
// record says as a clearing that stopped, with the count of what was deleted. A clearing that is going on is refused as a conflict, and none as not found.
// It answers what stands of the connection after the choice.
func (s *GraphHistoryAdminService) StopClearing(ctx context.Context, target graphquery.Target) (GraphHistoryConnectionClear, error) {
	var none GraphHistoryConnectionClear
	if err := graphquery.ValidateTarget(target, graphquery.TargetConnection); err != nil {
		return none, err
	}
	var result GraphHistoryConnectionClear
	err := s.serve(ctx, "graphhistory.StopClearing", target, s.readTimeout, func(ctx context.Context, call *graphHistoryCall) error {
		details := s.details()
		if stopErr := details.claimStop(target.PluginID, target.Route.Connection); stopErr != nil {
			return s.clearError(ctx, call.operation, stopErr)
		}
		s.wakeMaintenance()
		result = details.clearOf(target.PluginID, target.Route.Connection)
		return nil
	})
	return result, err
}

// RecordLoss says whether the host lost its record of choices and clearings, and when it found that out. It reads the host's record and nothing of
// the history.
func (s *GraphHistoryAdminService) RecordLoss(ctx context.Context) (GraphHistoryRecordLoss, error) {
	var lost GraphHistoryRecordLoss
	err := s.serve(ctx, "graphhistory.RecordLoss", graphHistoryWhole(), s.readTimeout,
		func(context.Context, *graphHistoryCall) error {
			lost = GraphHistoryRecordLoss{Unreadable: graphquery.Instant(s.details().unreadableSince())}
			return nil
		})
	return lost, err
}

// errClearNoRecord means the service has no record to keep a choice in, which a host built with a history always has.
var errClearNoRecord = errors.New("graph history: no record of clearings is kept")

// validateGraphHistoryClear checks what a choice names before the boundary is asked about it, and returns the connections that were shown as
// sharing the history, in the order the record compares them in. A connection is named once, and is not one of those it is shared with.
func validateGraphHistoryClear(request GraphHistoryClearRequest) ([]detailsCover, error) {
	if err := graphquery.ValidateTarget(request.Target, graphquery.TargetConnection); err != nil {
		return nil, err
	}
	if len(request.Also) > graphHistoryDetailsConnections {
		return nil, graphquery.Invalid("Name the other connections the history is shared with: no more than the host keeps.")
	}
	shown := make([]detailsCover, 0, len(request.Also))
	for _, other := range request.Also {
		if other.PluginID == "" || other.Connection == "" || !graphquery.ValidText(other.PluginID) || !graphquery.ValidText(other.Connection) {
			return nil, graphquery.Invalid("A connection must be valid text of at most 512 bytes, with a plugin and a connection.")
		}
		cover := detailsCover{Plugin: other.PluginID, Connection: other.Connection}
		if cover == (detailsCover{Plugin: request.Target.PluginID, Connection: request.Target.Route.Connection}) {
			return nil, graphquery.Invalid("The history is shared with other connections than the one that clears it.")
		}
		shown = append(shown, cover)
	}
	slices.SortFunc(shown, compareCovers)
	if len(slices.Compact(slices.Clone(shown))) != len(shown) {
		return nil, graphquery.Invalid("Name each connection the history is shared with once.")
	}
	return shown, nil
}

// clearError says what became of a choice to clear in the host's words. What the record could not write is not told: the text of a file
// error names a path.
func (s *GraphHistoryAdminService) clearError(ctx context.Context, operation string, err error) error {
	switch {
	case errors.Is(err, errClearNothing):
		return resourcev2.NewError("NOT_FOUND", "No history of this connection is recorded.")
	case errors.Is(err, errClearIdle):
		return resourcev2.NewError("NOT_FOUND", "No clearing of this connection is under way.")
	case errors.Is(err, errClearChanged):
		return resourcev2.NewError("RESET_REQUIRED", "The connections that share this history changed since you looked.")
	case errors.Is(err, errClearUnnamed):
		return resourcev2.NewError("RESOURCE_LIMIT", "This history is shared by more connections than the host can name, so it cannot be cleared from here.")
	case errors.Is(err, errClearGoing):
		return resourcev2.NewError("CONFLICT", "The clearing is going on: it may be stopped when it cannot go on.")
	}
	s.log.Warnw(ctx, "graph history could not write a choice to clear", "operation", operation, "errorClass", telemetryutil.ErrorClass(err))
	return resourcev2.NewError("INTERNAL", "The choice could not be saved.")
}
