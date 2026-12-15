package resource

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// ListOlderDetails says, for every connection the host has something to say of, what stands of the details it recorded of its
// types before their plugins declared them sensitive: some await a person's choice, some are being removed, some were removed and
// some were kept. A connection with none is not listed, and a connection that is not connected is, while its types are. It reads
// the host's record and nothing of the history.
func (s *GraphHistoryAdminService) ListOlderDetails(ctx context.Context) ([]GraphHistoryConnectionOlderDetails, error) {
	var listed []GraphHistoryConnectionOlderDetails
	err := s.serve(ctx, "graphhistory.ListOlderDetails", graphHistoryWhole(), s.readTimeout,
		func(context.Context, *graphHistoryCall) error {
			listed = s.details().listing()
			return nil
		})
	return listed, err
}

// RemoveOlderDetails is a person's choice to remove the details that were recorded of some types of a connection before their
// plugins declared them sensitive. The types are the ones the person was told about, and only they are chosen for. The host
// removes the details a few versions at a time, in the loop that maintains the history, and goes on after a restart; a person
// who chose to keep them may still choose this. What it removes is the labels and the recorded facts of those versions, and
// nothing else: their identities, their times and the relationships stay. It answers what stands of the connection after the
// choice.
func (s *GraphHistoryAdminService) RemoveOlderDetails(ctx context.Context, request GraphHistoryOlderDetailsDecision) (GraphHistoryConnectionOlderDetails, error) {
	return s.chooseOlderDetails(ctx, "graphhistory.RemoveOlderDetails", request, detailsRemove)
}

// KeepOlderDetails is a person's choice to keep the details that were recorded of some types of a connection before their plugins
// declared them sensitive: they stay in the history, and readable there. It also stops a removal that is under way, which keeps
// what it has not removed. A person may still choose to remove them later. It answers what stands of the connection after the
// choice.
func (s *GraphHistoryAdminService) KeepOlderDetails(ctx context.Context, request GraphHistoryOlderDetailsDecision) (GraphHistoryConnectionOlderDetails, error) {
	return s.chooseOlderDetails(ctx, "graphhistory.KeepOlderDetails", request, detailsKeep)
}

func (s *GraphHistoryAdminService) chooseOlderDetails(ctx context.Context, operation string, request GraphHistoryOlderDetailsDecision, choice detailsChoice) (GraphHistoryConnectionOlderDetails, error) {
	var none GraphHistoryConnectionOlderDetails
	if err := validateGraphHistoryDecision(request); err != nil {
		return none, err
	}
	target := request.Target
	var result GraphHistoryConnectionOlderDetails
	err := s.serve(ctx, operation, target, s.readTimeout, func(ctx context.Context, call *graphHistoryCall) error {
		targets := make([]detailsTarget, len(request.Types))
		for i, shown := range request.Types {
			targets[i] = detailsTarget{typ: shown.Type, stopped: graphhistory.Instant(shown.Stopped)}
		}
		if err := s.details().decide(target.PluginID, target.Route.Connection, targets, choice, s.clock.Now()); err != nil {
			return s.decisionError(ctx, call.operation, err)
		}
		s.wakeMaintenance()
		result = s.details().listingOf(target.PluginID, target.Route.Connection)
		return nil
	})
	return result, err
}

// validateGraphHistoryDecision checks what a choice names before the boundary is asked about it.
func validateGraphHistoryDecision(request GraphHistoryOlderDetailsDecision) error {
	if err := graphquery.ValidateTarget(request.Target, graphquery.TargetConnection); err != nil {
		return err
	}
	if len(request.Types) == 0 || len(request.Types) > graphHistoryDetailsTypes {
		return graphquery.Invalid("Name the questions the choice is for: at least one, and no more than the host keeps of one connection.")
	}
	for _, shown := range request.Types {
		if shown.Type == "" || !graphquery.ValidText(shown.Type) || !validInstantOrNone(graphhistory.Instant(shown.Stopped)) {
			return graphquery.Invalid("A type must be valid text of at most 512 bytes, and its instant an instant or none.")
		}
	}
	return nil
}

// decisionError says what became of a choice in the host's words. What the record could not write is not told: the text of a file
// error names a path.
func (s *GraphHistoryAdminService) decisionError(ctx context.Context, operation string, err error) error {
	switch {
	case errors.Is(err, errDetailsNothing):
		return resourcev2.NewError("NOT_FOUND", "No older details of this type await a choice.")
	case errors.Is(err, errDetailsChanged):
		return resourcev2.NewError("RESET_REQUIRED", "The older details of this type changed since you looked.")
	case errors.Is(err, errDetailsRemoved):
		return resourcev2.NewError("INVALID_REQUEST", "The older details of this type were removed already.")
	}
	s.log.Warnw(ctx, "graph history could not write a choice about older details", "operation", operation, "errorClass", telemetryutil.ErrorClass(err))
	return resourcev2.NewError("INTERNAL", "The choice could not be saved.")
}

// wakeMaintenance makes the loop that maintains the history look now, and does not wait for it.
func (s *GraphHistoryAdminService) wakeMaintenance() {
	select {
	case s.maintenance.wake <- struct{}{}:
	default:
	}
}
