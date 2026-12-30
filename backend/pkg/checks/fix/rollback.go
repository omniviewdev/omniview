package fix

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// undo is what undoes a fix, taken when it was applied: a finding that is resolved has nothing to bind it from later.
type undo struct {
	action string
	params json.RawMessage
	// hash is that of the offer the fix was applied from.
	hash string
	// was and wrote hold, by path, what the preview of the fix read there and what it says it wrote. No value is held,
	// only digests.
	was, wrote map[string]seen
	// short says that the preview of the fix left changes out, so that was and wrote do not hold all of them, and
	// unanswered that nobody knows whether the fix wrote.
	short, unanswered bool
}

const (
	noUndoNote    = "The check says this fix cannot be undone: "
	movedNote     = "changed since the fix"
	notAsNote     = "not as before the fix"
	unsureNote    = "of which it cannot be told whether a change was made since the fix"
	shortNote     = "Preview of the fix: Some changes were omitted."
	stayedNote    = "not shown as put back by this rollback"
	noSuchRun     = "No rollback is offered for this run."
	objectChanged = "The object is not the one that the fix wrote."
	objectUnread  = "The object cannot be read now."
	notLentNow    = "The other plugin may not suggest this change any more."
	noRunNote     = "This fix cannot be undone here: the action that would undo it "
)

// ErrNotLent refuses a change that another plugin's check suggested and may suggest no more.
var ErrNotLent = resourcev2.NewError("CONFLICT", notLentNow)

// Rollback runs the action that undoes a fix, with the params that were made when the fix was applied. It is offered for
// a fix that has ended and wrote, or may have written, and needs no firing finding: only the object that the fix wrote, read in
// full now. It is a run of its own, which previews and asks, and nothing starts it but this call. runID is the record of
// the fix.
func (c *Coordinator) Rollback(ctx context.Context, plugin, connection, runID string) (Applied, error) {
	if err := admit(ctx, Finding{Plugin: plugin, Connection: connection, ID: runID}, ""); err != nil {
		return Applied{}, err
	}
	run, of, was, err := c.reserveRollback(plugin, connection, runID)
	if err != nil {
		return Applied{}, err
	}
	// A run that has a record is remembered; anything else leaves nothing behind.
	handed := false
	defer func() {
		if !handed {
			c.drop(run)
		}
	}()
	f := run.finding
	judged, err := c.same(ctx, f, was, of.action)
	if err != nil {
		return Applied{}, err
	}
	request, err := c.undoRequest(ctx, f, judged, &of)
	if err != nil {
		return Applied{}, err
	}
	record, err := c.actions.RunFix(ctx, f.Plugin, request, actions.FixRun{
		Origin: access.Origin{
			Kind: "rollback", CheckID: was.check, CheckVersion: was.checkVersion, FindingID: f.ID, FixID: run.fixID,
			EvidenceHash: of.hash, OfRun: runID,
		},
		//nolint:exhaustruct // Nothing was found: the hub states the changes, warnings and notes.
		Context: access.RunContext{
			CheckID:     was.check,
			SuggestedBy: c.suggester(was.lentTo),
			CheckTitle:  cut(agentout.Redact(judged.CheckTitle), actions.MaxCheckTitleBytes),
		},
		Fence: func(ctx context.Context) error {
			again, unread := c.same(ctx, f, was, of.action)
			if unread == nil && !c.approve(run, again) {
				return resourcev2.NewError("CONFLICT", "It changed while you were asked.")
			}
			return unread
		},
		Final: c.stillOpen(f, was.lentTo, of.action),
		Notes: func(_ context.Context, preview sdkaction.Preview) []access.Note {
			revision, changes := preview.Revision, preview.Changes
			left := stayed(&of, changes)
			c.mu.Lock()
			run.revision, run.stayed, run.partial = revision, left, of.short
			c.mu.Unlock()
			notes := sinceTheFix(&of, changes)
			if len(left) != 0 {
				notes = append(notes, access.Note{Text: naming(stayedNote, left), Source: access.NoteFromHost})
			}
			return notes
		},
	}, func(snapshot actions.ActionSnapshot) { c.ran(run, snapshot) })
	if handed = record != ""; handed {
		c.mu.Lock()
		run.record, c.changed = record, true
		c.wake()
		c.mu.Unlock()
	}
	return Applied{Record: record, Fresh: nil}, err
}

// reserveRollback holds the finding of a fix that can be undone for the run that undoes it, and returns what undoes it
// and what the fix was bound to.
func (c *Coordinator) reserveRollback(plugin, connection, runID string) (*entry, undo, bound, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := slices.IndexFunc(c.ledger, func(e *entry) bool {
		return e.record == runID && e.finding.Plugin == plugin && e.finding.Connection == connection
	})
	if c.closed || at < 0 || !c.ledger[at].undoable() {
		return nil, undo{}, bound{}, resourcev2.NewError("NOT_FOUND", noSuchRun)
	}
	of := c.ledger[at]
	run, err := c.ledger.reserve(of.finding, of.fixID, maxLivePerConnection)
	if err != nil {
		return nil, undo{}, bound{}, err
	}
	run.of, run.title, run.bound = runID, of.title, of.bound
	c.asked(run)
	taken := *of.undo
	taken.unanswered = of.unanswered
	return run, taken, of.bound, nil
}

// same judges the finding and refuses unless it is of the object that the fix wrote, read in full now. What the check
// says of the object does not matter, and neither does that it can no longer decide on it: that judgement too is of an
// object that was read. A judgement of no object has no incarnation.
func (c *Coordinator) same(ctx context.Context, f Finding, was bound, action string) (checks.Judgement, error) {
	judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
	if err != nil {
		return checks.Judgement{}, err
	}
	read := judged.State == checks.JudgeFires || judged.State == checks.JudgeClear ||
		judged.State == checks.JudgeUnproven && judged.Reason == checks.JudgeUndecided
	now := boundTo(judged)
	switch {
	case judged.State == checks.JudgeGone || read && now.incarnation != "" && now.incarnation != was.incarnation:
		return checks.Judgement{}, resourcev2.NewError("CONFLICT", objectChanged)
	// What another plugin's check suggested is undone only while the type is lent to it for changes and the action that
	// undoes it is named for it. A judgement of no object names no loan: only a finding that is not held any more, as one
	// that went with its loan, says so then.
	case was.lentTo != "" && (read || judged.Reason == checks.JudgeNoFinding) && (!judged.LentWrites || !slices.Contains(judged.LentActions, action)):
		return checks.Judgement{}, ErrNotLent
	case !read || now.incarnation == "":
		return checks.Judgement{}, resourcev2.NewError("CONFLICT", objectUnread)
	}
	return judged, nil
}

// undoRequest is the request of the rollback, held to the action as it is listed now.
func (c *Coordinator) undoRequest(ctx context.Context, f Finding, judged checks.Judgement, of *undo) (resourcev2.ActionRequest, error) {
	var none resourcev2.ActionRequest
	listed, err := c.actions.ListTypeActions(ctx, f.Plugin, resourcev2.AccessRoute{Connection: f.Connection}, judged.Reference.Address.Type)
	if err != nil {
		return none, err
	}
	cannot := resourcev2.NewError("CONFLICT", "The action that undoes the fix cannot run now.")
	descriptor := listedAction(listing{actions: listed, failed: false}, of.action)
	if descriptor == nil || !changesOneObject(descriptor) || judged.LentTo != "" && destroys(descriptor) || descriptor.Preview != sdkaction.PreviewDryRun {
		return none, cannot
	}
	params, value, reason := readParams(of.params)
	if reason != "" || !fits(params, descriptor.ParamsSchema) {
		return none, cannot
	}
	input, err := resourcev2.ValueFromNative(value)
	if err != nil {
		return none, cannot
	}
	//nolint:exhaustruct // An instance action that nothing pins yet: the hub adds the revision it previews.
	return resourcev2.ActionRequest{
		Route: resourcev2.AccessRoute{Connection: f.Connection}, Reference: judged.Reference, Action: of.action,
		Input: input, ExpectedDescriptor: descriptor,
	}, nil
}

// seen is what a preview says is at a path: nothing, a value, or a value that it does not tell.
type seen struct {
	unknown, present bool
	digest           [sha256.Size]byte
}

// see reads one side of a change. has says the operation leaves a value on that side: one that is not there then was
// left out, being too long or not to be shown, and a value that holds a mark of what was taken out tells no more.
func see(value string, has bool) seen {
	if !has {
		return seen{} //nolint:exhaustruct // Nothing is there.
	}
	decoded, read := decodedValue(value)
	// However it is written, one value has one text.
	text, err := json.Marshal(decoded)
	if !read || err != nil || marked(decoded) {
		return seen{unknown: true} //nolint:exhaustruct // Not told.
	}
	return seen{unknown: false, present: true, digest: sha256.Sum256(text)}
}

// written is what a preview says would be at each path that it would change.
func written(changes []sdkaction.Change) map[string]seen {
	wrote := make(map[string]seen, min(len(changes), sdkaction.MaxPreviewChanges))
	for _, change := range changes[:min(len(changes), sdkaction.MaxPreviewChanges)] {
		wrote[change.Path] = see(change.After, change.Op != sdkaction.ChangeRemove)
	}
	return wrote
}

// found is what a preview says is at each path that it would change.
func found(changes []sdkaction.Change) map[string]seen {
	was := make(map[string]seen, min(len(changes), sdkaction.MaxPreviewChanges))
	for _, change := range changes[:min(len(changes), sdkaction.MaxPreviewChanges)] {
		was[change.Path] = see(change.Before, change.Op != sdkaction.ChangeAdd)
	}
	return was
}

// changesNothing says that a preview shows no value that the run would alter. A value that it does not tell may be
// altered.
func changesNothing(changes []sdkaction.Change) bool {
	return !slices.ContainsFunc(changes, func(change sdkaction.Change) bool {
		before := see(change.Before, change.Op != sdkaction.ChangeAdd)
		return before.unknown || before != see(change.After, change.Op != sdkaction.ChangeRemove)
	})
}

// under says one JSON Pointer is of a value inside the value of the other.
func under(path, other string) bool { return strings.HasPrefix(path, other+"/") }

// stayed is the paths that the fix changed and that the preview of its rollback does not show put back as they were.
func stayed(of *undo, changes []sdkaction.Change) []string {
	var left []string
	for path, wrote := range of.wrote {
		was := of.was[path]
		if !was.unknown && was == wrote {
			continue // The fix left it as it was.
		}
		if now, reached := leftBy(changes, path); !reached || was.unknown || now.unknown || now != was {
			left = append(left, path)
		}
	}
	slices.Sort(left)
	return left
}

// leftBy is what the preview of a rollback shows at a path once it has run, by a change at the path or of a value above
// it, and whether it has one.
func leftBy(changes []sdkaction.Change, path string) (seen, bool) {
	for _, change := range changes {
		has := change.Op != sdkaction.ChangeRemove
		switch {
		case change.Path == path:
			return see(change.After, has), true
		case under(path, change.Path) && !has:
			return seen{}, true //nolint:exhaustruct // Nothing is there.
		case under(path, change.Path):
			return within(change.After, path[len(change.Path):]), true
		}
	}
	return seen{}, false //nolint:exhaustruct // Nothing is known of it.
}

// within is what a value of a preview holds at a JSON Pointer inside it.
func within(value, pointer string) seen {
	decoded, read := decodedValue(value)
	if !read {
		return seen{unknown: true} //nolint:exhaustruct // Not told.
	}
	for step := range strings.SplitSeq(strings.TrimPrefix(pointer, "/"), "/") {
		step = strings.ReplaceAll(strings.ReplaceAll(step, "~1", "/"), "~0", "~")
		var held bool
		switch holder := decoded.(type) {
		case map[string]any:
			decoded, held = holder[step]
		case []any:
			if i, err := strconv.Atoi(step); err == nil && i >= 0 && i < len(holder) {
				decoded, held = holder[i], true
			}
		}
		if !held {
			return seen{} //nolint:exhaustruct // Nothing is there.
		}
	}
	inner, err := json.Marshal(decoded)
	if err != nil {
		return seen{unknown: true} //nolint:exhaustruct // Not told.
	}
	return see(string(inner), true)
}

// decodedValue is the JSON value of a text of a preview, with its numbers as they are written.
func decodedValue(text string) (any, bool) {
	if !json.Valid([]byte(text)) {
		return nil, false
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var decoded any
	return decoded, decoder.Decode(&decoded) == nil
}

// sinceTheFix is what the question of a rollback says of the object: whether the preview of the fix was shortened, which values
// the rollback would read differently from what the fix wrote, which is another writer's edit that it would write over,
// which it would leave otherwise than the fix found it, and which of them cannot be compared.
func sinceTheFix(of *undo, changes []sdkaction.Change) []access.Note {
	var differs, other, unsure []string
	for _, change := range changes[:min(len(changes), sdkaction.MaxPreviewChanges)] {
		now, then := see(change.Before, change.Op != sdkaction.ChangeAdd), see(change.After, change.Op != sdkaction.ChangeRemove)
		before, read := of.was[change.Path]
		if read && !before.unknown && !then.unknown && before != then {
			other = append(other, change.Path)
		}
		was, at := of.wrote[change.Path]
		switch {
		case !at:
			switch {
			case slices.ContainsFunc(slices.Collect(maps.Keys(of.wrote)), func(path string) bool {
				return under(path, change.Path) || under(change.Path, path)
			}):
				unsure = append(unsure, change.Path)
			// The fix did not write here, so what the rollback puts is not what the fix found. A shortened preview of the
			// fix does not say where it wrote.
			case !of.short && len(of.wrote) != 0 && (now.unknown || now != then):
				other = append(other, change.Path)
			}
		// Where nobody knows whether the fix wrote, what differs from it is not known to be a change since.
		case was.unknown || now.unknown || of.unanswered && was != now:
			unsure = append(unsure, change.Path)
		case was != now:
			differs = append(differs, change.Path)
		// What was there before the fix was not told, so what is put there now cannot be held against it.
		case before.unknown && !then.unknown:
			unsure = append(unsure, change.Path)
		}
	}
	var notes []access.Note
	if of.short {
		notes = append(notes, access.Note{Text: shortNote, Source: access.NoteFromHost})
	}
	for _, said := range []struct {
		text  string
		paths []string
	}{{movedNote, differs}, {notAsNote, other}, {unsureNote, unsure}} {
		if len(said.paths) != 0 {
			notes = append(notes, access.Note{Text: naming(said.text, said.paths), Source: access.NoteFromHost})
		}
	}
	return notes
}

// naming is a note that says how many fields it is of, names the first of them whose paths fit it whole, and counts the
// others: a path that was cut would read as the path of another field.
func naming(said string, paths []string) string {
	const named = 3
	fields := " fields "
	if len(paths) == 1 {
		fields = " field "
	}
	text := strconv.Itoa(len(paths)) + fields + said
	room := actions.MaxRunNoteBytes - len(text) - len(": "+" and "+strconv.Itoa(len(paths))+" more")
	var shown []string
	for _, path := range paths {
		path = agentout.Redact(path)
		// The question spells a path, which makes it longer.
		if size := max(len(path), len(apperror.SpelledName(path))) + len(", "); size <= room && len(shown) < named {
			shown, room = append(shown, path), room-size
		}
	}
	if len(shown) == 0 {
		return text + "."
	}
	text += ": " + strings.Join(shown, ", ")
	if more := len(paths) - len(shown); more > 0 {
		text += " and " + strconv.Itoa(more) + " more"
	}
	return text
}
