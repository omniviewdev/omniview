package activity

import (
	"context"
	"strings"
	"testing"
	"time"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func TestReporterRejectsMismatchedSourceConnection(t *testing.T) {
	for _, connection := range []string{"", "different-connection"} {
		t.Run("source-"+connection, func(t *testing.T) {
			s, root := testService(t)
			reporter := s.Reporter("alpha", "generation")
			spec := taskSpec("resource observation")
			spec.Source = &sdk.Source{
				PluginID: "alpha", ConnectionID: connection,
				Resource: &resourcev2.ResourceNavigationIntent{
					PluginID: "alpha", TargetID: "target", Representation: "default",
					Route: resourcev2.AccessRoute{Connection: "resource-connection"},
					Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
						Provider: "alpha", Authority: "authority", Type: "resource", ID: "object",
					}},
				},
			}
			ctx := context.Background()
			if _, err := reporter.BeginTask(ctx, sdk.BeginTaskRequest{Spec: spec}); err == nil {
				t.Fatal("task accepted a mismatched source connection")
			}
			if _, err := reporter.PublishMessage(ctx, spec); err == nil {
				t.Fatal("message accepted a mismatched source connection")
			}
			if _, err := reporter.UpsertAlert(ctx, sdk.AlertRequest{
				Spec: spec, Key: "rule", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano),
			}); err == nil {
				t.Fatal("alert accepted a mismatched source connection")
			}
			if snapshot := s.Snapshot(); snapshot.Revision != 0 || len(snapshot.Records) != 0 {
				t.Fatalf("rejected observations mutated state: %+v", snapshot)
			}
			reloaded, err := NewService(root, nil)
			if err != nil {
				t.Fatalf("rejected observation poisoned persisted state: %v", err)
			}
			if len(reloaded.Snapshot().Records) != 0 {
				t.Fatal("rejected observation persisted a record")
			}
			spec.Source.ConnectionID = spec.Source.Resource.Route.Connection
			if _, err := reporter.PublishMessage(ctx, spec); err != nil {
				t.Fatalf("valid source connection was rejected: %v", err)
			}
		})
	}
}

func TestReporterRejectsCancellationAndTypedTaskData(t *testing.T) {
	s, _ := testService(t)
	reporter := s.Reporter("alpha", "generation")
	ctx := context.Background()
	spec := taskSpec("work")
	onCancel := func() { t.Error("unsupported plugin cancellation ran") }
	for _, req := range []sdk.BeginTaskRequest{
		{Spec: spec, Cancellation: "stop", OnCancel: onCancel},
		{Spec: spec, Cancellation: "detach", OnCancel: onCancel},
		{Spec: spec, OnCancel: onCancel},
	} {
		if _, err := reporter.BeginTask(ctx, req); err == nil {
			t.Fatalf("accepted unsupported plugin cancellation %q", req.Cancellation)
		}
	}

	task, beginErr := reporter.BeginTask(ctx, sdk.BeginTaskRequest{Spec: spec})
	if beginErr != nil {
		t.Fatal(beginErr)
	}
	data := &resourcev2.Value{Kind: "string", String: "untrusted"}
	report := sdk.ReportTaskRequest{ID: task.ID, Presentation: spec.Presentation, Data: data}
	if _, err := reporter.ReportTask(ctx, report); err == nil {
		t.Fatal("accepted untrusted typed progress")
	}
	finish := sdk.FinishTaskRequest{ID: task.ID, State: "succeeded", Data: data}
	if _, err := reporter.FinishTask(ctx, finish); err == nil {
		t.Fatal("accepted untrusted typed result")
	}
	snapshot := s.Snapshot()
	if snapshot.Revision != task.Revision || len(snapshot.Records) != 1 || snapshot.Records[0].Data != nil {
		t.Fatalf("unsupported reports changed activity: %+v", snapshot)
	}
}

func actionIntentPresentation(input resourcev2.Value) resourcev2.ActivityPresentation {
	return resourcev2.ActivityPresentation{Title: "Review work", Actions: []resourcev2.ActivityAction{{
		ID: "review", Kind: "resource-action", Label: "Review",
		Intent: &resourcev2.ResourceActionIntent{PluginID: "alpha", Request: resourcev2.ActionRequest{
			Action: "review", Input: input, Route: resourcev2.AccessRoute{Connection: "test-connection"},
			Reference: resourcev2.ResourceReference{Address: resourcev2.ResourceAddress{
				Provider: "alpha", Authority: "test-authority", Type: "record", Scope: []resourcev2.ScopeEntry{}, ID: "item",
			}},
		}},
	}}}
}

func TestActivityProducersCannotPublishUnsupportedIntents(t *testing.T) {
	s, _ := testService(t)
	ui := "ui:" + strings.Repeat("a", 32)
	if err := s.ActivateProducer(ui); err != nil {
		t.Fatal(err)
	}
	reporter := s.Reporter("alpha", "generation")
	publishers := map[string]func(sdk.Spec) (sdk.Record, error){
		"plugin": func(spec sdk.Spec) (sdk.Record, error) {
			return reporter.PublishMessage(context.Background(), spec)
		},
		"ui": func(spec sdk.Spec) (sdk.Record, error) {
			return s.publishMessage(ui, spec)
		},
	}
	tests := map[string]func(*resourcev2.ActivityAction){
		"cancel-task": func(a *resourcev2.ActivityAction) {
			a.Kind, a.TaskID, a.Intent = "cancel-task", strings.Repeat("b", 32), nil
		},
		"operationId": func(a *resourcev2.ActivityAction) {
			a.Intent.Request.OperationID = "caller-selected-id"
		},
		"expectedRevision": func(a *resourcev2.ActivityAction) {
			a.Intent.Request.ExpectedRevision = new("previewed-revision")
		},
		"connection scope": func(a *resourcev2.ActivityAction) {
			a.Intent.Request.Reference = resourcev2.ResourceReference{}
		},
		"plugin scope": func(a *resourcev2.ActivityAction) {
			a.Intent.Request.Reference = resourcev2.ResourceReference{}
			a.Intent.Request.Route = resourcev2.AccessRoute{}
		},
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			p := actionIntentPresentation(resourcev2.Value{Kind: "null"})
			mutate(&p.Actions[0])
			if err := resourcev2.ValidateActivityPresentation(p); err != nil {
				t.Fatalf("unsupported intent must reach host admission: %v", err)
			}
			for producer, publish := range publishers {
				if _, err := publish(sdk.Spec{Presentation: p}); err == nil {
					t.Errorf("%s accepted %s", producer, name)
				}
			}
		})
	}
	if s.Snapshot().Revision != 0 {
		t.Fatal("unsupported intents changed history")
	}
	for producer, publish := range publishers {
		p := actionIntentPresentation(resourcev2.Value{Kind: "null"})
		if _, err := publish(sdk.Spec{Presentation: p}); err != nil {
			t.Errorf("%s rejected a supported activity action: %v", producer, err)
		}
	}
}

func TestUICapabilitiesCannotMutateEachOthersAlerts(t *testing.T) {
	s, _ := testService(t)
	firstOwner := "ui:11111111111111111111111111111111"
	secondOwner := "ui:22222222222222222222222222222222"
	for _, owner := range []string{firstOwner, secondOwner} {
		if err := s.ActivateProducer(owner); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().UTC()
	req := sdk.AlertRequest{Spec: taskSpec("first alert"), Key: "shared-rule", ObservedAt: at.Format(time.RFC3339Nano)}
	first, err := s.upsertAlert(firstOwner, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.resolveAlert(secondOwner, sdk.ResolveAlertRequest{
		Key: req.Key, ObservedAt: at.Add(time.Second).Format(time.RFC3339Nano),
	}); err == nil {
		t.Fatal("second capability resolved first capability's alert")
	}
	req.Presentation.Title = "second alert"
	req.ObservedAt = at.Add(2 * time.Second).Format(time.RFC3339Nano)
	second, err := s.upsertAlert(secondOwner, req)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID {
		t.Fatal("second capability updated first capability's alert")
	}
	if _, err = s.resolveAlert(secondOwner, sdk.ResolveAlertRequest{
		Key: req.Key, ObservedAt: at.Add(3 * time.Second).Format(time.RFC3339Nano),
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.retire(secondOwner); err != nil {
		t.Fatal(err)
	}
	for _, record := range s.Snapshot().Records {
		if record.ID == first.ID {
			if record.Alert.State != "firing" || record.Alert.Occurrences != 1 || record.Presentation.Title != "first alert" {
				t.Fatalf("cross-capability operation mutated first alert: %+v", record)
			}
			return
		}
	}
	t.Fatal("first capability's alert disappeared")
}

func TestInvalidNativeOwnerCannotPoisonHistory(t *testing.T) {
	service, root := testService(t)
	for _, owner := range []string{"native:", "native:invalid/plugin"} {
		if _, err := service.BeginOwnedTask(owner, taskSpec("invalid source"), nil); err == nil {
			t.Fatal("invalid native producer admitted", owner)
		}
	}
	if snapshot := service.Snapshot(); snapshot.Revision != 0 || len(snapshot.Records) != 0 {
		t.Fatal("invalid native identity persisted a record")
	}
	if _, err := NewService(root, nil); err != nil {
		t.Fatal("rejected native identity poisoned startup", err)
	}
}
