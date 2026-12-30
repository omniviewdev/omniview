package activity

import (
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestChangeCloneIsolatesRecordsAndTombstones(t *testing.T) {
	original := sdk.Record{
		ID:     "first",
		Task:   &sdk.Task{State: "running", Cancellation: "unsupported"},
		Action: &sdk.ActionPin{ID: "restart", Effect: sdkaction.EffectWrite},
		Data: &resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
			"value": {Kind: "list", List: []resourcev2.Value{{Kind: "string", String: "original"}}},
		}},
		Presentation: resourcev2.ActivityPresentation{
			Title:    "work",
			Progress: &resourcev2.ActivityProgress{Kind: "units", Current: "1", Total: "100", Unit: "bytes"},
			Metrics:  []resourcev2.ActivityMetric{{ID: "bytes", Label: "Bytes", Value: "1"}},
			Actions: []resourcev2.ActivityAction{{
				ID: "action", Kind: "resource-action", Label: "Review",
				Intent: &resourcev2.ResourceActionIntent{Request: resourcev2.ActionRequest{
					Input: resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
						"nested": {Kind: "list", List: []resourcev2.Value{{Kind: "string", String: "before"}}},
					}},
					ExpectedDescriptor: &sdkaction.Descriptor{
						ID: "review", Label: "Review", Scope: sdkaction.ScopeInstance,
						Effect: sdkaction.EffectWrite, Streaming: true,
						Confirmation: &sdkaction.Confirmation{Title: "Confirm", Label: "Review"},
						Availability: &sdkaction.Availability{
							Representation: "record", Reason: "Requires ready state",
							When: []sdkaction.Condition{{
								Field: []string{"status"}, Op: sdkaction.ConditionEquals,
								Value: &sdkaction.Scalar{Kind: "bool", Bool: true},
							}},
						},
						Presentation: &sdkaction.Presentation{Agent: new(false)},
						ProgressSchema: &sdkaction.Schema{
							Required: []string{"count"},
							Properties: map[string]sdkaction.SchemaProperty{
								"count": {Type: sdkaction.SchemaArray, Items: &sdkaction.SchemaProperty{
									Type: sdkaction.SchemaInteger, Minimum: sdkaction.Number("9007199254740993"),
								}},
							},
						},
					},
				}},
			}},
		},
	}
	records := []*storedRecord{
		{Record: original, Owner: "native:alpha", Actor: &storedActor{Kind: actorYou, SessionID: ""}, NativeAction: nil},
		{Record: sdk.Record{ID: "second", Task: &sdk.Task{State: "paused"}}, Owner: "native:alpha", Actor: nil, NativeAction: nil},
	}
	removed := []string{"removed"}
	var service Service
	service.state.Revision = 3
	cloned := service.viewChangeLocked(invocation.Principal{}, records, removed)
	cloned.RemovedIDs[0] = "overwritten"
	cloned.Records[1].ID = "overwritten"
	cloned.Records[1].Task.State = "succeeded"
	recordClone := cloned.Records[0]
	recordClone.Task.State = "failed"
	recordClone.Actor.Kind = "agent"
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
	*request.ExpectedDescriptor.ProgressSchema.Properties["count"].Items.Minimum = "1"
	*request.ExpectedDescriptor.Presentation.Agent = true
	if original.Task.State != "running" || original.Presentation.Progress.Current != "1" || original.Presentation.Metrics[0].Value != "1" {
		t.Fatal("typed clone shared presentation or task state")
	}
	originalRequest := original.Presentation.Actions[0].Intent.Request
	descriptor := originalRequest.ExpectedDescriptor
	if originalRequest.Input.Map["nested"].List[0].String != "before" ||
		descriptor.Confirmation.Title != "Confirm" ||
		descriptor.Availability.When[0].Field[0] != "status" ||
		!descriptor.Availability.When[0].Value.Bool ||
		descriptor.ProgressSchema.Required[0] != "count" ||
		*descriptor.ProgressSchema.Properties["count"].Items.Minimum != "9007199254740993" ||
		*descriptor.Presentation.Agent {
		t.Fatal("change clone shared nested action intent")
	}
	if original.Action.ID != "restart" || original.Data.Map["value"].List[0].String != "original" {
		t.Fatal("change clone shared action metadata or typed data")
	}
	if records[1].Record.ID != "second" || records[1].Record.Task.State != "paused" || removed[0] != "removed" {
		t.Fatal("change clone shared later records or tombstones")
	}
	if records[0].Actor.Kind != actorYou {
		t.Fatal("change clone shared actor")
	}
}
