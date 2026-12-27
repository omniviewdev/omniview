package activity

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func testService(t *testing.T) (*Service, *appstate.ScopedRoot) {
	t.Helper()
	state, err := appstate.New(appstate.WithRoot(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	root := state.RootDir()
	s, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func taskSpec(title string) sdk.Spec {
	return sdk.Spec{Presentation: resourcev2.ActivityPresentation{Title: title}}
}

func mustRecord(t *testing.T, r sdk.Record, err error) sdk.Record {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProducerOwnershipAndRetirement(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	a := s.Reporter("alpha", "generation-one")
	b := s.Reporter("beta", "generation-one")
	r, err := a.BeginTask(ctx, sdk.BeginTaskRequest{Spec: taskSpec("work")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.FinishTask(ctx, sdk.FinishTaskRequest{ID: r.ID, State: "succeeded"}); err == nil {
		t.Fatal("cross-plugin finish accepted")
	}
	spoof := taskSpec("spoof")
	spoof.Source = &sdk.Source{PluginID: "beta"}
	if _, err = a.BeginTask(ctx, sdk.BeginTaskRequest{Spec: spoof}); err == nil {
		t.Fatal("spoofed source accepted")
	}
	if err = s.RetireProducer("alpha", "generation-one"); err != nil {
		t.Fatal(err)
	}
	if _, err = a.ReportTask(ctx, sdk.ReportTaskRequest{ID: r.ID, Presentation: r.Presentation}); err == nil {
		t.Fatal("retired producer accepted")
	}
	snapshot := s.Snapshot()
	if task := snapshot.Records[0].Task; task.State != "unknown" || task.UnknownReason != "observation-lost" {
		t.Fatal("lost producer claimed terminal outcome")
	}
}

func TestCancellationAndPresentationStayIndependent(t *testing.T) {
	s, _ := testService(t)
	called := 0
	r, err := s.BeginOwnedTask("native:alpha", taskSpec("work"), func() error {
		called++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err = s.SetPresentation(sdk.SetPresentationRequest{
		ID: r.ID, Collapsed: &yes, ToastDismissed: &yes, Read: &yes,
	}); err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Fatal("presentation cancelled work")
	}
	requested, err := s.RequestCancellation(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if requested.Task.State != "starting" || requested.Task.Cancellation != "requested" || requested.Task.CancelEffect != "stop" || called != 1 {
		t.Fatalf("false cancellation outcome: %+v", requested.Task)
	}
	if _, cancelErr := s.RequestCancellation(r.ID); cancelErr != nil || called != 1 {
		t.Fatalf("repeated cancellation changed callback count to %d: %v", called, cancelErr)
	}
	r, err = s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: r.ID, State: "succeeded"})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Visibility.Collapsed || r.Visibility.ToastDismissed || r.Visibility.Read {
		t.Fatal("what was read and closed before the end is not the end")
	}
	if r.Task.State != "succeeded" {
		t.Fatal("cancel request replaced real outcome")
	}
}

func TestFinishUnknownRecordsObservationLoss(t *testing.T) {
	s, root := testService(t)
	record, err := s.BeginOwnedTask("native:alpha", taskSpec("work"), func() error {
		t.Error("losing observation cancelled work")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	finished, err := s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: record.ID, State: "unknown"})
	if err != nil {
		t.Fatal(err)
	}
	if finished.FinishedAt == "" || finished.Task.UnknownReason != "observation-lost" ||
		finished.Task.Cancellation != "unsupported" || finished.Task.CancelEffect != "" {
		t.Fatalf("lost observation left a cancellable or unfinished task: %+v", finished)
	}
	reopened, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure := reopened.LoadFailure(); failure != nil {
		t.Fatalf("lost observation was not readable: %v", failure.Cause)
	}
	got := reopened.Snapshot().Records[0]
	if got.FinishedAt != finished.FinishedAt || *got.Task != *finished.Task {
		t.Fatalf("restart changed lost observation: %+v", got)
	}
}

func TestAlertFreshnessAndRestartGeneration(t *testing.T) {
	s, root := testService(t)
	ctx := context.Background()
	p := s.Reporter("alpha", "one")
	at := time.Now().UTC()
	req := sdk.AlertRequest{
		Spec: taskSpec("pressure"), Key: "connection/resource/rule/dimension",
		ObservedAt: at.Format(time.RFC3339Nano),
	}
	r, err := p.UpsertAlert(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	stale := sdk.ResolveAlertRequest{Key: req.Key, ObservedAt: at.Add(-time.Second).Format(time.RFC3339Nano)}
	r, err = p.ResolveAlert(ctx, stale)
	if err != nil {
		t.Fatal(err)
	}
	if r.Alert.State != "firing" || r.Alert.Occurrences != 1 {
		t.Fatal("stale recovery changed alert")
	}
	restarted, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restarted.Snapshot().Records[0].Alert.State != "unknown" {
		t.Fatal("restart retained false live observation")
	}
	p2 := restarted.Reporter("alpha", "two")
	req.ObservedAt = at.Add(time.Second).Format(time.RFC3339Nano)
	r2, err := p2.UpsertAlert(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if r2.ID != r.ID || r2.Alert.Occurrences != 2 {
		t.Fatal("generation change duplicated alert")
	}
	r2, err = p2.ResolveAlert(ctx, sdk.ResolveAlertRequest{
		Key: req.Key, ObservedAt: at.Add(2 * time.Second).Format(time.RFC3339Nano),
	})
	if err != nil || r2.Alert.State != "resolved" {
		t.Fatal("fresh recovery did not resolve", err)
	}
}

func TestSubscriptionAttachAndRevision(t *testing.T) {
	s, _ := testService(t)
	var changes []Change
	s.emit = func(_ string, c Change) {
		changes = append(changes, c)
	}
	sub, err := s.Subscribe("view")
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.BeginOwnedTask("native:alpha", taskSpec("work"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Fatal("unattached subscription emitted")
	}
	snapshot, err := s.Attach("view", sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Revision <= sub.Snapshot.Revision || len(snapshot.Records) != 1 {
		t.Fatal("attach missed pre-listener update")
	}
	r, err = s.ReportOwnedTask("native:alpha", sdk.ReportTaskRequest{
		ID: r.ID, Presentation: taskSpec("updated").Presentation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Revision <= snapshot.Revision ||
		len(changes[0].Records) != 1 || changes[0].Records[0].Revision != r.Revision {
		t.Fatal("revision not monotonic")
	}
	if err = s.Unsubscribe("view", sub.ID); err != nil {
		t.Fatal(err)
	}
	if !active(s.Snapshot().Records[0].Record) {
		t.Fatal("unsubscribe ended producer")
	}
}

func TestANewMessageIsKeptThoughTheClockWentBack(t *testing.T) {
	s, _ := testService(t)
	for i := 1; i <= messageLimit; i++ {
		id := fmt.Sprintf("%032x", i)
		s.state.Records[id] = storedRecord{Owner: "ui", Actor: nil, NativeAction: nil, Record: sdk.Record{
			ID: id, Revision: uint64(i), Kind: "message", Severity: "info",
			CreatedAt: "9999-01-01T00:00:00Z", UpdatedAt: "9999-01-01T00:00:00Z",
			Presentation: taskSpec("history").Presentation,
		}}
		s.tally = nil
	}
	s.state.Revision = messageLimit
	var changes []Change
	watchActionBaseline(t, s, func(_ string, c Change) { changes = append(changes, c) })
	record, err := s.publishMessage("ui", taskSpec("new"))
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Revision != record.Revision ||
		len(changes[0].Records) != 1 || len(changes[0].RemovedIDs) != 1 || changes[0].RemovedIDs[0] != fmt.Sprintf("%032x", 1) {
		t.Fatalf("change did not reflect final retention state: %+v", changes)
	}
}

func TestRestartAndBoundedTerminalRetention(t *testing.T) {
	s, root := testService(t)
	activeTask, err := s.BeginOwnedTask("native:alpha", taskSpec("active"), nil)
	if err != nil {
		t.Fatal(err)
	}
	fillHistory(s, "native:alpha", historyLimit, stateSucceeded, "")
	for i := range 3 {
		endedTask(t, s, "native:alpha", strconv.Itoa(i), stateSucceeded)
	}
	snapshot := s.Snapshot()
	if len(snapshot.Records) != historyLimit+1 {
		t.Fatalf("history unbounded: %d", len(snapshot.Records))
	}
	if err = s.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	snapshot = s.Snapshot()
	if len(snapshot.Records) != 1 || snapshot.Records[0].ID != activeTask.ID {
		t.Fatal("clear removed active work")
	}
	restarted, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := restarted.Snapshot().Records[0]
	if r.Task.State != "unknown" || r.Task.UnknownReason != "observation-lost" || r.FinishedAt == "" {
		t.Fatal("restart claimed work continued")
	}
}

func openRollbackHistory(t *testing.T, finished bool) (*Service, *appstate.ScopedRoot, sdk.Record) {
	t.Helper()
	_, root := newActionBaselineService(t)
	state := persistedValidationFixture()
	id := strings.Repeat("a", 32)
	entry := state.Records[id]
	at := time.Now().UTC()
	entry.Record.CreatedAt = at.Add(-time.Hour).Format(time.RFC3339Nano)
	// This timestamp is ahead of the host clock but its local clock digits
	// sort earlier than the host's UTC digits.
	offset := time.FixedZone("previous clock", -12*60*60)
	entry.Record.UpdatedAt = at.Add(2 * time.Hour).In(offset).Format(time.RFC3339Nano)
	if finished {
		entry.Record.Task.State = stateSucceeded
		entry.Record.FinishedAt = at.Add(time.Hour).Format(time.RFC3339Nano)
	}
	state.Records[id] = entry
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	s := openActivityFixture(t, root, string(data))
	if failure := s.LoadFailure(); failure != nil {
		t.Fatal(failure.Cause)
	}
	return s, root, state.Records[id].Record
}

func TestPresentationEditKeepsTimestampAfterClockRollback(t *testing.T) {
	s, root, before := openRollbackHistory(t, true)
	edited, err := s.SetPresentation(sdk.SetPresentationRequest{ID: before.ID, Read: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	if edited.Revision != before.Revision+1 || !edited.Visibility.Read ||
		edited.UpdatedAt != before.UpdatedAt || edited.FinishedAt != before.FinishedAt {
		t.Fatalf("edit changed the task timeline: %+v", edited)
	}
	replayed := actionBaselineRecord(t, readActionBaselineSnapshot(t, root), before.ID)
	if !replayed.Visibility.Read || replayed.UpdatedAt != before.UpdatedAt || replayed.FinishedAt != before.FinishedAt {
		t.Fatalf("edit did not survive replay: %+v", replayed)
	}
}

func TestRestartRecoveryKeepsTimestampAfterClockRollback(t *testing.T) {
	s, root, before := openRollbackHistory(t, false)
	for _, snapshot := range []Snapshot{s.Snapshot(), readActionBaselineSnapshot(t, root)} {
		recovered := actionBaselineRecord(t, snapshot, before.ID)
		if recovered.Revision <= before.Revision || recovered.Task.State != stateUnknown ||
			recovered.Task.UnknownReason != observationLost ||
			recovered.UpdatedAt != before.UpdatedAt || recovered.FinishedAt != before.UpdatedAt {
			t.Fatalf("recovery changed the task timeline: %+v", recovered)
		}
	}
}

func TestActivitySnapshotOrdersInstantsAcrossRFC3339Forms(t *testing.T) {
	s, _ := newActionBaselineService(t)
	timestamps := []string{
		"2026-01-01T00:00:00Z",
		"2026-01-01T00:00:00.001Z",
		"2025-12-31T20:30:00-04:00",
	}
	for i, timestamp := range timestamps {
		id := fmt.Sprintf("%032x", i+1)
		s.state.Records[id] = storedRecord{Owner: "ui", Actor: nil, NativeAction: nil, Record: sdk.Record{
			ID: id, Revision: uint64(i + 1), Kind: kindMessage, Severity: "info",
			CreatedAt: timestamp, UpdatedAt: timestamp, Presentation: taskSpec("history").Presentation,
		}}
		s.tally = nil
	}
	s.state.Revision = uint64(len(timestamps))
	records := s.Snapshot().Records
	if len(records) != len(timestamps) {
		t.Fatalf("snapshot lost timestamped records: %+v", records)
	}
	for i, record := range records {
		if record.CreatedAt != timestamps[i] {
			t.Fatalf("snapshot sorted timestamps as strings instead of instants: %+v", record)
		}
	}
}

func TestFailedCommitDoesNotPublishOrChangeTask(t *testing.T) {
	s, root := testService(t)
	r, err := s.BeginOwnedTask("native:alpha", taskSpec("work"), nil)
	if err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	sub, err := s.Subscribe("view")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Attach("view", sub.ID); err != nil {
		t.Fatal(err)
	}
	emitted := false
	s.emit = func(_ string, _ Change) {
		emitted = true
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.FinishOwnedTask("native:alpha", sdk.FinishTaskRequest{ID: r.ID, State: "succeeded"}); err == nil {
		t.Fatal("closed store accepted commit")
	}
	after := s.Snapshot()
	if emitted || after.Revision != before.Revision || after.Records[0].Task.State != "starting" {
		t.Fatal("failed persistence leaked observation")
	}
}

func TestFailedClearHistoryDoesNotPublishOrRemoveRecords(t *testing.T) {
	s, root := testService(t)
	if _, err := s.publishMessage("ui", taskSpec("history")); err != nil {
		t.Fatal(err)
	}
	before := s.Snapshot()
	sub, err := s.Subscribe("view")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Attach("view", sub.ID); err != nil {
		t.Fatal(err)
	}
	emitted := false
	s.emit = func(_ string, _ Change) {
		emitted = true
	}
	if err = root.Close(); err != nil {
		t.Fatal(err)
	}
	if err = s.ClearHistory(); err == nil {
		t.Fatal("closed store accepted history clear")
	}
	after := s.Snapshot()
	if emitted || after.Revision != before.Revision || len(after.Records) != len(before.Records) {
		t.Fatal("failed history clear leaked observation")
	}
	if after.Records[0].ID != before.Records[0].ID {
		t.Fatal("failed history clear replaced record")
	}
}

func TestWorkThatWasStoppedKeepsHowFarItWas(t *testing.T) {
	s, _ := testService(t)
	for state, kept := range map[string]bool{stateCancelled: true, stateFailed: true, stateUnknown: true, stateSucceeded: false} {
		spec := taskSpec("Copy")
		record, err := s.BeginOwnedTask(checkpointOwner, spec, nil)
		mustRecord(t, record, err)
		spec.Presentation.Progress = &resourcev2.ActivityProgress{Kind: "units", Current: "3", Total: "5", Unit: "items"}
		_, err = s.ReportOwnedTask(checkpointOwner, sdk.ReportTaskRequest{ID: record.ID, Presentation: spec.Presentation})
		require.NoError(t, err)
		final := taskSpec("Copy").Presentation
		record, err = s.FinishOwnedTask(checkpointOwner, sdk.FinishTaskRequest{ID: record.ID, State: state, Presentation: &final})
		mustRecord(t, record, err)
		require.Equal(t, kept, record.Presentation.Progress != nil, state)
	}
}

func TestAQuestionIsShownOnlyForTheRunThatWaits(t *testing.T) {
	s, _ := testService(t)
	front, raised := "question-2", []string{}
	frontend := &FrontendService{Service: s, Realm: invocation.NewScope(invocation.KindWindow), Front: func(question string) (bool, bool) {
		if front == "" || question != front {
			return false, front != ""
		}
		raised = append(raised, question)
		return true, false
	}}
	first, err := s.BeginOwnedTask(checkpointOwner, taskSpec("Copy"), nil)
	mustRecord(t, first, err)
	second, err := s.BeginOwnedTask(checkpointOwner, taskSpec("Move"), nil)
	mustRecord(t, second, err)
	show := func(id string) QuestionShown {
		shown, showErr := frontend.ShowQuestion(frontendCaller(1), id)
		require.NoError(t, showErr)
		return shown
	}
	require.Equal(t, QuestionShown{Shown: false, Another: true, Other: ""}, show(first.ID), "the question is of no run, such as an end")
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, second.ID, "question-2", 1))
	require.Equal(t, QuestionShown{Shown: false, Another: true, Other: second.ID}, show(first.ID), "the open one is another run's")
	require.Empty(t, raised, "and is not brought up in its place")
	require.Equal(t, QuestionShown{Shown: true, Another: false, Other: ""}, show(second.ID))
	require.Equal(t, []string{"question-2"}, raised)
	front = ""
	require.NoError(t, s.SetOwnedTaskAsking(checkpointOwner, second.ID, "", 1))
	require.Equal(t, QuestionShown{Shown: false, Another: false, Other: ""}, show(second.ID), "it is answered")
}
