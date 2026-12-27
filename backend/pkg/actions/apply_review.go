package actions

import (
	"maps"
	"regexp"
	"slices"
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
	applyConflictSentence = apperror.ChangeConflicts
	applyRefusalSentence  = apperror.ChangeNotValid
	applyPolicyReason     = "forbidden by a policy"
)

// untoldWords rewords the refusal sentence for a write that may have been made: the same places and reasons, with no word that it was refused ([UntoldChange]).
//
//nolint:gochecknoglobals // Read-only replacer.
var untoldWords = strings.NewReplacer(
	applyRefusalSentence, "The plugin answered that the edit is not valid.",
	apperror.ChangeRefused, "The plugin answered that the edit is not valid.",
	"A policy forbids this change.", "It named a policy that forbids it.",
	"Refused fields that are not named", "Other fields it named",
	"Refused fields", "Fields it named",
	"(refused)", "(not valid)",
	"(a field inside it: refused)", "(a field inside it: not valid)",
)

// applyRefusalReason is what a refused field is said to be. A plugin's field map says one of these reasons word for word; any other value of it reads
// as "refused", so that none of the plugin's text is shown.
func applyRefusalReason(said string) string {
	switch said {
	case "cannot be changed after creation", "cannot be changed while the object is marked immutable", "required", "not one of the allowed values",
		"not valid", "too long or too many", "duplicate", applyPolicyReason:
		return said
	}
	return "refused"
}

// refusedField is a place of the edit a plugin refused, as far as the host names it: rows are where on the path a position in a list stands, and
// inside says that the plugin's place is further in.
type refusedField struct {
	path   resourcev2.FieldPath
	rows   []int
	said   string
	inside bool
}

// refusedFields are the places of the edit that the plugin's map holds: each change the map names, and what it names inside one.
func refusedFields(patch []resourcev2.FieldChange, fields map[string]string, scope ApplyScope) []refusedField {
	keys := slices.Sorted(maps.Keys(fields))
	var held []refusedField
	for _, change := range patch {
		pointer := change.Path.Pointer()
		named := namedPrefix(scope, change.Path)
		cut := len(named) < len(change.Path)
		if said, ok := fields[pointer]; ok {
			held = append(held, refusedField{path: named, rows: nil, said: said, inside: cut})
		}
		for _, key := range keys {
			if rest, under := strings.CutPrefix(key, pointer+"/"); under {
				path, rows, whole := named, []int(nil), false
				if !cut {
					path, rows, whole = innerPath(scope, change, strings.Split(rest, "/"))
				}
				held = append(held, refusedField{path: path, rows: rows, said: fields[key], inside: !whole})
			}
		}
	}
	return held
}

// namedPrefix is a path of the host's edit up to the first key of a value beneath a member that has a secret's name: an edit goes into maps key by key,
// and such a key may be the secret itself, so no sentence names it.
func namedPrefix(scope ApplyScope, path resourcev2.FieldPath) resourcev2.FieldPath {
	for i, segment := range path {
		if scope == nil {
			break
		}
		if scope.Secret() && !scope.Declares(segment) {
			return path[:i]
		}
		scope = scope.Member(segment)
	}
	return path
}

// memberIdentifier is what the name of a member of a type looks like.
var memberIdentifier = regexp.MustCompile(`^[A-Za-z0-9_.$/-]{1,63}$`)

// innerPath is the place that rest names under a change, as far as the host knows its names: a position of a list of the sent value, or a member the
// type's schema declares, which a required member that is not set is. Any other segment is a key of a value, or nothing of the type, and ends the path,
// as the first hidden field does. rows are where on the path the positions stand, and whole says that the path reaches the place.
func innerPath(scope ApplyScope, change resourcev2.FieldChange, rest []string) (resourcev2.FieldPath, []int, bool) {
	path := slices.Clip(change.Path)
	var rows []int
	for _, segment := range path {
		if scope != nil {
			scope = scope.Member(segment)
		}
	}
	value := noValue()
	if change.Value != nil {
		value = *change.Value
	}
	for _, segment := range rest {
		if scope == nil || scope.Hidden() {
			return path, rows, false
		}
		if value.Kind == applyListKind {
			i, err := strconv.Atoi(segment)
			if err != nil || i < 0 || i >= len(value.List) || strconv.Itoa(i) != segment {
				return path, rows, false
			}
			rows = append(rows, len(path))
			value = value.List[i]
		} else {
			segment = strings.ReplaceAll(strings.ReplaceAll(segment, "~1", "/"), "~0", "~")
			// The schema is the plugin's too: a name it declares is shown only where it reads as a member's and not as a sentence.
			if !memberIdentifier.MatchString(segment) || !scope.Declares(segment) {
				return path, rows, false
			}
			value = value.Map[segment]
		}
		path = append(path, segment)
		scope = scope.Member(segment)
	}
	return path, rows, true
}

// spelled is the path a sentence names for a refused field: as far as it may be shown, with each position in a list counted from 1, as a person
// counts the rows of a form.
func (f refusedField) spelled(scope ApplyScope) resourcev2.FieldPath {
	path := slices.Clone(shownPrefix(scope, f.path))
	for _, at := range f.rows {
		if at >= len(path) {
			break
		}
		if i, err := strconv.Atoi(path[at]); err == nil {
			path[at] = "item " + strconv.Itoa(i+1)
		}
	}
	return path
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
	// What the write does, and what else it changes, are lines in the open; why the server was not asked follows an empty line (see [access.Confirmation]).
	open := applyReplaces
	if write.sent.Patch != nil {
		open = applyPatches
	}
	if r.sent.merged > 0 {
		open += "\n" + strconv.Itoa(r.sent.merged) + applyMergedSuffix
	}
	if len(r.server.changes) > 0 || r.server.unlisted() > 0 {
		open += "\n" + applyStoresOther
	}
	if write.previews {
		return open
	}
	return open + "\n\n" + ApplyNoPreviewWarning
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
			held = append(held, namedPrefix(scope, change.Path))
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
// only the places of the host's own edit, and what is inside one, are looked up in it, and each value only says which of the host's reasons to give. A
// field is named by the host's own path, and inside a changed field by positions and names the host knows (see innerPath); the path ends at the first
// hidden field, and no value is named. The edit of a patch is its changes; the edit of a write of the whole object is what the host finds between the
// stored object and the one sent. A refusal by a policy alone names no field: the policy refused the change.
func ApplyRefusalSentence(stored resourcev2.Value, sent resourcev2.MutationRequest, fields map[string]string, scope ApplyScope) string {
	if len(fields) == 0 || len(fields) > resourcev2.MaxConflictFields {
		return apperror.ChangeRefused
	}
	patch := sent.Patch
	if patch == nil {
		patch = buildPatch(stored, sent.Input)
	}
	held := refusedFields(patch, fields, scope)
	if len(held) == 0 {
		return apperror.ChangeRefused
	}
	if !slices.ContainsFunc(held, func(field refusedField) bool { return field.said != applyPolicyReason }) {
		return applyRefusalSentence + " A policy forbids this change."
	}
	paths := make([]resourcev2.FieldPath, len(held))
	for i, field := range held {
		paths[i] = field.spelled(scope)
	}
	// The paths are cut already, and a row's words are not the value's names: no scope walks them again.
	names, unnamed := fieldList(paths, nil, applyFieldBytes, func(i int) string {
		if held[i].inside {
			return " (a field inside it: " + applyRefusalReason(held[i].said) + ")"
		}
		return " (" + applyRefusalReason(held[i].said) + ")"
	})
	sentence := applyRefusalSentence
	if len(names) > 0 {
		sentence += " Refused fields: " + strings.Join(names, ", ") + "."
	}
	if unnamed > 0 {
		sentence += " Refused fields that are not named: " + strconv.Itoa(unnamed) + "."
	}
	if public, ok := apperror.PublicText(sentence, applyConflictRunes); !ok || public != sentence {
		return apperror.ChangeRefused
	}
	return sentence
}

// fieldList names paths for a sentence, each once, up to the byte bound, and counts those it cannot name. note, where there is one, is what the
// sentence says after the name of the path at an index; of the paths that read the same, the first one's is said.
func fieldList(paths []resourcev2.FieldPath, scope ApplyScope, limit int, note func(int) string) ([]string, int) {
	var names []string
	seen := map[string]bool{}
	size, unnamed := 0, 0
	for i, path := range paths {
		words, ok := fieldWords(shownPrefix(scope, path))
		name := words
		if note != nil {
			name += note(i)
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
