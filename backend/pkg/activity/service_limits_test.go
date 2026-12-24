package activity

import (
	"context"
	"errors"
	"fmt"
	"testing"

	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

func TestTaskAdmissionBoundReleasesAfterOutcome(t *testing.T) {
	service, _ := testService(t)
	firstID := ""
	for range maxActiveTasksPerProducer {
		record, err := service.BeginOwnedTask("native:alpha", taskSpec("work"), nil)
		if err != nil {
			t.Fatal(err)
		}
		if firstID == "" {
			firstID = record.ID
		}
	}
	if _, err := service.BeginOwnedTask("native:alpha", taskSpec("overflow"), nil); err == nil {
		t.Fatal("producer exceeded active task limit")
	}
	if _, err := service.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: firstID, State: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.BeginOwnedTask("native:alpha", taskSpec("new work"), nil); err != nil {
		t.Fatal("real outcome did not release admission", err)
	}
}

// An automation never takes the last automationTaskHeadroom of a producer's active tasks: its runs are refused with the limit error while the producer is half
// empty, the runs of everyone else still begin up to the whole limit, another producer is not touched, and a place that an outcome frees inside the headroom is
// not an automation's either.
func TestAutomationTasksNeverTakeTheLastOfAProducersTasks(t *testing.T) {
	service, _ := testService(t)
	const owner = "native:alpha"
	var first string
	for range maxActiveTasksPerProducer - automationTaskHeadroom {
		record, err := service.BeginAutomationTask(owner, taskSpec("fix"), "grant-0001", nil)
		if err != nil {
			t.Fatal(err)
		}
		if first == "" {
			first = record.ID
		}
	}
	if _, err := service.BeginAutomationTask(owner, taskSpec("one more"), "grant-0001", nil); !errors.Is(err, ErrLimit) {
		t.Fatalf("an automation took the headroom of the producer: %v", err)
	}
	if _, err := service.BeginAutomationTask("native:beta", taskSpec("fix"), "grant-0002", nil); err != nil {
		t.Fatal("the headroom of one producer refused another's automation", err)
	}
	for range automationTaskHeadroom {
		if _, err := service.BeginUserActionTask(owner, taskSpec("work"), nil); err != nil {
			t.Fatal("a person's task did not begin in the headroom", err)
		}
	}
	if _, err := service.BeginOwnedTask(owner, taskSpec("overflow"), nil); !errors.Is(err, ErrLimit) {
		t.Fatalf("the producer exceeded its active task limit: %v", err)
	}
	if _, err := service.FinishOwnedTask(owner, sdk.FinishTaskRequest{ID: first, State: "succeeded"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.BeginAutomationTask(owner, taskSpec("fix"), "grant-0001", nil); !errors.Is(err, ErrLimit) {
		t.Fatalf("an automation took a place inside the headroom when a task ended: %v", err)
	}
}

func TestSubscriptionAdmissionAndViewCleanup(t *testing.T) {
	service, _ := testService(t)
	for range maxSubscriptionsPerOwner {
		if _, err := service.Subscribe("view"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := service.Subscribe("view"); err == nil {
		t.Fatal("view exceeded subscription limit")
	}
	service.DropSubscriptions("view")
	if _, err := service.Subscribe("view"); err != nil {
		t.Fatal("view cleanup did not release admission", err)
	}
}

func TestRetirementReleasesProducerAdmissionWithoutReauthorizingOldReporter(t *testing.T) {
	service, _ := testService(t)
	ctx := context.Background()
	old := service.Reporter("alpha", "old")
	if err := service.RetireProducer("alpha", "old"); err != nil {
		t.Fatal(err)
	}
	for i := range maxProducerOwners * 2 {
		generation := fmt.Sprint(i)
		service.Reporter("alpha", generation)
		if err := service.RetireProducer("alpha", generation); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := old.BeginTask(ctx, sdk.BeginTaskRequest{Spec: taskSpec("late replay")}); err == nil {
		t.Fatal("retired producer became authorized after cleanup")
	}
	current := service.Reporter("alpha", "current")
	if _, err := current.BeginTask(ctx, sdk.BeginTaskRequest{Spec: taskSpec("current work")}); err != nil {
		t.Fatal("retirement leaked producer admission", err)
	}
}
