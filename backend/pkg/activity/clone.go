package activity

import (
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func cloneRecord(record sdk.Record) sdk.Record {
	return cloneProjectedRecord(record, false)
}

func cloneProjectedRecord(record sdk.Record, omitProposals bool) sdk.Record {
	record.Source = cloneSource(record.Source)
	record.Presentation = cloneProjectedPresentation(record.Presentation, omitProposals)
	if record.Task != nil {
		task := *record.Task
		record.Task = &task
	}
	if record.Alert != nil {
		alert := *record.Alert
		record.Alert = &alert
	}
	if record.Action != nil {
		action := *record.Action
		record.Action = &action
	}
	record.Data = cloneValuePointer(record.Data)
	return record
}

func cloneSource(source sdk.Source) sdk.Source {
	if source.Resource != nil {
		resource := cloneNavigationIntent(*source.Resource)
		source.Resource = &resource
	}
	return source
}

func cloneTypeTarget(target *resourcev2.TypeActionTarget) *resourcev2.TypeActionTarget {
	if target == nil {
		return nil
	}
	out := *target
	out.Scope = slices.Clone(target.Scope)
	for i, constraint := range out.Scope {
		if constraint.Values != nil {
			out.Scope[i].Values = new(slices.Clone(*constraint.Values))
		}
	}
	return &out
}

func (s *Service) viewRecordLocked(stored storedRecord, principal invocation.Principal) Record {
	omitProposals := stored.Record.Alert != nil && s.producerUnavailableLocked(stored.Owner)
	out := Record{
		Record: cloneProjectedRecord(stored.Record, omitProposals), Actor: nil,
		RetryRootID: "", Attempt: 0, RetryEligible: false, RetrySuperseded: false, TypeTarget: nil,
		BatchSize: 0, BatchChild: false, BatchSkipped: false,
	}
	if actor := stored.Actor; actor != nil {
		out.Actor = &Actor{Kind: actor.Kind, SessionLabel: ""}
		// The label of a session is shown to a person at a window of the host, and to no other viewer: with an action run's own identifier it is what links an
		// agent session to the resource it acted on, and a window that is not the host's is shown the runs of actions without it.
		if actor.Kind == actorAgent && s.hostWindows != nil && s.hostWindows.HostWindow(principal) {
			out.Actor.SessionLabel = actor.SessionID[:8]
		}
	}
	if meta := stored.NativeAction; meta != nil {
		out.RetryRootID, out.Attempt = meta.RetryRootID, meta.Attempt
		out.RetryEligible, out.RetrySuperseded = retryEligible(stored), meta.Superseded
		out.TypeTarget = cloneTypeTarget(meta.TypeTarget)
		out.BatchSize, out.BatchChild, out.BatchSkipped = meta.BatchSize, meta.BatchChild, meta.BatchSkipped
		if !meta.BatchChild && active(stored.Record) {
			cancel := s.cancellations[out.ID]
			if cancel.actionState != "" && cancel.matchesWindow(principal) {
				out.Task.Cancellation, out.Task.CancelEffect = cancel.actionState, cancelEffectStop
			} else if meta.BatchSize != 0 && !cancel.matchesWindow(principal) {
				out.Task.Cancellation, out.Task.CancelEffect = cancellationUnsupported, ""
			}
		}
	}
	return out
}

func (s *Service) viewChangeLocked(principal invocation.Principal, records []*storedRecord, removed []string) Change {
	out := Change{Revision: s.state.Revision, Records: nil, RemovedIDs: slices.Clone(removed)}
	if len(records) != 0 {
		out.Records = make([]Record, len(records))
		for i, stored := range records {
			out.Records[i] = s.viewRecordLocked(*stored, principal)
		}
	}
	return out
}

func clonePresentation(presentation sdk.Presentation) sdk.Presentation {
	return cloneProjectedPresentation(presentation, false)
}

func cloneProjectedPresentation(presentation sdk.Presentation, omitProposals bool) sdk.Presentation {
	if presentation.Progress != nil {
		progress := *presentation.Progress
		presentation.Progress = &progress
	}
	presentation.Metrics = slices.Clone(presentation.Metrics)
	if omitProposals {
		presentation.Actions = actionsWithoutProposals(presentation.Actions)
	} else {
		presentation.Actions = slices.Clone(presentation.Actions)
	}
	for i := range presentation.Actions {
		action := &presentation.Actions[i]
		if action.Target != nil {
			target := cloneNavigationIntent(*action.Target)
			action.Target = &target
		}
		if action.Intent != nil {
			intent := *action.Intent
			intent.Request = cloneActionRequest(intent.Request)
			action.Intent = &intent
		}
	}
	return presentation
}

func actionsWithoutProposals(actions []resourcev2.ActivityAction) []resourcev2.ActivityAction {
	var kept []resourcev2.ActivityAction
	for _, action := range actions {
		if !isResourceProposal(action) {
			kept = append(kept, action)
		}
	}
	return kept
}

func isResourceProposal(action resourcev2.ActivityAction) bool {
	return action.Kind == "resource-action"
}

func cloneNavigationIntent(intent resourcev2.ResourceNavigationIntent) resourcev2.ResourceNavigationIntent {
	intent.Reference = cloneReference(intent.Reference)
	return intent
}

func cloneReference(reference resourcev2.ResourceReference) resourcev2.ResourceReference {
	// Match ResourceAddress's persisted empty-array shape for unscoped targets.
	if reference.Address.Scope == nil {
		reference.Address.Scope = []resourcev2.ScopeEntry{}
	} else {
		reference.Address.Scope = slices.Clone(reference.Address.Scope)
	}
	if reference.Incarnation != nil {
		incarnation := *reference.Incarnation
		reference.Incarnation = &incarnation
	}
	return reference
}

func cloneActionRequest(request resourcev2.ActionRequest) resourcev2.ActionRequest {
	request.Reference = cloneReference(request.Reference)
	request.Input = cloneValue(request.Input)
	if request.TypeTarget != nil {
		target := *request.TypeTarget
		target.Scope = slices.Clone(target.Scope)
		for i := range target.Scope {
			if target.Scope[i].Values != nil {
				values := slices.Clone(*target.Scope[i].Values)
				target.Scope[i].Values = &values
			}
		}
		request.TypeTarget = &target
	}
	if request.ExpectedDescriptor != nil {
		descriptor := request.ExpectedDescriptor.Clone()
		request.ExpectedDescriptor = &descriptor
	}
	return request
}

func cloneValuePointer(value *resourcev2.Value) *resourcev2.Value {
	if value == nil {
		return nil
	}
	cloned := cloneValue(*value)
	return &cloned
}

func cloneValue(value resourcev2.Value) resourcev2.Value {
	if value.List != nil {
		list := make([]resourcev2.Value, len(value.List))
		for i := range value.List {
			list[i] = cloneValue(value.List[i])
		}
		value.List = list
	}
	if value.Map != nil {
		values := make(map[string]resourcev2.Value, len(value.Map))
		for key, item := range value.Map {
			values[key] = cloneValue(item)
		}
		value.Map = values
	}
	return value
}
