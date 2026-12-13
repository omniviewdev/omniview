package activity

import (
	"cmp"
	"errors"
	"math"
	"slices"
	"strings"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func validateStoredNativeAction(v storedRecord) error {
	m := v.NativeAction
	if m == nil {
		return nil
	}
	r := &v.Record
	if !strings.HasPrefix(v.Owner, "native:") || v.Actor == nil || v.Actor.Kind != actorYou || r.Task == nil || r.Data != nil {
		return errors.New("native action metadata requires a host-owned user task without typed data")
	}
	if m.BatchSkipped && (!m.BatchChild || r.Task.State != stateCancelled || r.FinishedAt == "") {
		return errors.New("only an unstarted, cancelled batch child can be marked skipped")
	}
	if m.isBatch() {
		return validateNativeBatchRecord(r, m)
	}
	return validateNativeAttempt(r, m)
}

func validateNativeBatchRecord(r *sdk.Record, m *storedNativeAction) error {
	if m.RetryRootID != "" || m.Attempt != 0 || m.TypeTarget != nil || m.Superseded || r.Action != nil {
		return errors.New("batch activity cannot carry retry metadata")
	}
	if m.BatchChild {
		if m.BatchSize != 0 || r.ParentID == "" || hasGenericCancellation(r.Task) {
			return errors.New("invalid action batch child")
		}
	} else if m.BatchSize < 1 || m.BatchSize > maxActionBatchChildren || r.ParentID != "" {
		return errors.New("invalid action batch parent")
	}
	return nil
}

func validateNativeAttempt(r *sdk.Record, m *storedNativeAction) error {
	if r.ParentID != "" || m.Attempt == 0 || uint64(m.Attempt) > r.Revision || !persistedActivityID(m.RetryRootID) ||
		(m.Attempt == 1) != (m.RetryRootID == r.ID) || r.Action == nil || hasGenericCancellation(r.Task) {
		return errors.New("invalid action retry lineage")
	}
	if m.Superseded && (m.Attempt == math.MaxUint32 || !retryableOutcome(r.Task.State) || r.FinishedAt == "") {
		return errors.New("invalid superseded action attempt")
	}
	if r.Source.PluginID == "" || (r.Action.Effect != sdkaction.EffectWrite && r.Action.Effect != sdkaction.EffectDestructive) {
		return errors.New("action attempt requires an attributed write or destructive action")
	}
	var emptyInput resourcev2.Value
	emptyInput.Kind = "null"
	var reference resourcev2.ResourceReference
	if r.Source.Resource != nil {
		reference = r.Source.Resource.Reference
	}
	request := resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: r.Source.ConnectionID}, Reference: reference,
		TypeTarget: m.TypeTarget, Action: r.Action.ID, Input: emptyInput, ExpectedDescriptor: nil, OperationID: "",
	}
	if request.Scope() != sdkaction.Scope(r.Action.Scope) {
		return errors.New("action pin scope does not match its source")
	}
	return resourcev2.ValidateActionRequest(request)
}

func hasGenericCancellation(task *sdk.Task) bool {
	return task.CancelEffect != "" || task.Cancellation == cancellationRequested || task.Cancellation == cancellationAvailable
}

func sameBatchSource(a, b sdk.Source) bool {
	return a.PluginID == b.PluginID && a.ConnectionID == b.ConnectionID
}

type retryPosition struct {
	root    string
	id      string
	attempt uint32
}

// Retained records may have gaps: time and storage pressure can trim any
// terminal parent or attempt. Check every relationship whose endpoints remain.
func validateNativeActionLinks(records map[string]storedRecord) error {
	var retries []retryPosition
	var children map[string]int
	for id, v := range records {
		m := v.NativeAction
		if m != nil && m.Attempt != 0 {
			retries = append(retries, retryPosition{root: m.RetryRootID, id: id, attempt: m.Attempt})
			continue
		}
		parent, ok := records[v.Record.ParentID]
		if !ok {
			continue
		}
		if m == nil || !m.BatchChild {
			if parent.NativeAction.isBatch() {
				return errors.New("only admitted children may refer to a batch activity")
			}
			continue
		}
		if !isBatchChildOf(v, parent) {
			return errors.New("batch child does not match its parent")
		}
		if children == nil {
			children = make(map[string]int)
		}
		children[v.Record.ParentID]++
		if children[v.Record.ParentID] > parent.NativeAction.BatchSize {
			return errors.New("batch has more children than admitted")
		}
	}
	return validateRetryLinks(records, retries)
}

func isBatchChildOf(child, parent storedRecord) bool {
	return parent.NativeAction != nil && parent.NativeAction.BatchSize != 0 && parent.Owner == child.Owner &&
		parent.Record.CreatedAt == child.Record.CreatedAt && sameBatchSource(parent.Record.Source, child.Record.Source)
}

func validateRetryLinks(records map[string]storedRecord, retries []retryPosition) error {
	slices.SortFunc(retries, func(a, b retryPosition) int {
		if order := strings.Compare(a.root, b.root); order != 0 {
			return order
		}
		return cmp.Compare(a.attempt, b.attempt)
	})
	for i, pos := range retries {
		if i > 0 && retries[i-1].root == pos.root {
			prev := records[retries[i-1].id]
			if prev.NativeAction.Attempt == pos.attempt || !prev.NativeAction.Superseded || !sameRetryIdentity(prev, records[pos.id]) {
				return errors.New("inconsistent action retry lineage")
			}
			continue
		}
		if root, ok := records[pos.root]; ok && (root.NativeAction == nil || root.NativeAction.Attempt != 1) {
			return errors.New("action retry root does not identify a first attempt")
		}
	}
	return nil
}
