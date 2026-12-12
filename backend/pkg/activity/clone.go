package activity

import (
	"slices"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func cloneRecord(record sdk.Record) sdk.Record {
	record.Source = cloneSource(record.Source)
	record.Presentation = clonePresentation(record.Presentation)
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

func viewRecord(record sdk.Record, stored *storedActor) Record {
	var actor *Actor
	if stored != nil {
		actor = &Actor{Kind: stored.Kind, SessionLabel: ""}
		if stored.Kind == actorAgent {
			actor.SessionLabel = stored.SessionID[:8]
		}
	}
	return Record{Record: cloneRecord(record), Actor: actor}
}

func viewChange(revision uint64, records []*storedRecord, removed []string) Change {
	out := Change{Revision: revision, Records: nil, RemovedIDs: slices.Clone(removed)}
	if len(records) != 0 {
		out.Records = make([]Record, len(records))
		for i, stored := range records {
			out.Records[i] = viewRecord(stored.Record, stored.Actor)
		}
	}
	return out
}

func clonePresentation(presentation sdk.Presentation) sdk.Presentation {
	if presentation.Progress != nil {
		progress := *presentation.Progress
		presentation.Progress = &progress
	}
	presentation.Metrics = slices.Clone(presentation.Metrics)
	presentation.Actions = slices.Clone(presentation.Actions)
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

func cloneNavigationIntent(intent resourcev2.ResourceNavigationIntent) resourcev2.ResourceNavigationIntent {
	intent.Reference = cloneReference(intent.Reference)
	// Match ResourceAddress's persisted empty-array shape for unscoped targets.
	if intent.Reference.Address.Scope == nil {
		intent.Reference.Address.Scope = []resourcev2.ScopeEntry{}
	}
	return intent
}

func cloneReference(reference resourcev2.ResourceReference) resourcev2.ResourceReference {
	reference.Address.Scope = slices.Clone(reference.Address.Scope)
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
