package activity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	maxActivityFileBytes = 16 << 20
	maxActivityJSONNodes = min(resourcev2.MaxValueNodes, resourcev2.MaxWireFields+1)
	// Retain bounded history plus active tasks and unresolved alerts.
	maxPersistedActivities = 2500
	// Finishing can add a timestamp and an observation-loss reason. Leave room
	// for those fields and growth of state, revision and update time literals.
	taskTerminalBytes = 128
	taskTerminalNodes = 2
	// Firing alerts may change state, revision and update time on recovery.
	alertRecoveryBytes  = 32
	revisionGrowthBytes = 19 // One digit to a uint64's twenty digits.
)

// activityJSONShape counts a compact, already marshalled JSON value, not
// arbitrary input. A container with n children contributes n-1 commas
// and, if nonempty, one more child. Quoted text contributes neither.
func activityJSONShape(data []byte) (int, int) {
	nodes, depth := 1, 0
	level := 0
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '"':
			for i++; data[i] != '"'; i++ {
				if data[i] == '\\' {
					i++
				}
			}
		case '{', '[':
			level++
			if next := data[i+1]; next != '}' && next != ']' {
				nodes++
				depth = max(depth, level)
			}
		case '}', ']':
			level--
		case ',':
			nodes++
		}
	}
	return nodes, depth
}

// validatePersistedState checks untrusted disk data before recovery mutates it.
func validatePersistedState(state diskState) error {
	if state.Version != activityDiskVersion {
		return fmt.Errorf("unsupported activity schema version %d", state.Version)
	}
	if state.Records == nil {
		return fmt.Errorf("activity records must be an object")
	}
	if state.Revision == math.MaxUint64 {
		return fmt.Errorf("snapshot revision exhausted")
	}
	if len(state.Records) > maxPersistedActivities {
		return fmt.Errorf("persisted activity count exceeds %d", maxPersistedActivities)
	}
	revisions := make(map[uint64]struct{}, len(state.Records))
	tasks := make(map[string]int)
	alerts := make(map[string]int)
	nonterminal := 0
	for id, stored := range state.Records {
		if err := validatePersistedRecord(id, stored, state.Revision); err != nil {
			return fmt.Errorf("activity %q: %w", id, err)
		}
		r := stored.Record
		if _, duplicate := revisions[r.Revision]; duplicate {
			return fmt.Errorf("activity %q: duplicate record revision %d", id, r.Revision)
		}
		revisions[r.Revision] = struct{}{}
		owner := producer(stored.Owner)
		if active(r) {
			tasks[owner]++
			nonterminal++
			if tasks[owner] > maxActiveTasksPerProducer {
				return fmt.Errorf("producer %q exceeds active task limit", owner)
			}
		}
		if r.Alert != nil && r.Alert.State != stateResolved {
			alerts[owner]++
			nonterminal++
			if alerts[owner] > maxUnresolvedAlertsPerProducer {
				return fmt.Errorf("producer %q exceeds unresolved alert limit", owner)
			}
		}
		if nonterminal > maxNonterminalActivities {
			return fmt.Errorf("persisted activities exceed nonterminal limit")
		}
	}
	// Recovery may advance every retained record's revision.
	if uint64(len(state.Records)) > math.MaxUint64-state.Revision {
		return fmt.Errorf("snapshot revision lacks recovery headroom")
	}
	return validateNativeActionLinks(state.Records)
}

func validatePersistedRecord(id string, stored storedRecord, revision uint64) error {
	r := &stored.Record
	if !persistedActivityID(id) || r.ID != id {
		return errors.New("invalid record ID or map key mismatch")
	}
	if r.ParentID != "" && (!persistedActivityID(r.ParentID) || r.ParentID == id) {
		return errors.New("invalid parent ID")
	}
	if r.Revision == 0 || r.Revision > revision {
		return errors.New("record revision must be positive and not exceed snapshot")
	}
	if err := validatePersistedSource(stored.Owner, &r.Source); err != nil {
		return err
	}
	if err := validateStoredActor(&stored); err != nil {
		return err
	}
	if r.Severity == "" {
		return errors.New("missing canonical severity")
	}
	if err := validateSpec(sdk.Spec{Source: &r.Source, Severity: r.Severity, ParentID: r.ParentID, Presentation: r.Presentation}, stored.Owner); err != nil {
		return fmt.Errorf("invalid specification: %w", err)
	}
	if err := validatePersistedKind(stored.Owner, r); err != nil {
		return err
	}
	return validateStoredNativeAction(stored)
}

func validateStoredActor(v *storedRecord) error {
	actor := v.Actor
	if v.PreImage != nil && v.Origin == nil {
		return errors.New("activity pre-image requires a run origin")
	}
	if v.Origin != nil {
		if actor == nil || v.NativeAction.isBatch() {
			return errors.New("activity origin requires an attributed individual run")
		}
		if err := v.Origin.Validate(); err != nil {
			return fmt.Errorf("invalid activity origin: %w", err)
		}
	}
	if actor == nil {
		return nil
	}
	if !strings.HasPrefix(v.Owner, "native:") || v.Record.Kind != kindTask {
		return errors.New("activity actor requires a host-owned task")
	}
	switch actor.Kind {
	case actorAgent:
		return validateAgentActor(actor.SessionID, &v.Record)
	case actorAutomation:
		if !validAutomationGrant(actor.SessionID) {
			return errors.New("invalid automation activity grant")
		}
		return nil
	case actorYou:
		if actor.SessionID != "" {
			return errors.New("human activity actor must not include a session")
		}
		return nil
	default:
		return errors.New("invalid activity actor kind")
	}
}

func validAutomationGrant(id string) bool {
	if len(id) < actorLabelBytes || !utf8.ValidString(id) || strings.IndexFunc(id, unicode.IsControl) >= 0 {
		return false
	}
	// Only the journal label must be letters, digits, hyphens or underscores.
	// The grant ID itself is opaque, not a producer owner.
	label := id[:actorLabelBytes]
	return persistedOwnerToken(label) && !strings.ContainsRune(label, '.')
}

func validateAgentActor(sessionID string, record *sdk.Record) error {
	id, err := uuid.Parse(sessionID)
	if err != nil || id.Version() != 4 || id.Variant() != uuid.RFC4122 || id.String() != sessionID {
		return errors.New("invalid agent activity session")
	}
	if record.Presentation.Message != "" || record.Source.Resource != nil ||
		record.Data != nil || len(record.Presentation.Actions) != 0 {
		return errors.New("invalid agent activity projection")
	}
	return nil
}

func validatePersistedSource(owner string, source *sdk.Source) error {
	pluginID, err := persistedOwnerPlugin(owner)
	if err != nil {
		return err
	}
	switch {
	case uiOwned(owner) && (source.PluginID != "" || source.Resource != nil):
		return errors.New("frontend record claims plugin provenance")
	case strings.HasPrefix(owner, "plugin:") && source.PluginID != pluginID:
		return errors.New("plugin source provenance mismatch")
	case source.PluginID != "" && source.PluginID != pluginID:
		return errors.New("native source provenance mismatch")
	}
	if source.Resource == nil {
		return nil
	}
	if source.Resource.PluginID != pluginID || source.PluginID != pluginID {
		return errors.New("resource source provenance mismatch")
	}
	if source.ConnectionID != source.Resource.Route.Connection {
		return errors.New("resource source connection mismatch")
	}
	return nil
}

func validatePersistedKind(owner string, r *sdk.Record) error {
	created, err := persistedTimestamp("createdAt", r.CreatedAt, true)
	if err != nil {
		return err
	}
	updated, err := persistedTimestamp("updatedAt", r.UpdatedAt, true)
	if err != nil {
		return err
	}
	if updated.Before(created) {
		return errors.New("updatedAt precedes createdAt")
	}
	if _, err = persistedTimestamp("observedAt", r.ObservedAt, r.Kind == kindAlert); err != nil {
		return err
	}
	if r.Kind != kindTask && (r.FinishedAt != "" || r.Action != nil || r.Data != nil) {
		return errors.New("task metadata requires a task record")
	}
	switch r.Kind {
	case kindMessage:
		if r.Task != nil || r.Alert != nil {
			return errors.New("message contains task or alert state")
		}
		return nil
	case kindTask:
		return validatePersistedTask(owner, r, created, updated)
	case kindAlert:
		return validatePersistedAlert(r)
	default:
		return errors.New("invalid activity kind")
	}
}

func validatePersistedTask(owner string, r *sdk.Record, created, updated time.Time) error {
	task := r.Task
	if task == nil || r.Alert != nil {
		return errors.New("task requires exclusive task state")
	}
	if !active(*r) && !validTaskOutcome(owner, task.State) {
		return errors.New("invalid task state")
	}
	switch task.Cancellation {
	case cancellationUnsupported, cancellationAvailable, cancellationRequested, cancellationAcknowledged:
	default:
		return errors.New("invalid cancellation state")
	}
	// Older records omit CancelEffect, even if cancellation was requested.
	switch task.CancelEffect {
	case "":
	case cancelEffectStop, cancelEffectDetach:
		if task.Cancellation == cancellationUnsupported {
			return errors.New("cancel effect requires supported cancellation")
		}
	default:
		return errors.New("invalid cancel effect")
	}
	if err := validatePersistedFinishedAt(r, created, updated); err != nil {
		return err
	}
	if err := validatePersistedActionData(owner, *r); err != nil {
		return err
	}
	if task.UnknownReason == "" {
		return nil
	}
	if task.State != stateUnknown {
		return errors.New("unknown reason requires unknown task state")
	}
	switch task.UnknownReason {
	case observationLost, "host-restarted", "producer-lost", "host-stopped":
		return nil
	default:
		return errors.New("invalid task unknown reason")
	}
}

// Denial is a host admission outcome, not a producer report.
func validTaskOutcome(owner, state string) bool {
	switch state {
	case stateSucceeded, stateFailed, stateCancelled, stateUnknown:
		return true
	case stateDenied:
		return strings.HasPrefix(owner, "native:")
	default:
		return false
	}
}

func validatePersistedFinishedAt(r *sdk.Record, created, updated time.Time) error {
	// Older terminal records have no finish timestamp. UpdatedAt may be a
	// later presentation edit; it cannot recover when the task ended.
	if r.FinishedAt == "" {
		if r.Task.State == stateDenied {
			return errors.New("denied task requires finishedAt")
		}
		return nil
	}
	finished, err := persistedTimestamp("finishedAt", r.FinishedAt, true)
	if err != nil {
		return err
	}
	if active(*r) || finished.Before(created) || finished.After(updated) {
		return errors.New("finishedAt must be within a terminal task's lifetime")
	}
	return nil
}

func validatePersistedAlert(r *sdk.Record) error {
	alert := r.Alert
	if alert == nil || r.Task != nil {
		return errors.New("alert requires exclusive alert state")
	}
	switch alert.State {
	case stateFiring, stateResolved, stateUnknown:
	default:
		return errors.New("invalid alert state")
	}
	if alert.Key == "" || len(alert.Key) > maxAlertKeyBytes || alert.Occurrences == 0 {
		return errors.New("invalid alert identity or occurrences")
	}
	if _, err := persistedTimestamp("acknowledgedAt", alert.AcknowledgedAt, false); err != nil {
		return err
	}
	_, err := persistedTimestamp("snoozedUntil", alert.SnoozedUntil, false)
	return err
}

func validatePersistedActionData(owner string, r sdk.Record) error {
	if r.Action == nil && r.Data == nil {
		return nil
	}
	if !strings.HasPrefix(owner, "native:") {
		return errors.New("action metadata and typed data require a host-owned task")
	}
	if pin := r.Action; pin != nil {
		if err := validateActionPinIdentity(pin); err != nil {
			return err
		}
		switch pin.Effect {
		case sdkaction.EffectRead, sdkaction.EffectWrite, sdkaction.EffectDestructive:
		case sdkaction.EffectOpenUI:
			if pin.Streaming {
				return errors.New("open-ui action pin cannot stream")
			}
			if r.Task.Cancellation != cancellationUnsupported || r.Task.CancelEffect != "" {
				return errors.New("open-ui action pin cannot support cancellation")
			}
		default:
			return errors.New("invalid or missing action pin effect")
		}
	}
	if r.Data != nil {
		encoded, err := json.Marshal(r.Data)
		if err != nil {
			return fmt.Errorf("invalid typed task data: %w", err)
		}
		if len(encoded) > sdk.MaxRecordDataBytes {
			return errors.New("typed task data exceeds byte limit")
		}
	}
	return nil
}

func validateActionPinIdentity(pin *sdk.ActionPin) error {
	if !persistedLowerHex(pin.Digest, hex.EncodedLen(sha256.Size)) {
		return errors.New("invalid action pin digest")
	}
	if pin.ID == "" || !utf8.ValidString(pin.ID) || !utf8.ValidString(pin.Label) {
		return errors.New("invalid action pin text")
	}
	switch sdkaction.Scope(pin.Scope) {
	case sdkaction.ScopeInstance, sdkaction.ScopeType, sdkaction.ScopeConnection, sdkaction.ScopePlugin:
		return nil
	default:
		return errors.New("invalid action pin scope")
	}
}

func persistedActivityID(id string) bool {
	return persistedLowerHex(id, hex.EncodedLen(recordIDBytes))
}

func persistedLowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func persistedOwnerPlugin(owner string) (string, error) {
	parts := strings.Split(owner, ":")
	if owner == "ui" || len(parts) == 2 && parts[0] == "ui" && persistedActivityID(parts[1]) {
		return "", nil
	}
	if len(parts) == 2 && parts[0] == "native" && persistedOwnerToken(parts[1]) {
		return parts[1], nil
	}
	if len(parts) == 3 && parts[0] == "plugin" && persistedOwnerToken(parts[1]) && persistedOwnerToken(parts[2]) {
		return parts[1], nil
	}
	return "", fmt.Errorf("invalid producer owner")
}

func persistedOwnerToken(token string) bool {
	if token == "" || len(token) > 256 {
		return false
	}
	for _, c := range token {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

func persistedTimestamp(field, value string, required bool) (time.Time, error) {
	if value == "" && !required {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || parsed.IsZero() {
		return time.Time{}, fmt.Errorf("invalid %s timestamp", field)
	}
	return parsed, nil
}
