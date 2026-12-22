package actions

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// applyWrite is what an apply sends: a field patch for a plugin that takes one and an edit a patch can carry, and otherwise the whole edited object.
type applyWrite struct {
	sent resourcev2.MutationRequest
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
				return applyWrite{sent: sent, previews: plan.PreviewsPatches}
			}
		}
	}
	return applyWrite{sent: request, previews: plan.Previews}
}

// diff is the host's own list of what the write changes in the stored object: of a patch, its changes and no other.
func (w applyWrite) diff(plan ApplyPlan) applyDiff {
	if w.sent.Patch != nil {
		return diffPatch(w.sent.Patch, plan.Privacy)
	}
	return diffApply(plan.Stored, w.sent.Input, plan.Privacy)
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

// patchPlace is one place of a patch: its pointer and what the host may show there.
type patchPlace struct {
	path   string
	scope  ApplyScope
	hidden bool
}

// place is a path of a patch as the change list names it, or false when it cannot be shown as it is.
func (d *applyDiff) place(scope ApplyScope, path resourcev2.FieldPath) (patchPlace, bool) {
	at := patchPlace{path: "", scope: scope, hidden: false}
	for _, segment := range path {
		child, ok := childPointer(at.path, segment)
		if !ok {
			return at, false
		}
		at.path = child
		if !at.hidden {
			at.scope = d.memberScope(at.scope, segment)
			at.hidden = at.scope != nil && at.scope.Hidden()
		}
	}
	return at, true
}

// change lists one change of a patch at its place.
func (d *applyDiff) change(at patchPlace, change resourcev2.FieldChange) {
	row := sdkaction.Change{Path: at.path, Op: sdkaction.ChangeReplace, Before: "", After: ""}
	switch {
	case change.ExpectAbsent:
		row.Op = sdkaction.ChangeAdd
		if !at.hidden {
			row.After = d.shown(at.scope, *change.Value)
		}
	case change.Remove:
		row.Op = sdkaction.ChangeRemove
		if !at.hidden {
			row.Before = d.shown(at.scope, *change.Expected)
		}
	case !at.hidden:
		d.replace(at.path, at.scope, *change.Expected, *change.Value)
		return
	}
	d.add(row)
}

// unread says that the row just listed replaces a map or a list and shows neither side, so what differs inside it is to be listed too.
func (d *applyDiff) unread(at patchPlace, change resourcev2.FieldChange) bool {
	if at.hidden || change.Remove || change.ExpectAbsent {
		return false
	}
	row, before, after := d.changes[len(d.changes)-1], change.Expected.Kind, change.Value.Kind
	return row.Before == "" && row.After == "" && before == after && (before == mcpMapKind || before == applyListKind)
}

// diffPatch lists the changes of a patch at their own places. A wider change (a list, or a map set whole) too large to show its values is followed, after
// every change that is sent, by what differs inside it.
func diffPatch(patch []resourcev2.FieldChange, scope ApplyScope) applyDiff {
	var diff applyDiff
	var inside []func()
	for _, change := range patch {
		if diff.full() {
			diff.omitted++
			continue
		}
		at, ok := diff.place(scope, change.Path)
		if !ok {
			diff.unshown++
			continue
		}
		diff.change(at, change)
		if diff.unread(at, change) {
			inside = append(inside, func() { diff.walk(at.path, at.scope, *change.Expected, *change.Value) })
		}
	}
	for _, list := range inside {
		list()
	}
	return diff
}

// dryRunApply asks the plugin, once, what the write would store. It answers that object with what the server owns set aside, and whether it is other
// than the edited object. It writes nothing.
func dryRunApply(plan ApplyPlan, sent resourcev2.MutationRequest, draft resourcev2.Value) (resourcev2.Value, bool, error) {
	ctx, cancel := context.WithTimeout(plan.Context, actionPreviewDeadline)
	defer cancel()
	sent.DryRun = true
	record, err := plan.DryRun(ctx, sent)
	if err != nil {
		return noValue(), false, err
	}
	would := maskOwned(plan.Stored, draft, record.Body, plan.ReadOnly)
	return would, !sameValue(draft, would), nil
}

// maskOwned is the plugin's answer with each place the server owns, and the edit leaves as it was stored, as the stored object has it. A place the person
// edited is never set aside.
func maskOwned(stored, draft, answer resourcev2.Value, owned []resourcev2.FieldPath) resourcev2.Value {
	for _, path := range owned {
		before, had := memberAt(stored, path)
		after, has := memberAt(draft, path)
		if had == has && (!had || sameValue(before, after)) {
			answer = restoreAt(answer, stored, path)
		}
	}
	return answer
}

func memberAt(value resourcev2.Value, path []string) (resourcev2.Value, bool) {
	for _, key := range path {
		member, ok := value.Map[key]
		if !ok {
			return noValue(), false
		}
		value = member
	}
	return value, true
}

// restoreAt is value with the member at path as from has it, or without it. It copies only the maps it changes.
func restoreAt(value, from resourcev2.Value, path []string) resourcev2.Value {
	key := path[0]
	current, has := value.Map[key]
	restored, keep := from.Map[key]
	if len(path) > 1 {
		if !has && !keep || has && current.Kind != mcpMapKind {
			return value
		}
		if !has {
			current.Kind = mcpMapKind
		}
		restored = restoreAt(current, restored, path[1:])
		keep = keep || len(restored.Map) > 0
	}
	if has == keep && (!keep || sameValue(value.Map[key], restored)) {
		return value
	}
	members := make(map[string]resourcev2.Value, len(value.Map)+1)
	maps.Copy(members, value.Map)
	if keep {
		members[key] = restored
	} else {
		delete(members, key)
	}
	value.Map = members
	return value
}

const (
	applyConflictSentence = "The resource changed since it was read."
	// applyConflictBytes bounds the field names one conflict sentence lists; the rest is counted.
	applyConflictBytes = 300
	// applyConflictRunes is the public sentence's bound.
	applyConflictRunes = 512
)

// ApplyConflictSentence is the host's sentence for a conflict that a plugin answers to a field patch. The plugin's field map is untrusted: a map over the
// transport's bound is not read, only the places the host sent are looked up in it, what else it names is counted, and none of its text is shown. A
// field is named by the host's own path; no value is.
func ApplyConflictSentence(patch []resourcev2.FieldChange, fields map[string]string) string {
	if len(patch) == 0 || len(fields) == 0 || len(fields) > resourcev2.MaxConflictFields {
		return applyConflictSentence
	}
	var named []string
	size, matched := 0, 0
	for _, change := range patch {
		if _, ok := fields[change.Path.Pointer()]; !ok {
			continue
		}
		matched++
		if words, ok := fieldWords(change.Path); ok && size+len(words) <= applyConflictBytes {
			named = append(named, words)
			size += len(words)
		}
	}
	sentence := applyConflictSentence
	if len(named) > 0 {
		sentence += " These fields no longer hold what was read: " + strings.Join(named, ", ") + "."
	}
	if unlisted := matched - len(named); unlisted > 0 {
		sentence += " Changed fields that are not named: " + strconv.Itoa(unlisted) + "."
	}
	if unknown := len(fields) - matched; unknown > 0 {
		sentence += " Places the plugin named that this change does not touch: " + strconv.Itoa(unknown) + "."
	}
	if public, ok := apperror.PublicText(sentence, applyConflictRunes); !ok || public != sentence {
		return applyConflictSentence
	}
	return sentence
}

// fieldWords names a path for a sentence, or says that the sentence cannot name it as it is. The segments are spaced apart, so that a deep path does not
// read as one opaque run that a public sentence may not hold.
func fieldWords(path resourcev2.FieldPath) (string, bool) {
	for _, segment := range path {
		if !plainKey(segment) {
			return "", false
		}
	}
	words := strings.Join(path, " > ")
	public, ok := apperror.PublicText(words, applyConflictBytes)
	return words, ok && public == words
}
