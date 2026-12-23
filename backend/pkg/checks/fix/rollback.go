package fix

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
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
	// wrote holds, by path, a digest of what the preview of the fix says it wrote there. No value is held.
	wrote map[string][sha256.Size]byte
}

const (
	noUndoNote    = "The check says this fix cannot be undone: "
	movedNote     = "Changed since the fix wrote it: "
	noSuchRun     = "No rollback is offered for this run."
	objectChanged = "The object is not the one that the fix wrote, or nothing shows that it is there."
)

// Rollback runs the action that undoes a fix, with the params that were made when the fix was applied. It is offered for
// a fix that has ended, whatever became of it, and needs no firing finding: only the object that the fix wrote, read in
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
			c.mu.Lock()
			defer c.mu.Unlock()
			c.ledger.forget(run)
		}
	}()
	f := run.finding
	judged, err := c.same(ctx, f, was)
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
			CheckID:    was.check,
			CheckTitle: cut(agentout.Redact(judged.CheckTitle), actions.MaxCheckTitleBytes),
		},
		Fence: func(ctx context.Context) error {
			again, unread := c.same(ctx, f, was)
			if unread == nil && !c.approve(run, again) {
				return resourcev2.NewError("CONFLICT", "It changed while you were asked.")
			}
			return unread
		},
		Notes: func(_ context.Context, changes []sdkaction.Change) []access.Note { return moved(of.wrote, changes) },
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
	run, err := c.ledger.reserve(of.finding, of.fixID)
	if err != nil {
		return nil, undo{}, bound{}, err
	}
	run.of, run.bound = runID, of.bound
	return run, *of.undo, of.bound, nil
}

// same judges the finding and refuses unless it is of the object that the fix wrote, read in full now. What the check
// says of the object does not matter.
func (c *Coordinator) same(ctx context.Context, f Finding, was bound) (checks.Judgement, error) {
	judged, err := c.judge.Judge(ctx, f.Plugin, f.Connection, f.ID)
	if err != nil {
		return checks.Judgement{}, err
	}
	now := boundTo(judged)
	if judged.State != checks.JudgeFires && judged.State != checks.JudgeClear || was.incarnation == "" || now.incarnation != was.incarnation {
		return checks.Judgement{}, resourcev2.NewError("CONFLICT", objectChanged)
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
	if descriptor == nil || !changesOneObject(descriptor) || descriptor.Preview != sdkaction.PreviewDryRun {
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

// written is the digests of what a preview says would be written, by path.
func written(changes []sdkaction.Change) map[string][sha256.Size]byte {
	wrote := make(map[string][sha256.Size]byte, min(len(changes), sdkaction.MaxPreviewChanges))
	for _, change := range changes[:min(len(changes), sdkaction.MaxPreviewChanges)] {
		wrote[change.Path] = sha256.Sum256([]byte(change.After))
	}
	return wrote
}

// moved says which values the rollback would read differently from what the fix wrote there: another writer's edit that
// the rollback would write over.
func moved(wrote map[string][sha256.Size]byte, changes []sdkaction.Change) []access.Note {
	var paths []string
	for _, change := range changes[:min(len(changes), sdkaction.MaxPreviewChanges)] {
		if after, was := wrote[change.Path]; was && after != sha256.Sum256([]byte(change.Before)) {
			paths = append(paths, change.Path)
		}
	}
	if len(paths) == 0 {
		return nil
	}
	const named = 3
	text := movedNote + strings.Join(paths[:min(len(paths), named)], ", ")
	if more := len(paths) - named; more > 0 {
		text += " and " + strconv.Itoa(more) + " more"
	}
	return []access.Note{{Text: cut(agentout.Redact(text), actions.MaxRunNoteBytes), Source: access.NoteFromHost}}
}
