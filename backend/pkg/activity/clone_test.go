package activity

import (
	"testing"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestChangeCloneIsolatesRecordsAndTombstones(t *testing.T) {
	original := sdk.Record{
		ID:     "first",
		Task:   &sdk.Task{State: "running", Cancellation: "unsupported"},
		Action: &sdk.ActionPin{ID: "restart"},
		Data: &resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"value": {Kind: "list", List: []resourcev2.Value{{Kind: "string", String: "original"}}},
		}},
		Presentation: sdk.Presentation{
			Title:    "work",
			Progress: &resourcev2.ActivityProgress{Kind: "units", Current: "1", Total: "100", Unit: "bytes"},
			Metrics:  []resourcev2.ActivityMetric{{ID: "bytes", Label: "Bytes", Value: "1"}},
			Actions: []resourcev2.ActivityAction{{
				ID: "action", Kind: "resource-action", Label: "Review",
				Intent: &resourcev2.ResourceActionIntent{Request: resourcev2.ActionRequest{
					Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
						"nested": {Kind: "list", List: []resourcev2.Value{{Kind: "string", String: "before"}}},
					}},
					ExpectedDescriptor: &resourcev2.ActionDescriptor{
						Streaming:    true,
						Confirmation: &resourcev2.ActionConfirmation{Title: "Confirm"},
						Availability: &resourcev2.ActionAvailability{When: []resourcev2.ActionCondition{{
							Field: []string{"status"}, Value: &resourcev2.Value{Kind: "bool", Bool: true},
						}}},
						ProgressSchema: &resourcev2.Schema{Required: []string{"count"}},
					},
				}},
			}},
		},
	}
	change := sdk.Change{Records: []sdk.Record{original, {ID: "second", Task: &sdk.Task{State: "paused"}}}, RemovedIDs: []string{"removed"}}
	cloned := cloneChange(change)
	cloned.RemovedIDs[0] = "overwritten"
	cloned.Records[1].ID = "overwritten"
	cloned.Records[1].Task.State = "succeeded"
	recordClone := cloned.Records[0]
	recordClone.Task.State = "failed"
	recordClone.Action.ID = "different"
	recordClone.Data.Map["value"].List[0].String = "after"
	recordClone.Presentation.Progress.Current = "99"
	recordClone.Presentation.Metrics[0].Value = "99"
	request := recordClone.Presentation.Actions[0].Intent.Request
	request.Input.Map["nested"].List[0].String = "after"
	request.ExpectedDescriptor.Confirmation.Title = "Different confirmation"
	request.ExpectedDescriptor.Availability.When[0].Field[0] = "changed"
	request.ExpectedDescriptor.Availability.When[0].Value.Bool = false
	request.ExpectedDescriptor.ProgressSchema.Required[0] = "changed"
	if original.Task.State != "running" || original.Presentation.Progress.Current != "1" || original.Presentation.Metrics[0].Value != "1" {
		t.Fatal("typed clone shared presentation or task state")
	}
	originalRequest := original.Presentation.Actions[0].Intent.Request
	descriptor := originalRequest.ExpectedDescriptor
	if originalRequest.Input.Map["nested"].List[0].String != "before" ||
		descriptor.Confirmation.Title != "Confirm" ||
		descriptor.Availability.When[0].Field[0] != "status" ||
		!descriptor.Availability.When[0].Value.Bool ||
		descriptor.ProgressSchema.Required[0] != "count" {
		t.Fatal("change clone shared nested action intent")
	}
	if original.Action.ID != "restart" || original.Data.Map["value"].List[0].String != "original" {
		t.Fatal("change clone shared action metadata or typed data")
	}
	if change.Records[1].ID != "second" || change.Records[1].Task.State != "paused" || change.RemovedIDs[0] != "removed" {
		t.Fatal("change clone shared later records or tombstones")
	}
}
