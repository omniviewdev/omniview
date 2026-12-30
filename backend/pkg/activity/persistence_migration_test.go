package activity

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/appstate"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func readActivityFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func openActivityFixture(t *testing.T, root *appstate.ScopedRoot, data string) *Service {
	t.Helper()
	if err := root.WriteFile("activity-history.json", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := NewService(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestV1ActivityMigrationPreservesHistoryWithoutActionControls(t *testing.T) {
	fixture := readActivityFixture(t, "activities-v1")
	for _, flag := range []struct{ name, replacement string }{
		{"true", `"dangerous":true,`},
		{"false", `"dangerous":false,`},
		{"absent", ""},
	} {
		t.Run(flag.name, func(t *testing.T) {
			_, root := testService(t)
			// A message has an age: this one was told now.
			run, message, _ := strings.Cut(strings.ReplaceAll(fixture, `"dangerous":true,`, flag.replacement), `"`+strings.Repeat("b", 32)+`"`)
			data := run + `"` + strings.Repeat("b", 32) + `"` + regexp.MustCompile(`2026-01-01T00:0\d:0\dZ`).ReplaceAllString(message, now())
			assertV1MigratedHistory(t, root, openActivityFixture(t, root, data))
			reopened, err := NewService(root, nil)
			if err != nil {
				t.Fatal(err)
			}
			assertV1MigratedHistory(t, root, reopened)
		})
	}
}

func assertV1MigratedHistory(t *testing.T, root *appstate.ScopedRoot, s *Service) {
	t.Helper()
	if failure := s.LoadFailure(); failure != nil {
		t.Fatalf("legacy history quarantined: %v", failure.Cause)
	}
	got := s.Snapshot()
	if got.Revision < 2 || len(got.Records) != 2 {
		t.Fatalf("migration lost history: %+v", got)
	}
	r := actionBaselineRecord(t, got, strings.Repeat("a", 32))
	if r.Action != nil || r.Task == nil || r.Task.State != stateCancelled || r.Task.CancelEffect != cancelEffectStop ||
		r.FinishedAt != "2026-01-01T00:00:01Z" || r.UpdatedAt != r.FinishedAt || r.Revision != 1 ||
		r.Source.PluginID != "alpha" || !r.Visibility.Collapsed || !r.Visibility.Read ||
		r.Presentation.Details != "Keep this history" || r.Data == nil || r.Data.Map["affected"].Uint != "18446744073709551615" {
		t.Fatalf("migration changed task evidence: %+v", r)
	}
	if actions := r.Presentation.Actions; len(actions) != 1 || actions[0].Kind != "navigate-resource" ||
		actions[0].Target == nil || actions[0].Target.Reference.Address.ID != "item" {
		t.Fatalf("migration lost navigation or retained execution controls: %+v", actions)
	}
	message := actionBaselineRecord(t, got, strings.Repeat("b", 32))
	if message.Presentation.Title != "Saved UI message" || len(message.Presentation.Actions) != 0 {
		t.Fatalf("migration changed UI history or kept obsolete cancellation: %+v", message)
	}
	written, err := root.ReadFile("activity-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var envelope struct {
		Version uint32 `json:"version"`
	}
	if err = json.Unmarshal(written, &envelope); err != nil || envelope.Version != 2 {
		t.Fatalf("migration did not write v2: version %d, error %v", envelope.Version, err)
	}
	for _, obsolete := range []string{"dangerous", "expectedDescriptor", "discarded argument", "restart-again"} {
		if strings.Contains(string(written), obsolete) {
			t.Fatalf("rewritten history retained %q", obsolete)
		}
	}
}

func TestV2SavedActionSchemaAndPinRoundTrip(t *testing.T) {
	_, root := testService(t)
	s := openActivityFixture(t, root, readActivityFixture(t, "activities-v2"))
	if failure := s.LoadFailure(); failure != nil {
		t.Fatal(failure.Cause)
	}
	for _, snapshot := range []Snapshot{s.Snapshot(), readActionBaselineSnapshot(t, root)} {
		r := actionBaselineRecord(t, snapshot, strings.Repeat("c", 32))
		if r.Action == nil || r.Action.ID != "remove" || r.Action.Effect != sdkaction.EffectDestructive ||
			r.Action.Digest != strings.Repeat("f", 64) {
			t.Fatalf("pin changed: %+v", r.Action)
		}
		if len(r.Presentation.Actions) != 1 || r.Presentation.Actions[0].Intent == nil {
			t.Fatal("saved intent removed")
		}
		d := r.Presentation.Actions[0].Intent.Request.ExpectedDescriptor
		if d == nil || d.Effect != sdkaction.EffectWrite || d.Presentation == nil || d.Presentation.Agent == nil || *d.Presentation.Agent {
			t.Fatalf("saved descriptor lost effect or agent opt-out: %+v", d)
		}
		schema := d.ParamsSchema
		if schema == nil || schema.Description != "Exact counts" || schema.AdditionalProperties == nil || *schema.AdditionalProperties {
			t.Fatalf("saved schema changed: %+v", schema)
		}
		count := schema.Properties["counts"]
		if count.Type != sdkaction.SchemaArray || count.Items == nil || count.Items.Minimum == nil || *count.Items.Minimum != "9007199254740993" {
			t.Fatalf("saved schema lost the exact array-item bound: %+v", count)
		}
	}
}

func TestSavedOpenUIPinWithoutCancellationReplays(t *testing.T) {
	_, root := testService(t)
	data := strings.Replace(readActivityFixture(t, "activities-v2"), `"effect":"destructive"`, `"effect":"open-ui"`, 1)
	s := openActivityFixture(t, root, data)
	if failure := s.LoadFailure(); failure != nil {
		t.Fatal(failure.Cause)
	}
	r := actionBaselineRecord(t, s.Snapshot(), strings.Repeat("c", 32))
	if r.Action == nil || r.Action.Effect != sdkaction.EffectOpenUI || r.Task.Cancellation != cancellationUnsupported {
		t.Fatalf("open-ui pin lost or gained cancellation: %+v", r)
	}
}

func TestSavedActionHistoryRejectsUntrustedFields(t *testing.T) {
	v1 := readActivityFixture(t, "activities-v1")
	v2 := readActivityFixture(t, "activities-v2")
	openUI := strings.Replace(v2, `"effect":"destructive"`, `"effect":"open-ui"`, 1)
	for _, tc := range []struct{ name, fixture, old, replacement string }{
		{"legacy pin provenance", v1, `"owner":"native:alpha"`, `"owner":"plugin:alpha:generation"`},
		{"legacy unknown record field", v1, `"kind":"task"`, `"kind":"task","extra":true`},
		{"legacy reserved operation ID", v1, `"action":"restart",`, `"action":"restart","operationId":"forged",`},
		{"legacy operation ID overwrite", v1, `"action":"restart",`, `"action":"restart","operationId":"forged","OperationId":"",`},
		{"legacy presentation byte budget", v1, `"Legacy descriptor"`, `"` + strings.Repeat("x", resourcev2.MaxActivityPresentationBytes) + `"`},
		{"legacy envelope depth budget", v1, `"Legacy descriptor"`, strings.Repeat("[", resourcev2.MaxValueDepth) + `0` + strings.Repeat("]", resourcev2.MaxValueDepth)},
		{"version alias", v2, `"version":2`, `"version":2,"Version":1`},
		{"legacy pin alias", v1, `"action":{"id":"restart"`, `"Action":{"id":"restart"`},
		{"current pin alias", v2, `"action":{"id":"remove"`, `"Action":{"id":"remove"`},
		{"current pin overwrite", v2, `"action":{"id":"remove"`, `"action":null,"Action":{"id":"remove"`},
		{"duplicate pin", v2, `"action":{"id":"remove"`, `"action":null,"action":{"id":"remove"`},
		{"legacy controls alias", v1, `"actions":[`, `"Actions":[`},
		{"current controls alias", v2, `"actions":[`, `"Actions":[`},
		{"legacy controls overwrite", v1, `"actions":[`, `"actions":[],"Actions":[`},
		{"current controls overwrite", v2, `"actions":[`, `"actions":[],"Actions":[`},
		{"duplicate controls", v2, `"actions":[`, `"actions":[],"actions":[`},
		{"legacy control kind alias", v1, `"kind":"resource-action"`, `"Kind":"resource-action"`},
		{"legacy intent alias", v1, `"intent":{`, `"Intent":{`},
		{"legacy navigation target alias", v1, `"targetId":"item"`, `"TargetId":"item"`},
		{"current intent overwrite", v2, `"intent":{`, `"intent":null,"Intent":{`},
		{"current request overwrite", v2, `"request":{`, `"request":{"action":"review","input":{"kind":"null"}},"Request":{`},
		{"current request field alias", v2, `"action":"review"`, `"Action":"review"`},
		{"missing pin effect", v2, `"effect":"destructive",`, ``},
		{"null pin effect", v2, `"effect":"destructive"`, `"effect":null`},
		{"invalid pin effect", v2, `"effect":"destructive"`, `"effect":"unknown"`},
		{"legacy pin flag", v2, `"effect":"destructive",`, `"effect":"destructive","dangerous":false,`},
		{"pin effect alias", v2, `"effect":"destructive",`, `"effect":"destructive","Effect":"read",`},
		{"duplicate pin effect", v2, `"effect":"destructive",`, `"effect":"destructive","effect":"read",`},
		{"open-ui supported cancellation", openUI, `"cancellation":"unsupported"`, `"cancellation":"available"`},
		{"open-ui stop", openUI, `"cancellation":"unsupported"`, `"cancellation":"requested","cancelEffect":"stop"`},
		{"open-ui detach", openUI, `"cancellation":"unsupported"`, `"cancellation":"acknowledged","cancelEffect":"detach"`},
		{"missing descriptor effect", v2, `,"effect":"write"`, ``},
		{"legacy descriptor flag", v2, `"effect":"write",`, `"effect":"write","dangerous":false,`},
		{"unknown nested schema assertion", v2, `"type":"integer","minimum"`, `"type":"integer","default":1,"minimum"`},
		{"implicit schema root", v2, `"type":"object","description":"Exact counts"`, `"description":"Exact counts"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, root := testService(t)
			data := strings.Replace(tc.fixture, tc.old, tc.replacement, 1)
			if data == tc.fixture {
				t.Fatal("fixture mutation did not apply")
			}
			s := openActivityFixture(t, root, data)
			failure := s.LoadFailure()
			if failure == nil || len(s.Snapshot().Records) != 0 {
				t.Fatal("untrusted activity history replayed")
			}
			kept, err := root.ReadFile(failure.Quarantine)
			if err != nil || string(kept) != data {
				t.Fatalf("quarantine did not preserve the original fixture: %v", err)
			}
		})
	}
}

func TestSavedActivityControlCount(t *testing.T) {
	for _, version := range []uint32{legacyActivityDiskVersion, activityDiskVersion} {
		for _, count := range []int{8, 9} {
			t.Run(fmt.Sprintf("v%d/%d", version, count), func(t *testing.T) {
				assertSavedActivityControlCount(t, version, count)
			})
		}
	}
}

func assertSavedActivityControlCount(t *testing.T, version uint32, count int) {
	t.Helper()
	_, root := testService(t)
	state := persistedValidationFixture()
	state.Version = version
	presentation := actionIntentPresentation(resourcev2.Value{Kind: "null"})
	control := presentation.Actions[0]
	for i := 1; i < count; i++ {
		control.ID = fmt.Sprintf("review-%d", i)
		presentation.Actions = append(presentation.Actions, control)
	}
	id := strings.Repeat("a", 32)
	entry := state.Records[id]
	entry.Record.Presentation = presentation
	state.Records[id] = entry
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	s := openActivityFixture(t, root, string(data))
	if count == 9 {
		if failure := s.LoadFailure(); failure == nil || !errors.Is(failure.Cause, errSavedActivityControlLimit) {
			t.Fatalf("expected the disk control count limit, got %+v", failure)
		}
		return
	}
	if failure := s.LoadFailure(); failure != nil {
		t.Fatal(failure.Cause)
	}
	got := actionBaselineRecord(t, s.Snapshot(), id)
	want := count
	if version == legacyActivityDiskVersion {
		want = 0
	}
	if len(got.Presentation.Actions) != want {
		t.Fatalf("saved %d controls, want %d", len(got.Presentation.Actions), want)
	}
}

func TestSavedActivityControlLimitDoesNotReadNinthPayload(t *testing.T) {
	// The ninth string starts, but attempting to decode its body would hit EOF.
	decoder := json.NewDecoder(strings.NewReader(`[` + strings.Repeat(`{},`, 8) + `"`))
	if _, err := decodeSavedActivityControls(decoder); !errors.Is(err, errSavedActivityControlLimit) {
		t.Fatalf("expected control count error before decoding the ninth payload, got %v", err)
	}
}
