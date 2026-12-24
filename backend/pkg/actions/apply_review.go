package actions

import (
	"maps"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What a person approves, and what is refused because it could not all be shown to them.

const (
	// maxApplyChanges is the most changes a question of an apply lists, and the most differences of the server's: a patch's own bound. An apply with more
	// is refused, so that nobody approves what they cannot see.
	maxApplyChanges = resourcev2.MaxPatchChanges

	applyTooMany = "This edit changes more than can be shown for approval. Make a smaller edit."
	applyUnnamed = "This edit changes a field whose path cannot be shown as it is, so it cannot be approved."

	// applyOwnedBytes and applyFieldBytes bound the field names, with their separators, that one sentence lists; the rest is counted. A refusal of an edit
	// is also a preview's blocker, whose bound is the smaller one.
	applyOwnedBytes = 150
	applyFieldBytes = 300
	// applyConflictRunes is the public sentence's bound.
	applyConflictRunes    = 512
	applyConflictSentence = "The resource changed since it was read."
	applyRefusalSentence  = "The plugin refused the edited object."
	applyPolicyReason     = "forbidden by a policy"
)

// applyRefusalReason is what a refused field is said to be. A plugin's field map says one of these reasons word for word; any other value of it reads
// as "refused", so that none of the plugin's text is shown.
func applyRefusalReason(said string) string {
	switch said {
	case "cannot be changed after creation", "required", "not one of the allowed values", "not valid", "too long or too many", "duplicate", applyPolicyReason:
		return said
	}
	return "refused"
}

// applyReview is what a person is told of one write: the changes it makes of what was read, and after a dry run where what the server would store
// differs from the edit (before is what was asked for, after what the server would store).
type applyReview struct {
	sent, server applyDiff
	checked      bool
}

// refusal says why a list that does not show every change cannot be approved, or nothing.
func (d *applyDiff) refusal() string {
	switch {
	case d.unshown > 0:
		return applyUnnamed
	case d.omitted > 0:
		return applyTooMany
	default:
		return ""
	}
}

// message is what the question says of the write beside its lists.
func (r *applyReview) message(write applyWrite) string {
	message := applyReplaces
	if write.sent.Patch != nil {
		message = applyPatches
	}
	if !write.previews {
		message += " " + ApplyNoPreviewWarning
	}
	if len(r.server.changes) > 0 || r.server.unlisted() > 0 {
		message += " " + ApplyStoresOtherWarning
	}
	if r.sent.merged > 0 {
		message += " " + strconv.Itoa(r.sent.merged) + applyMergedSuffix
	}
	return message
}

// applyRows is a list as the question carries it, every row of it: the host built each text to read as it is, so none is cleaned again.
func applyRows(changes []sdkaction.Change) []access.Change {
	if len(changes) == 0 {
		return nil
	}
	rows := make([]access.Change, len(changes))
	for i, change := range changes {
		rows[i] = access.Change{Path: change.Path, Op: string(change.Op), Before: change.Before, After: change.After}
	}
	return rows
}

// ownedRefusal refuses an edit that changes what the type says the server owns, by the path's name, or says nothing. The paths are the plugin's words:
// they are named only as a field's path is anywhere else, and the edit's changes to them are listed like any other.
func ownedRefusal(plan ApplyPlan, draft resourcev2.Value) string {
	var edited []resourcev2.FieldPath
	for _, path := range plan.ReadOnly {
		before, had := memberAt(plan.Stored, path)
		after, has := memberAt(draft, path)
		if had != has || had && !sameValue(before, after) {
			edited = append(edited, path)
		}
	}
	if len(edited) == 0 {
		return ""
	}
	names, unnamed := fieldList(edited, plan.Privacy, applyOwnedBytes, nil)
	switch {
	case len(names) == 0:
		return "The edit changes a field the server owns. Put it back as it was read."
	case len(names) == 1 && unnamed == 0:
		return "The edit changes a field the server owns: " + names[0] + ". Put it back as it was read."
	}
	list := strings.Join(names, ", ")
	if unnamed > 0 {
		list += " and " + strconv.Itoa(unnamed) + " more"
	}
	return "The edit changes fields the server owns: " + list + ". Put them back as they were read."
}

// ApplyConflictSentence is the host's sentence for a conflict that a plugin answers to a field patch. The plugin's field map is untrusted: a map over the
// transport's bound is not read, only the places the host sent are looked up in it, what else it names is counted, and none of its text is shown. A
// field is named by the host's own path, which ends at the first hidden field; no value is named.
func ApplyConflictSentence(patch []resourcev2.FieldChange, fields map[string]string, scope ApplyScope) string {
	if len(patch) == 0 || len(fields) == 0 || len(fields) > resourcev2.MaxConflictFields {
		return applyConflictSentence
	}
	var held []resourcev2.FieldPath
	for _, change := range patch {
		if _, ok := fields[change.Path.Pointer()]; ok {
			held = append(held, change.Path)
		}
	}
	names, unnamed := fieldList(held, scope, applyFieldBytes, nil)
	sentence := applyConflictSentence
	if len(names) > 0 {
		sentence += " These fields no longer hold what was read: " + strings.Join(names, ", ") + "."
	}
	if unnamed > 0 {
		sentence += " Changed fields that are not named: " + strconv.Itoa(unnamed) + "."
	}
	if unknown := len(fields) - len(held); unknown > 0 {
		sentence += " Places the plugin named that this change does not touch: " + strconv.Itoa(unknown) + "."
	}
	if public, ok := apperror.PublicText(sentence, applyConflictRunes); !ok || public != sentence {
		return applyConflictSentence
	}
	return sentence
}

// ApplyRefusalSentence is the host's sentence for a write that a plugin refuses as not valid. The plugin's field map is untrusted, as a conflict's is:
// only the places of the host's own edit are looked up in it, and each value only says which of the host's reasons to give. A field is named by the
// host's own path, which ends at the first hidden field; no value is named. The edit of a patch is its changes; the edit of a write of the whole object
// is what the host finds between the stored object and the one sent. A refusal by a policy alone names no field: the policy refused the change.
func ApplyRefusalSentence(stored resourcev2.Value, sent resourcev2.MutationRequest, fields map[string]string, scope ApplyScope) string {
	if len(fields) == 0 || len(fields) > resourcev2.MaxConflictFields {
		return applyRefusalSentence
	}
	patch := sent.Patch
	if patch == nil {
		patch = buildPatch(stored, sent.Input)
	}
	var held []resourcev2.FieldPath
	policy := true
	for _, change := range patch {
		if reason, ok := fields[change.Path.Pointer()]; ok {
			held = append(held, change.Path)
			policy = policy && reason == applyPolicyReason
		}
	}
	if len(held) == 0 {
		return applyRefusalSentence
	}
	if policy {
		return applyRefusalSentence + " A policy forbids this change."
	}
	names, unnamed := fieldList(held, scope, applyFieldBytes, func(path resourcev2.FieldPath) string {
		return " (" + applyRefusalReason(fields[path.Pointer()]) + ")"
	})
	sentence := applyRefusalSentence
	if len(names) > 0 {
		sentence += " Refused fields: " + strings.Join(names, ", ") + "."
	}
	if unnamed > 0 {
		sentence += " Refused fields that are not named: " + strconv.Itoa(unnamed) + "."
	}
	if public, ok := apperror.PublicText(sentence, applyConflictRunes); !ok || public != sentence {
		return applyRefusalSentence
	}
	return sentence
}

// fieldList names paths for a sentence, each once, up to the byte bound, and counts those it cannot name. note, where there is one, is what the
// sentence says after a path's name; of the paths that read the same, the first one's is said.
func fieldList(paths []resourcev2.FieldPath, scope ApplyScope, limit int, note func(resourcev2.FieldPath) string) ([]string, int) {
	var names []string
	seen := map[string]bool{}
	size, unnamed := 0, 0
	for _, path := range paths {
		words, ok := fieldWords(shownPrefix(scope, path))
		name := words
		if note != nil {
			name += note(path)
		}
		switch {
		case ok && seen[words]:
		case ok && size+len(name)+len(", ") <= limit:
			seen[words] = true
			names = append(names, name)
			size += len(name) + len(", ")
		default:
			unnamed++
		}
	}
	return names, unnamed
}

// shownPrefix is a path up to the first hidden field on it, the names beneath which are not shown.
func shownPrefix(scope ApplyScope, path resourcev2.FieldPath) resourcev2.FieldPath {
	for i, segment := range path {
		if scope == nil {
			break
		}
		if scope = scope.Member(segment); scope.Hidden() {
			return path[:i+1]
		}
	}
	return path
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
	public, ok := apperror.PublicText(words, applyFieldBytes)
	return words, ok && public == words
}

// maskOwned is the plugin's answer with each place the server owns as the edit has it, which is as it was stored: an edit that changes one is refused
// before any dry run. A place the edit lacks is dropped from the answer. No map around a place is made or removed.
func maskOwned(draft, answer resourcev2.Value, owned []resourcev2.FieldPath) resourcev2.Value {
	for _, path := range owned {
		value, has := memberAt(draft, path)
		answer = setOwned(answer, path, value, has)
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

// setOwned is answer with the member at path set to value, or without it where has is false. It copies only the maps it changes.
func setOwned(answer resourcev2.Value, path []string, value resourcev2.Value, has bool) resourcev2.Value {
	if answer.Kind != mcpMapKind {
		return answer
	}
	key := path[0]
	current, present := answer.Map[key]
	next, keep := value, has
	if len(path) > 1 {
		if !present {
			return answer
		}
		next, keep = setOwned(current, path[1:], value, has), true
	}
	if present == keep && (!keep || sameValue(current, next)) {
		return answer
	}
	members := make(map[string]resourcev2.Value, len(answer.Map)+1)
	maps.Copy(members, answer.Map)
	if keep {
		members[key] = next
	} else {
		delete(members, key)
	}
	answer.Map = members
	return answer
}
