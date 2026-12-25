package actions

import (
	"context"
	"slices"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// applyWrite is what an apply sends: a field patch for a plugin that takes one and an edit a patch can carry, and otherwise the whole edited object.
type applyWrite struct {
	sent resourcev2.MutationRequest
	// edit is the whole edited object, which a patch does not carry.
	edit resourcev2.Value
	// previews says that the plugin answers a dry run of sent.
	previews bool
}

// applyWriteOf builds the write from the edited object and the stored one the person read. An edit that no patch carries (nothing differs, a member of the
// object itself has no patch path, or the patch is over its bounds) goes as the whole object, and the question says that the object is replaced.
func applyWriteOf(plan ApplyPlan, request resourcev2.MutationRequest) applyWrite {
	if plan.Patches {
		if patch := buildPatch(plan.Stored, request.Input); len(patch) > 0 {
			sent := request
			sent.Input, sent.Patch = noValue(), patch
			if resourcev2.ValidateMutationRequest(sent) == nil {
				return applyWrite{sent: sent, edit: request.Input, previews: plan.PreviewsPatches}
			}
		}
	}
	return applyWrite{sent: request, edit: request.Input, previews: plan.Previews}
}

// diff is the host's own list of what the write changes in the stored object: of a patch, its changes and no other.
func (w applyWrite) diff(plan ApplyPlan) applyDiff {
	if w.sent.Patch != nil {
		scope, sensitive := plan.scope(plan.Stored, w.edit)
		return diffPatch(w.sent.Patch, scope, sensitive)
	}
	return plan.diff(plan.Stored, w.sent.Input)
}

// buildPatch is the field changes that turn stored into draft, each with what the stored object holds at its place: the value, or that there is none. A
// change under a member that no patch path can name moves up to the map that holds it, and a list is set whole. It is nil when the two are not both
// objects, or when the change is to a member of the object itself that has no patch path.
func buildPatch(stored, draft resourcev2.Value) []resourcev2.FieldChange {
	if stored.Kind != mcpMapKind || draft.Kind != mcpMapKind {
		return nil
	}
	patch, ok := patchMembers(nil, nil, stored.Map, draft.Map)
	if !ok {
		return nil
	}
	return patch
}

// patchMembers appends the changes of the maps at one path. It answers false, with patch as it was given, when a member that differs has no patch path:
// the maps' own place is then set whole. It stops past the bound of a patch, which the request's validation then refuses.
func patchMembers(patch []resourcev2.FieldChange, at resourcev2.FieldPath, before, after map[string]resourcev2.Value) ([]resourcev2.FieldChange, bool) {
	start := len(patch)
	for _, key := range memberKeys(before, after) {
		if len(patch) > resourcev2.MaxPatchChanges {
			break
		}
		b, stored := before[key]
		a, kept := after[key]
		if stored && kept && sameValue(b, a) {
			continue
		}
		path := append(slices.Clip(at), key)
		if resourcev2.ValidatePatchPath(path) != nil {
			return patch[:start], false
		}
		if stored && kept && b.Kind == mcpMapKind && a.Kind == mcpMapKind {
			if next, ok := patchMembers(patch, path, b.Map, a.Map); ok {
				patch = next
				continue
			}
		}
		change := resourcev2.FieldChange{Path: path, Value: nil, Remove: !kept, Expected: nil, ExpectAbsent: !stored}
		if kept {
			change.Value = &a
		}
		if stored {
			change.Expected = &b
		}
		patch = append(patch, change)
	}
	return patch, true
}

// patchPlace is one place of a patch as the change list names it: the pointer, which ends at the first hidden field, and what the host may show there.
type patchPlace struct {
	path   string
	scope  ApplyScope
	hidden bool
	// beneath says that the change is inside the hidden field the pointer ends at: the names under it are no more shown than its values.
	beneath bool
}

// place is a path of a patch as the change list names it, or false when it cannot be shown as it is.
func (d *applyDiff) place(scope ApplyScope, path resourcev2.FieldPath) (patchPlace, bool) {
	at := patchPlace{path: "", scope: scope, hidden: false, beneath: false}
	for i, segment := range path {
		child, ok := childPointer(at.path, segment)
		if !ok {
			return at, false
		}
		at.path = child
		d.declare(child, at.scope, segment)
		at.scope = d.memberScope(at.scope, segment)
		if at.scope != nil && at.scope.Hidden() {
			at.hidden, at.beneath = true, i < len(path)-1
			break
		}
	}
	return at, true
}

// change lists one change of a patch at its place.
func (d *applyDiff) change(at patchPlace, change resourcev2.FieldChange) {
	row := sdkaction.Change{Path: at.path, Op: sdkaction.ChangeReplace, Before: "", After: ""}
	if at.hidden {
		d.secretAt(at.path)
	}
	switch {
	case at.beneath:
		d.add(row)
	case change.ExpectAbsent:
		row.Op = sdkaction.ChangeAdd
		if at.hidden {
			d.add(row)
			return
		}
		row.After = d.shown(at.scope, *change.Value)
		d.list(row, at.scope, noValue(), *change.Value)
	case change.Remove:
		row.Op = sdkaction.ChangeRemove
		if at.hidden {
			d.add(row)
			return
		}
		row.Before = d.shown(at.scope, *change.Expected)
		d.list(row, at.scope, *change.Expected, noValue())
	case at.hidden:
		d.add(row)
	default:
		d.replace(at.path, at.scope, *change.Expected, *change.Value)
	}
}

// diffPatch lists the changes of a patch at their own places, in the patch's order. The changes beneath one hidden field are one row.
func diffPatch(patch []resourcev2.FieldChange, scope ApplyScope, sensitive bool) applyDiff {
	var diff applyDiff
	diff.sensitive = sensitive
	diff.patch(patch, scope)
	return diff
}

func (d *applyDiff) patch(patch []resourcev2.FieldChange, scope ApplyScope) {
	listed := map[string]bool{}
	for _, change := range patch {
		if d.full() {
			d.omitted++
			continue
		}
		at, ok := d.place(scope, change.Path)
		if !ok {
			d.unshown++
			continue
		}
		if at.beneath {
			// A patch is in path order, so the changes beneath one field follow one another.
			if listed[at.path] {
				d.merged++
				continue
			}
			listed[at.path] = true
		}
		d.change(at, change)
	}
}

// dryRunApply asks the plugin, once, what the write would store, and answers that object with what the server owns set aside. It writes nothing.
func dryRunApply(ctx context.Context, plan ApplyPlan, sent resourcev2.MutationRequest, draft resourcev2.Value) (resourcev2.Value, error) {
	ctx, cancel := context.WithTimeout(ctx, actionPreviewDeadline)
	defer cancel()
	sent.DryRun = true
	record, err := plan.DryRun(ctx, sent)
	if err != nil {
		return noValue(), err
	}
	return maskOwned(draft, record.Body, plan.ReadOnly), nil
}
