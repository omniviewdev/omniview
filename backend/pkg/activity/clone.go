package activity

import (
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func cloneOrigin(origin *access.Origin) *access.Origin {
	if origin == nil {
		return nil
	}
	return new(*origin)
}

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

// audience says who a view of a record is made for.
type audience uint8

const (
	// asReply is the view that answers the call of one caller: a snapshot, the end of an attachment, the record that a presentation control or a stop returns. It goes to the
	// caller that asked and to no other, so that it may show what only that caller's own window may see.
	asReply audience = iota
	// asEvent is the view of a change that a subscription is sent. A server host delivers it to every page and every socket that listens, whichever subscription it was
	// built for, so that it shows nothing that only a window of the host may see: a window of the host reads that in a snapshot.
	asEvent
)

func (s *Service) viewRecordLocked(stored storedRecord, principal invocation.Principal, who audience) Record {
	omitProposals := stored.Record.Alert != nil && s.producerUnavailableLocked(stored.Owner)
	out := Record{
		Record: cloneProjectedRecord(stored.Record, omitProposals), Actor: nil, Origin: cloneOrigin(stored.Origin),
		Run:         s.runSummaryLocked(stored.Record.ID),
		RetryRootID: "", Attempt: 0, RetryEligible: false, RetrySuperseded: false, TypeTarget: nil,
		BatchSize: 0, BatchChild: false, BatchSkipped: false,
		Unanswered: stored.Record.Task != nil && stored.Record.Task.State == stateFailed && stored.Record.Presentation.Details == QuestionExpired &&
			strings.HasPrefix(stored.Owner, "native:"),
		Declined: stored.Record.Task != nil && stored.Record.Task.State == stateDenied && stored.Record.Presentation.Details == QuestionDeclined &&
			stored.Actor != nil && stored.Actor.Kind == actorYou,
		Unfollowed: stored.Record.Task != nil && stored.Record.Task.State == stateCancelled && stored.Record.Presentation.Message == WorkGoesOn &&
			strings.HasPrefix(stored.Owner, "native:"),
		StopPending: s.pendingLocked(stored.Record.ID) && active(stored.Record),
		Refused:     s.refusals[stored.Record.ID],
		Asking:      s.asking[stored.Record.ID] != "" && active(stored.Record),
		Turn:        s.turnLocked(stored.Record),
		AnsweredAt:  s.answered[stored.Record.ID],
		Count:       s.repeats[stored.Record.ID].count,
		RepeatedAt:  s.repeats[stored.Record.ID].at,
		Via:         viaOf(&stored),
		Page:        s.pages[stored.Record.ID],
		Lender:      s.lenderLocked(stored.Record.ID),
	}
	if out.Origin != nil {
		out.Origin.EvidenceHash = ""
	}
	if actor := stored.Actor; actor != nil {
		out.Actor = &Actor{Kind: actor.Kind, SessionLabel: ""}
		// Only a reply to the host's own window names the agent session or automation grant.
		// A change event can be heard by other windows and sockets.
		if who == asReply && actor.SessionID != "" && s.hostWindows != nil && s.hostWindows.HostWindow(principal) {
			out.Actor.SessionLabel = actor.SessionID[:actorLabelBytes]
		}
	}
	if cancel := s.cancellations[out.ID]; cancel.ofHost && active(stored.Record) && s.offeredLocked(cancel, principal) {
		out.Task.Cancellation, out.Task.CancelEffect = cancel.actionState, cancelEffectStop
	}
	if meta := stored.NativeAction; meta != nil {
		out.RetryRootID, out.Attempt = meta.RetryRootID, meta.Attempt
		out.RetryEligible, out.RetrySuperseded = retryEligible(stored), meta.Superseded
		out.TypeTarget = cloneTypeTarget(meta.TypeTarget)
		out.BatchSize, out.BatchChild, out.BatchSkipped = meta.BatchSize, meta.BatchChild, meta.BatchSkipped
		cancel := s.cancellations[out.ID]
		if (!meta.BatchChild || cancel.actionState != "") && active(stored.Record) {
			offered := s.offeredLocked(cancel, principal)
			if cancel.actionState != "" && offered {
				out.Task.Cancellation, out.Task.CancelEffect = cancel.actionState, cancelEffectStop
			} else if meta.BatchSize != 0 && !offered {
				out.Task.Cancellation, out.Task.CancelEffect = cancellationUnsupported, ""
			}
			if s.leaves[out.ID] && out.Task.CancelEffect == cancelEffectStop {
				out.Task.CancelEffect = cancelEffectDetach
			}
		}
	}
	return out
}

// bareRecords has of a message that there is one, whose, when and how bad. It says what passes and not what is left out, so that a new
// member of a record does not pass before somebody has looked at it. The plugin that a page names is a text that the page chose.
func bareRecords(records []Record) []Record {
	out := slices.Clone(records)
	for i := range out {
		r := &out[i]
		if r.Kind != kindMessage {
			continue
		}
		bare := Record{} //nolint:exhaustruct // What is not named below does not pass.
		bare.ID, bare.Revision, bare.Kind, bare.Severity = r.ID, r.Revision, r.Kind, r.Severity
		bare.CreatedAt, bare.UpdatedAt, bare.RepeatedAt, bare.Count = r.CreatedAt, r.UpdatedAt, r.RepeatedAt, r.Count
		bare.Source.PluginID, bare.Via, bare.Visibility = r.Source.PluginID, r.Via, r.Visibility
		out[i] = bare
	}
	return out
}

func withoutTexts(snapshot Snapshot) Snapshot {
	snapshot.Records = bareRecords(snapshot.Records)
	return snapshot
}

// viewChangeLocked is the change a subscription is sent as an event, in the view of the principal that subscribed: the same for every window that hears it, but for what the
// principal alone is told of stopping a task.
func (s *Service) viewChangeLocked(principal invocation.Principal, records []*storedRecord, removed []string) Change {
	out := Change{Revision: s.state.Revision, Records: nil, RemovedIDs: slices.Clone(removed)}
	if len(records) != 0 {
		out.Records = make([]Record, len(records))
		for i, stored := range records {
			out.Records[i] = s.viewRecordLocked(*stored, principal, asEvent)
		}
	}
	return out
}

func cloneProjectedPresentation(presentation resourcev2.ActivityPresentation, omitProposals bool) resourcev2.ActivityPresentation {
	presentation.Run = nil // It is held apart from the records.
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
