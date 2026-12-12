package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func quarantineFiles(t *testing.T, root *appstate.ScopedRoot) []string {
	t.Helper()
	entries, err := root.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "activities.json.invalid.") {
			found = append(found, entry.Name())
		}
	}
	return found
}

func TestUnreadableHistoryIsQuarantinedNotFatal(t *testing.T) {
	fixtures := map[string][]byte{
		"truncated":     []byte(`{"version":1,"revision":4,"records":{"a`),
		"unknown field": []byte(`{"version":1,"revision":0,"records":{},"extra":true}`),
		"future":        []byte(`{"version":2,"revision":0,"records":{}}`),
		"not json":      []byte("sensitive text that is not json"),
		"nil records":   []byte(`{"version":1,"revision":0,"records":null}`),
		"oversize":      nil,
	}
	for name, data := range fixtures {
		t.Run(name, func(t *testing.T) {
			_, root := testService(t)
			if data == nil {
				data = make([]byte, maxActivityFileBytes+1)
			}
			if err := root.WriteFile("activities.json", data, 0600); err != nil {
				t.Fatal(err)
			}

			s, err := NewService(root, nil)
			if err != nil {
				t.Fatalf("a bad history file must not stop startup: %v", err)
			}
			if snapshot := s.Snapshot(); snapshot.Revision != 0 || len(snapshot.Records) != 0 {
				t.Fatalf("expected empty state, got %+v", snapshot)
			}

			moved := quarantineFiles(t, root)
			if len(moved) != 1 {
				t.Fatalf("expected one quarantine file, got %v", moved)
			}
			if failure := s.LoadFailure(); failure == nil || failure.Quarantine != moved[0] || failure.Cause == nil {
				t.Fatalf("load failure not reported: %+v", failure)
			}
			kept, err := root.ReadFile(moved[0])
			if err != nil {
				t.Fatal(err)
			}
			if string(kept) != string(data) {
				t.Fatal("quarantine file does not hold the original bytes")
			}
			info, err := root.Stat(moved[0])
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Fatalf("quarantine file mode %v, want the original 0600", info.Mode().Perm())
			}
			if _, err := NewService(root, nil); err != nil {
				t.Fatalf("history rewritten after quarantine does not load: %v", err)
			}
		})
	}
}

func TestSavedTaskHistoryRetainsLegacyAndOptionalMetadata(t *testing.T) {
	_, root := testService(t)
	state := persistedValidationFixture()
	legacy := state.Records[strings.Repeat("a", 32)]
	legacy.Record.Task = &sdk.Task{State: "unknown", Cancellation: "unsupported", UnknownReason: "producer-lost"}
	state.Records[legacy.Record.ID] = legacy

	record := legacy.Record
	record.ID = strings.Repeat("b", 32)
	record.Revision = 2
	record.FinishedAt = record.UpdatedAt
	record.Task = &sdk.Task{State: "cancelled", Cancellation: "acknowledged", CancelEffect: "stop"}
	record.Action = &sdk.ActionPin{
		ID: "restart", Label: "Restart", Scope: "instance", Digest: strings.Repeat("a", 64),
	}
	record.Data = &resourcev2.Value{Kind: "map", Map: map[string]resourcev2.Value{
		"affected": {Kind: "uint64", Uint: "18446744073709551615"},
	}}
	state.Records[record.ID] = storedRecord{Owner: legacy.Owner, Record: record}
	state.Revision = record.Revision
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err = root.WriteFile("activities.json", data, 0600); err != nil {
		t.Fatal(err)
	}

	// Startup writes recovered history back to disk, so load twice.
	for range 2 {
		s, loadErr := NewService(root, nil)
		if loadErr != nil {
			t.Fatal(loadErr)
		}
		if failure := s.LoadFailure(); failure != nil {
			t.Fatalf("saved tasks were quarantined: %v", failure.Cause)
		}
		got := s.Snapshot()
		if got.Revision != state.Revision || len(got.Records) != len(state.Records) {
			t.Fatalf("saved history was not retained: %+v", got)
		}
		for _, r := range got.Records {
			if !reflect.DeepEqual(r, state.Records[r.ID].Record) {
				t.Fatalf("saved task changed during replay: %+v", r)
			}
		}
	}
}

func TestLegacyUICancellationIntentIsRemovedWithoutLosingHistory(t *testing.T) {
	_, root := testService(t)
	state := persistedValidationFixture()
	id := strings.Repeat("a", 32)
	entry := state.Records[id]
	entry.Owner = "ui"
	entry.Record.Kind, entry.Record.Task = "message", nil
	entry.Record.Presentation = actionIntentPresentation(resourcev2.Value{Kind: "null"})
	entry.Record.Presentation.Actions = append(entry.Record.Presentation.Actions, resourcev2.ActivityAction{
		ID: "cancel", Label: "Cancel", Kind: "cancel-task", TaskID: strings.Repeat("b", 32),
	})
	state.Records[id] = entry
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err = root.WriteFile("activities.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure := s.LoadFailure(); failure != nil {
		t.Fatalf("legacy UI history was quarantined: %v", failure.Cause)
	}
	want := entry.Record.Presentation
	want.Actions = want.Actions[:1]
	for _, snapshot := range []sdk.Snapshot{s.Snapshot(), readActionBaselineSnapshot(t, root)} {
		if len(snapshot.Records) != 1 || snapshot.Records[0].ID != id ||
			!reflect.DeepEqual(snapshot.Records[0].Presentation, want) {
			t.Fatalf("expected preserved history without a cancellation control: %+v", snapshot)
		}
	}
}

func activeHistoryFixture(count int) diskState {
	state := persistedValidationFixture()
	template := state.Records[strings.Repeat("a", 32)]
	clear(state.Records)
	state.Revision = uint64(count)
	for i := range count {
		id := fmt.Sprintf("%032x", i+1)
		v := template
		v.Owner = fmt.Sprintf("native:fixture-%d", i/maxActiveTasksPerProducer)
		v.Record.ID, v.Record.Revision = id, uint64(i+1)
		state.Records[id] = v
	}
	return state
}

func TestRecoveryFitsSDKJSONNodeBudget(t *testing.T) {
	_, root := testService(t)
	const tasks = 20
	state := activeHistoryFixture(tasks)
	for id, v := range state.Records {
		v.Owner = "native:alpha"
		v.Record.Presentation = actionIntentPresentation(resourcev2.Value{Kind: "list"})
		state.Records[id] = v
	}
	skeleton, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	envelopeNodes, _ := activityJSONShape(skeleton)
	// Every null tag adds an object and its kind string. The legacy bytes fit
	// the SDK limit, but adding a reason and finishedAt to each row will not.
	leaves := (resourcev2.MaxValueNodes - envelopeNodes - tasks) / 2
	perTask, remainder := leaves/tasks, leaves%tasks
	items := make([]resourcev2.Value, perTask+1)
	for i := range items {
		items[i].Kind = "null"
	}
	for i := range tasks {
		id := fmt.Sprintf("%032x", i+1)
		v := state.Records[id]
		count := perTask
		if i < remainder {
			count++
		}
		v.Record.Presentation.Actions[0].Intent.Request.Input.List = items[:count]
	}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if validationErr := resourcev2.ValidateJSON(data); validationErr != nil {
		t.Fatalf("legacy fixture does not fit the replay budget: %v", validationErr)
	}
	if err = root.WriteFile("activities.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if failure := s.LoadFailure(); failure != nil {
		t.Fatalf("valid legacy history was quarantined: %v", failure.Cause)
	}
	snapshot := readActionBaselineSnapshot(t, root)
	if len(snapshot.Records) != tasks-1 {
		t.Fatalf("recovered %d tasks, want %d after minimal pruning", len(snapshot.Records), tasks-1)
	}
	for _, v := range snapshot.Records {
		if v.Task.State != "unknown" || v.Task.UnknownReason != "observation-lost" || v.FinishedAt == "" {
			t.Fatalf("recovery claimed an unobserved outcome: %+v", v.Task)
		}
	}
}

func TestHistoryReservesTerminalTaskMetadata(t *testing.T) {
	s, _ := testService(t)
	const tasks, room = 260, 40 << 10
	s.state = activeHistoryFixture(tasks)
	id := fmt.Sprintf("%032x", tasks)
	for key, v := range s.state.Records {
		v.Record.Presentation.Details = "x"
		s.state.Records[key] = v
	}
	skeleton, err := json.Marshal(s.state)
	if err != nil {
		t.Fatal(err)
	}
	details := strings.Repeat("x", 65536)
	remaining := maxActivityFileBytes - room - len(skeleton)
	for key, v := range s.state.Records {
		if key != id {
			growth := min(len(details)-1, remaining)
			v.Record.Presentation.Details = details[:growth+1]
			s.state.Records[key] = v
			remaining -= growth
		}
	}
	if remaining != 0 {
		t.Fatalf("active history fixture has %d bytes unassigned", remaining)
	}
	if _, err = s.persistFittedLocked(""); err != nil {
		t.Fatalf("active history with terminal headroom did not fit: %v", err)
	}
	target := s.state.Records[id]
	presentation := target.Record.Presentation
	presentation.Details = details[:room-32]
	_, err = s.ReportOwnedTask(target.Owner, sdk.ReportTaskRequest{ID: id, Presentation: presentation})
	if !errors.Is(err, errStorageLimit) {
		t.Fatalf("progress consumed headroom needed by active tasks: %v", err)
	}
	done, err := s.FinishOwnedTask(target.Owner, sdk.FinishTaskRequest{ID: id, State: "failed"})
	if err != nil {
		t.Fatalf("unchanged presentation fit, but terminal metadata did not: %v", err)
	}
	if done.Task.State != "failed" || done.FinishedAt == "" || done.Presentation.Details != "x" {
		t.Fatalf("terminal commit lost the outcome or retained rejected progress: %+v", done.Task)
	}
}

func TestHistoryRejectsPresentationTooDeepToReplay(t *testing.T) {
	s, root := testService(t)
	input := resourcev2.Value{Kind: "null"}
	for range 28 {
		input = resourcev2.Value{Kind: "list", List: []resourcev2.Value{input}}
	}
	presentation := actionIntentPresentation(input)
	if err := resourcev2.ValidateActivityPresentation(presentation); err != nil {
		t.Fatalf("fixture must fit the presentation envelope: %v", err)
	}
	if _, err := s.publishMessage("native:alpha", sdk.Spec{Presentation: presentation}); err == nil {
		t.Fatal("accepted a presentation that exceeds the replay envelope depth")
	}
	if snapshot := readActionBaselineSnapshot(t, root); snapshot.Revision != 0 || len(snapshot.Records) != 0 {
		t.Fatal("unreadable presentation changed the durable history")
	}
}

func TestSecondBadHistoryNeverOverwritesEarlierQuarantine(t *testing.T) {
	_, root := testService(t)
	for _, evidence := range []string{"first bad file", "second bad file"} {
		if err := root.WriteFile("activities.json", []byte(evidence), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := NewService(root, nil); err != nil {
			t.Fatal(err)
		}
	}
	moved := quarantineFiles(t, root)
	if len(moved) != 2 {
		t.Fatalf("expected two quarantine files, got %v", moved)
	}
	seen := map[string]bool{}
	for _, name := range moved {
		data, err := root.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		seen[string(data)] = true
	}
	if !seen["first bad file"] || !seen["second bad file"] {
		t.Fatalf("an earlier quarantine file was overwritten: %v", seen)
	}
}

func TestHistoryOverflowPrunesOldestInsteadOfRejectingEveryCommit(t *testing.T) {
	s, root := testService(t)
	spec := taskSpec("large")
	spec.Presentation.Details = strings.Repeat("x", 64000)
	seed, err := s.publishMessage("native:alpha", spec)
	if err != nil {
		t.Fatal(err)
	}

	// Fill the file to just under its cap with eligible messages.
	state := diskState{Version: 1, Records: map[string]storedRecord{}}
	for i := 1; i <= 250; i++ {
		record := seed
		record.ID = fmt.Sprintf("%032x", i)
		record.Revision = uint64(i)
		state.Records[record.ID] = storedRecord{Record: record, Owner: "native:alpha"}
	}
	state.Revision = 250
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= maxActivityFileBytes {
		t.Fatalf("fixture already over the cap: %d", len(data))
	}
	if err := root.WriteFile("activities.json", data, 0600); err != nil {
		t.Fatal(err)
	}
	full, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}

	var last sdk.Record
	for i := range 12 {
		spec.Presentation.Title = fmt.Sprintf("after %d", i)
		last, err = full.publishMessage("native:alpha", spec)
		if err != nil {
			t.Fatalf("commit %d rolled back at the storage cap: %v", i, err)
		}
	}
	on, err := os.Stat(root.ResolvePath("activities.json"))
	if err != nil {
		t.Fatal(err)
	}
	if on.Size() > maxActivityFileBytes {
		t.Fatalf("file over cap: %d", on.Size())
	}
	found := false
	for _, record := range full.Snapshot().Records {
		found = found || record.ID == last.ID
	}
	if !found {
		t.Fatal("the newest record must survive pruning")
	}
}
